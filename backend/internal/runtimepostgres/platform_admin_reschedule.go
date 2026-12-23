package runtimepostgres

import (
	"context"
	"database/sql"
	"errors"
	"sort"
	"strings"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/persistentid"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/specialist"
)

// AdminRescheduleBooking preserves the order and booking IDs. The new hold is
// acquired by the canonical hold owner; the original hold remains historical.
func (c *Checker) AdminRescheduleBooking(ctx context.Context, actor, bookingID, sourceID, targetID, code, reason, operationID string, key [32]byte, now time.Time) error {
	return c.rescheduleBooking(ctx, actor, bookingID, sourceID, targetID, code, reason, operationID, key, now, "admin")
}

// ClientWaitlistReschedule delegates to the same transaction as the admin path.
// The waitlist UUID is the immutable revision ID and exact replay key.
func (c *Checker) ClientWaitlistReschedule(ctx context.Context, actor, waitID, slotRef string) (string, error) {
	if !financeUUIDPattern.MatchString(actor) || !financeUUIDPattern.MatchString(waitID) {
		return "", specialist.ErrSlotConflict
	}
	targetID, err := catalogSlotUUID(slotRef)
	if err != nil {
		return "", err
	}
	var bookingID, sourceID string
	err = c.db.QueryRowContext(ctx, `SELECT w.booking_id::text, COALESCE(r.old_slot_id,b.slot_id)::text
		FROM client_waitlist w JOIN bookings b ON b.id=w.booking_id
		LEFT JOIN booking_reschedules r ON r.id=w.id
		WHERE w.id=$1::uuid AND w.identity_id=$2::uuid AND w.mode='EARLIER' AND b.client_identity_id=$2::uuid
		UNION ALL
		SELECT r.booking_id::text,r.old_slot_id::text FROM booking_reschedules r JOIN bookings b ON b.id=r.booking_id
		JOIN audit_records a ON a.id=r.id AND a.action='client.booking.reschedule' AND a.actor_id=$2::uuid::text
		WHERE r.id=$1::uuid AND r.actor_id=$2::uuid AND b.client_identity_id=$2::uuid
		AND NOT EXISTS(SELECT 1 FROM client_waitlist w WHERE w.id=r.id)`, waitID, actor).Scan(&bookingID, &sourceID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", specialist.ErrSlotConflict
	}
	if err != nil {
		return "", err
	}
	err = c.rescheduleBooking(ctx, actor, bookingID, sourceID, targetID, "", "client waitlist earlier consultation", waitID, [32]byte{}, time.Now().UTC(), "waitlist")
	return bookingID, err
}

func (c *Checker) rescheduleBooking(ctx context.Context, actor, bookingID, sourceID, targetID, code, reason, operationID string, key [32]byte, now time.Time, mode string) error {
	clientWaitlist := mode == "waitlist"
	participant := mode == "participant"
	if mode != "admin" && !clientWaitlist && !participant {
		return specialist.ErrOfferNotAuthorized
	}
	reason = strings.TrimSpace(reason)
	if (mode == "admin" && key == ([32]byte{})) || !financeUUIDPattern.MatchString(actor) || !financeUUIDPattern.MatchString(bookingID) ||
		!financeUUIDPattern.MatchString(sourceID) || !financeUUIDPattern.MatchString(targetID) || sourceID == targetID || !financeUUIDPattern.MatchString(operationID) || len(reason) < 3 || len(reason) > 500 {
		return specialist.ErrOfferNotAuthorized
	}
	ctx, cancel := context.WithTimeout(ctx, specialistWriteTimeout)
	defer cancel()
	tx, err := c.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Serialize exact operation retries before any mutable booking lookup.
	if _, err = tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1, 0))", "apgic:booking-reschedule:"+operationID); err != nil {
		return err
	}
	var client, owner string
	err = tx.QueryRowContext(ctx, `SELECT b.client_identity_id::text, s.specialist_identity_id::text
		FROM bookings b JOIN booking_slots s ON s.id=b.slot_id WHERE b.id=$1::uuid`, bookingID).Scan(&client, &owner)
	if errors.Is(err, sql.ErrNoRows) {
		return specialist.ErrSlotConflict
	}
	if err != nil {
		return err
	}
	ids := []string{actor, client, owner}
	sort.Strings(ids)
	for i, id := range ids {
		if i > 0 && id == ids[i-1] {
			continue
		}
		if _, err = tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1, 7301))", id); err != nil {
			return err
		}
	}
	var allowed bool
	if clientWaitlist {
		var waitOwner string
		err = tx.QueryRowContext(ctx, `SELECT identity_id::text FROM client_waitlist
			WHERE id=$1::uuid AND booking_id=$2::uuid AND mode='EARLIER' FOR UPDATE`, operationID, bookingID).Scan(&waitOwner)
		if errors.Is(err, sql.ErrNoRows) {
			// A deleted preference cannot authorize a new revision. Only the
			// previously committed, audited client operation may be replayed.
			err = tx.QueryRowContext(ctx, `SELECT r.actor_id::text FROM booking_reschedules r
				JOIN audit_records a ON a.id=r.id AND a.action='client.booking.reschedule' AND a.actor_id=$3::uuid::text
				WHERE r.id=$1::uuid AND r.booking_id=$2::uuid AND r.actor_id=$3::uuid`, operationID, bookingID, actor).Scan(&waitOwner)
		}
		if errors.Is(err, sql.ErrNoRows) || (err == nil && (waitOwner != actor || actor != client)) {
			return specialist.ErrOfferNotAuthorized
		}
		if err != nil {
			return err
		}
		err = tx.QueryRowContext(ctx, `SELECT NOT apgic_account_restricted($1::uuid)
			AND NOT EXISTS(SELECT 1 FROM delete_account_requests WHERE identity_id=$1::uuid AND state<>'REQUESTED')`, actor).Scan(&allowed)
	} else if participant {
		var proposer, state string
		err = tx.QueryRowContext(ctx, `SELECT proposed_by::text,state FROM booking_reschedule_requests
    WHERE id=$1::uuid AND booking_id=$2::uuid AND source_slot_id=$3::uuid FOR UPDATE`, operationID, bookingID, sourceID).Scan(&proposer, &state)
		if errors.Is(err, sql.ErrNoRows) || (err == nil && (actor == proposer || client == owner || (proposer != client && proposer != owner) || (actor != client && actor != owner) || (state != "PENDING" && state != "ACCEPTED"))) {
			return specialist.ErrOfferNotAuthorized
		}
		if err != nil {
			return err
		}
		err = tx.QueryRowContext(ctx, `SELECT NOT apgic_account_restricted($1::uuid) AND NOT apgic_account_restricted($2::uuid)
    AND NOT EXISTS(SELECT 1 FROM delete_account_requests WHERE identity_id IN($1::uuid,$2::uuid) AND state<>'REQUESTED')`, client, owner).Scan(&allowed)
	} else {
		err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM platform_admin_grants WHERE identity_id=$1::uuid
		AND revoked_at IS NULL AND granted_at<=now()) AND NOT apgic_account_restricted($1::uuid)
		AND NOT EXISTS(SELECT 1 FROM delete_account_requests WHERE identity_id=$1::uuid AND state<>'REQUESTED')`, actor).Scan(&allowed)
	}
	if err != nil {
		return err
	}
	if !allowed {
		return specialist.ErrOfferNotAuthorized
	}
	// The operation ID is the immutable revision primary key. Replays are
	// accepted only for the same actor and exact request, before consuming OTP.
	var same bool
	err = tx.QueryRowContext(ctx, `SELECT actor_id=$2::uuid AND booking_id=$3::uuid
		AND old_slot_id=$4::uuid AND new_slot_id=$5::uuid AND reason=$6
		FROM booking_reschedules WHERE id=$1::uuid`,
		operationID, actor, bookingID, sourceID, targetID, reason).Scan(&same)
	if err == nil {
		if !same {
			return specialist.ErrSlotConflict
		}
		return tx.Commit()
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if mode == "admin" {
		if err = consumeModeratorProofTx(ctx, tx, actor, code, key, now); err != nil {
			return err
		}
	}
	var oldHold string
	var oldStart, oldEnd, changedAt time.Time
	err = tx.QueryRowContext(ctx, `SELECT hold_id::text, starts_at, ends_at, GREATEST(clock_timestamp(), updated_at+interval '1 microsecond')
		FROM bookings WHERE id=$1::uuid AND slot_id=$2::uuid AND state='CONFIRMED' FOR UPDATE`, bookingID, sourceID).Scan(&oldHold, &oldStart, &oldEnd, &changedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return specialist.ErrSlotConflict
	}
	if err != nil {
		return err
	}
	if participant {
		if err = prepareParticipantRescheduleSlot(ctx, tx, actor, bookingID, sourceID, targetID, operationID, owner, oldStart, oldEnd); err != nil {
			return err
		}
	}
	var newStart, newEnd time.Time
	err = tx.QueryRowContext(ctx, `SELECT dst.starts_at, dst.ends_at FROM booking_slots dst JOIN booking_slots src ON src.id=$1::uuid
		WHERE dst.id=$2::uuid AND dst.tenant_scope='specialist/live' AND src.tenant_scope=dst.tenant_scope
		AND dst.specialist_identity_id=src.specialist_identity_id AND dst.specialist_offer_id=src.specialist_offer_id
		AND NOT dst.retired AND dst.starts_at>clock_timestamp()+interval '15 minutes' AND dst.ends_at-dst.starts_at=src.ends_at-src.starts_at
		FOR UPDATE OF dst`, sourceID, targetID).Scan(&newStart, &newEnd)
	if errors.Is(err, sql.ErrNoRows) {
		return specialist.ErrSlotConflict
	}
	if err != nil {
		return err
	}
	if clientWaitlist && newEnd.After(oldStart) {
		return specialist.ErrSlotConflict
	}
	holdID, err := persistentid.New()
	if err != nil {
		return err
	}
	expires := changedAt.Add(time.Minute)
	var acquired bool
	var outcome string
	if err = tx.QueryRowContext(ctx, `SELECT acquired, reason_code FROM apgic_acquire_slot_hold($1::uuid,$2::uuid,$3::uuid,$4,$5)`,
		holdID, targetID, client, expires, changedAt).Scan(&acquired, &outcome); err != nil {
		return err
	}
	if !acquired {
		return specialist.ErrSlotConflict
	}
	if _, err = tx.ExecContext(ctx, `UPDATE booking_holds h SET help_intent_id=origin.help_intent_id,
		specialist_offer_id=origin.specialist_offer_id, state='CONSUMED', updated_at=$3
		FROM booking_holds origin WHERE h.id=$1::uuid AND origin.id=$2::uuid`, holdID, oldHold, changedAt); err != nil {
		return err
	}
	id := operationID
	if _, err = tx.ExecContext(ctx, `INSERT INTO booking_reschedules
		(id, booking_id, actor_id, old_slot_id, new_slot_id, old_hold_id, new_hold_id, old_starts_at, old_ends_at, new_starts_at, new_ends_at, applied_at, reason)
		VALUES($1::uuid,$2::uuid,$3::uuid,$4::uuid,$5::uuid,$6::uuid,$7::uuid,$8,$9,$10,$11,$12,$13)`,
		id, bookingID, actor, sourceID, targetID, oldHold, holdID, oldStart, oldEnd, newStart, newEnd, changedAt, reason); err != nil {
		if strings.Contains(err.Error(), "booking reschedule unavailable") {
			return specialist.ErrSlotConflict
		}
		return err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE bookings SET slot_id=$2::uuid, hold_id=$3::uuid, hold_expires_at=$4, starts_at=$5, ends_at=$6, updated_at=$7 WHERE id=$1::uuid`,
		bookingID, targetID, holdID, expires, newStart, newEnd, changedAt); err != nil {
		return err
	}
	var calendarJobs int
	if err = tx.QueryRowContext(ctx, "SELECT apgic_enqueue_rescheduled_calendar($1::uuid,$2::uuid)", bookingID, id).Scan(&calendarJobs); err != nil {
		return err
	}
	action, scope, correlation, policy := "platform.admin.booking.reschedule", "apgic/platform-admin", "platform-admin:", "platform-admin-v1"
	if clientWaitlist {
		action, scope, correlation, policy = "client.booking.reschedule", "apgic/client", "client-waitlist:", "client-waitlist-v1"
	} else if participant {
		action, scope, correlation, policy = "participant.booking.reschedule", "apgic/booking", "participant-reschedule:", "participant-reschedule-v1"
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO audit_records
		(id, actor_id, action, scope, resource_ref, old_state, new_state, reason, policy_version, correlation_id)
		VALUES($1::uuid,$2,$12,$13,$3,
		jsonb_build_object('slot_id',$4::text,'starts_at',$5::timestamptz,'ends_at',$6::timestamptz),
		jsonb_build_object('slot_id',$7::text,'starts_at',$8::timestamptz,'ends_at',$9::timestamptz),$10,$14,$11)`,
		id, actor, "booking:"+bookingID, sourceID, oldStart, oldEnd, targetID, newStart, newEnd, reason, correlation+id, action, scope, policy); err != nil {
		return err
	}
	notice, err := persistentid.New()
	if err != nil {
		return err
	}
	if err = tx.QueryRowContext(ctx, `SELECT reason_code FROM apgic_create_notification_intent(
		$1::uuid,$2::uuid,'BOOKING_RESCHEDULED',$3,'TRANSACTIONAL','notification-v1',$4)`,
		notice, bookingID, "booking-rescheduled:"+id, changedAt).Scan(&outcome); err != nil {
		return err
	}
	if outcome != "NOTIF_INTENT_CREATED" {
		return specialist.ErrSlotConflict
	}
	specialistNotice, err := persistentid.New()
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO notification_intents
		(id, booking_id, recipient_identity_id, purpose, idempotency_key, transactional, data_class, channel_policy_version, created_at)
		VALUES($1::uuid,$2::uuid,$3::uuid,'BOOKING_RESCHEDULED_SPECIALIST',$4,true,'TRANSACTIONAL','notification-v1',$5)`,
		specialistNotice, bookingID, owner, "booking-rescheduled-specialist:"+id, changedAt); err != nil {
		return err
	}
	return tx.Commit()
}
