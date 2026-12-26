package runtimepostgres

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/persistentid"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/specialist"
)

var errAdminCancellationUnavailable = specialist.ErrSlotConflict

// AdminCancelFutureBooking cancels an undelivered consultation, never an
// in-progress session. Captured funds require the verified bank refund owner.
func (c *Checker) AdminCancelFutureBooking(ctx context.Context, actor, bookingID, code, reason string, key [32]byte, now time.Time) error {
	if key == ([32]byte{}) || !financeUUIDPattern.MatchString(actor) || !financeUUIDPattern.MatchString(bookingID) || len(strings.TrimSpace(reason)) < 3 || len(reason) > 500 {
		return specialist.ErrOfferNotAuthorized
	}
	ctx, cancel := context.WithTimeout(ctx, specialistWriteTimeout)
	defer cancel()
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1, 7301))", actor); err != nil {
		return err
	}
	var allowed bool
	err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM platform_admin_grants
		WHERE identity_id=$1::uuid AND revoked_at IS NULL AND granted_at<=now())
		AND NOT apgic_account_restricted($1::uuid)
		AND NOT EXISTS(SELECT 1 FROM delete_account_requests WHERE identity_id=$1::uuid AND state<>'REQUESTED')`, actor).Scan(&allowed)
	if err != nil {
		return err
	}
	if !allowed {
		return specialist.ErrOfferNotAuthorized
	}
	if err = consumeModeratorProofTx(ctx, tx, actor, code, key, now); err != nil {
		return err
	}
	var state string
	err = tx.QueryRowContext(ctx, `SELECT b.state FROM bookings b JOIN booking_slots s ON s.id=b.slot_id
		WHERE b.id=$1::uuid AND s.tenant_scope='specialist/live' AND b.starts_at>clock_timestamp()
		FOR UPDATE OF b`, bookingID).Scan(&state)
	if errors.Is(err, sql.ErrNoRows) {
		return errAdminCancellationUnavailable
	}
	if err != nil {
		return err
	}
	// Recheck after acquiring the booking lock: provider facts and calendar
	// acknowledgements may have committed while this transaction was waiting.
	var idle, calendarReady bool
	if err = tx.QueryRowContext(ctx, `SELECT apgic_reschedule_media_idle($1::uuid), apgic_reschedule_calendar_ready($1::uuid)`, bookingID).Scan(&idle, &calendarReady); err != nil {
		return err
	}
	if !idle || !calendarReady {
		return errAdminCancellationUnavailable
	}
	switch state {
	case "CONFIRMED":
		if err = requestUndeliveredBankRefundsTx(ctx, tx, "", bookingID, actor, "platform-admin-undelivered-v1", "PLATFORM_ADMIN_CANCEL", reason, "admin"); err != nil {
			return err
		}
	case "HELD", "PENDING_PAYMENT":
		var resulting string
		resulting, err = cancelUnfundedBookingTx(ctx, tx, bookingID)
		if errors.Is(err, sql.ErrNoRows) {
			return errAdminCancellationUnavailable
		}
		if err != nil {
			return err
		}
		id, err := persistentid.New()
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO audit_records
			(id,actor_id,action,scope,resource_ref,old_state,new_state,reason,policy_version,correlation_id)
			VALUES($1::uuid,$2,'BOOKING_WITHDRAWAL','BOOKING',$3,
			jsonb_build_object('state',$4::text),jsonb_build_object('state',$5::text),$6,'platform-admin-undelivered-v1',$7)`,
			id, actor, "booking:"+bookingID, state, resulting, reason, "platform-admin:"+id); err != nil {
			return err
		}
	default:
		return errAdminCancellationUnavailable
	}
	if err = enqueueBookingCancellationProjectionTx(ctx, tx, bookingID); err != nil {
		return err
	}
	return tx.Commit()
}

// Existing booking cancellation projection; legacy idempotency names are
// retained intentionally for both authorized callers to prevent duplicate work.
func enqueueBookingCancellationProjectionTx(ctx context.Context, tx *sql.Tx, bookingID string) error {
	var err error
	// Calendar and participant notices are committed with the withdrawal.
	if _, err = tx.ExecContext(ctx, "SELECT apgic_enqueue_cancelled_calendar($1::uuid)", bookingID); err != nil {
		return err
	}
	// Persist the canonical customer notification intent in the same transaction.
	intentID, err := persistentid.FromRef("admin-booking-cancellation-notice", bookingID)
	if err != nil {
		return err
	}
	var outcome string
	if err = tx.QueryRowContext(ctx, `SELECT reason_code FROM apgic_create_notification_intent(
		$1::uuid,$2::uuid,'BOOKING_CANCELLED',$3,'TRANSACTIONAL','notification-v1',clock_timestamp())`,
		intentID, bookingID, "admin-booking-cancelled:"+bookingID).Scan(&outcome); err != nil {
		return err
	}
	if outcome != "NOTIF_INTENT_CREATED" && outcome != "NOTIF_INTENT_DUPLICATE" {
		return errAdminCancellationUnavailable
	}
	specialistNotice, err := persistentid.FromRef("admin-booking-cancellation-specialist", bookingID)
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO notification_intents
		(id,booking_id,recipient_identity_id,purpose,idempotency_key,transactional,data_class,channel_policy_version,created_at)
		SELECT $1::uuid,b.id,s.specialist_identity_id,'BOOKING_CANCELLED_SPECIALIST',$2,true,'TRANSACTIONAL','notification-v1',clock_timestamp()
		FROM bookings b JOIN booking_slots s ON s.id=b.slot_id WHERE b.id=$3::uuid
		ON CONFLICT (idempotency_key) DO NOTHING`, specialistNotice, "admin-booking-cancelled-specialist:"+bookingID, bookingID); err != nil {
		return err
	}
	return nil
}
