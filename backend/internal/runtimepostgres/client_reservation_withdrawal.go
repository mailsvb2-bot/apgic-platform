package runtimepostgres

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/persistentid"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/specialist"
	"strings"
	"time"
)

// Ordered reservations require separately authorized administration/bank
// review; both paths use the existing hold/booking owners.
const withdrawalSource = `SELECT h.id::text,COALESCE(b.id::text,''),h.state,COALESCE(b.state,''),
 s.starts_at,h.expires_at,h.updated_at,b.updated_at,
 EXISTS(SELECT 1 FROM orders o WHERE o.booking_id=b.id),
 CASE WHEN b.id IS NULL THEN true ELSE apgic_reschedule_media_idle(b.id) END,
 CASE WHEN b.id IS NULL THEN true ELSE apgic_reschedule_calendar_ready(b.id) END,
 clock_timestamp()
 FROM booking_holds h JOIN booking_slots s ON s.id=h.slot_id
 LEFT JOIN bookings b ON b.hold_id=h.id
 WHERE h.client_identity_id=$1::uuid AND s.tenant_scope='specialist/live'
 AND NOT apgic_account_restricted($1::uuid)
 AND NOT EXISTS(SELECT 1 FROM delete_account_requests WHERE identity_id=$1::uuid AND state<>'REQUESTED')
 AND NOT EXISTS(SELECT 1 FROM booking_reschedules r WHERE r.old_hold_id=h.id)`

func scanReservationWithdrawal(row interface{ Scan(...any) error }) (specialist.ReservationWithdrawal, error) {
	var out specialist.ReservationWithdrawal
	var holdState, bookingState string
	var holdTime, now time.Time
	var bookTime sql.NullTime
	var hasOrder, idle, calendar bool
	if err := row.Scan(&out.HoldID, &out.BookingID, &holdState, &bookingState, &out.StartsAt, &out.ExpiresAt, &holdTime, &bookTime, &hasOrder, &idle, &calendar, &now); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return out, specialist.ErrOfferNotAuthorized
		}
		return out, err
	}
	out.BookingMaterialized = out.BookingID != ""
	if !out.BookingMaterialized {
		id, err := demandBookingIDForHold(out.HoldID)
		if err != nil {
			return out, err
		}
		out.BookingID = id
		switch holdState {
		case "ACTIVE":
			out.State = "HELD"
		case "RELEASED":
			out.State = "CANCELLED"
		case "EXPIRED":
			out.State = "EXPIRED"
		default:
			return out, specialist.ErrSlotConflict
		}
	} else {
		out.State = bookingState
	}
	switch {
	case out.State == "CANCELLED" || out.State == "EXPIRED":
		out.Reason = "TERMINAL"
	case hasOrder || out.State == "CONFIRMED":
		out.Reason = "REVIEW_REQUIRED"
	case out.State != "HELD" && out.State != "PENDING_PAYMENT":
		out.Reason = "NOT_ELIGIBLE"
	case !out.StartsAt.After(now) || !out.ExpiresAt.After(now):
		out.Reason = "TIME_ELAPSED"
	case !idle || !calendar:
		out.Reason = "REVIEW_REQUIRED"
	case (!out.BookingMaterialized && holdState != "ACTIVE") || (out.BookingMaterialized && holdState != "CONSUMED"):
		out.Reason = "NOT_ELIGIBLE"
	default:
		out.CanWithdraw = true
		out.Reason = "NO_ORDER"
	}
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s|%s|%s|%s|%s|%s|%t|%t|%t|%s", out.HoldID, out.BookingID, holdState, bookingState, holdTime.UTC().Format(time.RFC3339Nano), bookTime.Time.UTC().Format(time.RFC3339Nano), hasOrder, idle, calendar, out.Reason)))
	out.Revision = hex.EncodeToString(sum[:])
	return out, nil
}
func (c *Checker) ReadClientReservationWithdrawal(ctx context.Context, actor, hold string) (specialist.ReservationWithdrawal, error) {
	if !financeUUIDPattern.MatchString(actor) || !financeUUIDPattern.MatchString(hold) {
		return specialist.ReservationWithdrawal{}, specialist.ErrSlotInvalid
	}
	ctx, cancel := context.WithTimeout(ctx, specialistWriteTimeout)
	defer cancel()
	return scanReservationWithdrawal(c.db.QueryRowContext(ctx, withdrawalSource+" AND h.id=$2::uuid", actor, hold))
}

// ReadClientReservationWithdrawalReceipt proves the exact previously submitted
// revision was acted on by this owner. An unrelated terminal transition (expiry,
// admin action, another revision) is not a receipt. Reuse the canonical audit
// written atomically by WithdrawClientReservation and the current hold projection.
func (c *Checker) ReadClientReservationWithdrawalReceipt(ctx context.Context, actor, hold, revision string) (specialist.ReservationWithdrawal, error) {
	var out specialist.ReservationWithdrawal
	if !financeUUIDPattern.MatchString(actor) || !financeUUIDPattern.MatchString(hold) || len(revision) != 64 {
		return out, specialist.ErrSlotInvalid
	}
	if _, err := hex.DecodeString(revision); err != nil {
		return out, specialist.ErrSlotInvalid
	}
	ctx, cancel := context.WithTimeout(ctx, specialistWriteTimeout)
	defer cancel()
	tx, err := c.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	out, err = scanReservationWithdrawal(tx.QueryRowContext(ctx, withdrawalSource+" AND h.id=$2::uuid", actor, hold))
	if err != nil {
		return out, err
	}
	if out.CanWithdraw || (out.State != "CANCELLED" && out.State != "EXPIRED") {
		return out, specialist.ErrSlotConflict
	}
	resource := "hold:" + hold
	if out.BookingMaterialized {
		resource = "booking:" + out.BookingID
	}
	var count int
	err = tx.QueryRowContext(ctx, `SELECT count(*) FROM audit_records WHERE actor_id=$1 AND action='BOOKING_WITHDRAWAL'
 AND scope='BOOKING' AND policy_version='client-unfunded-withdrawal-v1' AND reason='CLIENT_REQUEST_NO_ORDER'
 AND old_state->>'hold_id'=$2 AND old_state->>'revision'=$3 AND new_state->>'state'=$4 AND resource_ref=$5`, actor, hold, revision, out.State, resource).Scan(&count)
	if err != nil {
		return out, err
	}
	if count != 1 {
		return out, specialist.ErrSlotConflict
	}
	return out, nil
}

const reservationPageEligible = ` AND s.starts_at>transaction_timestamp()
 AND ((h.state='ACTIVE' AND h.expires_at>transaction_timestamp()) OR b.state IN ('HELD','PENDING_PAYMENT','CONFIRMED')
 OR (h.updated_at>transaction_timestamp()-interval '7 days' AND h.state='RELEASED') OR (b.updated_at>transaction_timestamp()-interval '7 days' AND b.state IN ('CANCELLED','EXPIRED')))`
const reservationPageRank = `CASE WHEN (h.state='ACTIVE' OR b.state IN ('HELD','PENDING_PAYMENT','CONFIRMED')) THEN 0
 WHEN (h.state='ACTIVE' OR b.state IN ('HELD','PENDING_PAYMENT','CONFIRMED')) IS FALSE THEN 1 ELSE 2 END`

func reservationCursor(item specialist.ReservationWithdrawal) string {
	sum := sha256.Sum256([]byte(item.Revision + "|" + item.StartsAt.UTC().Format(time.RFC3339Nano)))
	return item.HoldID + "." + hex.EncodeToString(sum[:])
}

func (c *Checker) ListClientReservations(ctx context.Context, actor string) ([]specialist.ReservationWithdrawal, error) {
	page, err := c.ClientReservationPage(ctx, actor, "")
	return page.Items, err
}

// ClientReservationPage preserves active-first ordering and validates the
// current anchor, actor and all page rows within one read snapshot. A stale
// continuation requires a fresh list; it cannot redirect a withdrawal.
func (c *Checker) ClientReservationPage(ctx context.Context, actor, after string) (specialist.ReservationPage, error) {
	page := specialist.ReservationPage{Items: []specialist.ReservationWithdrawal{}}
	if !financeUUIDPattern.MatchString(actor) {
		return page, specialist.ErrSlotInvalid
	}
	var anchorID string
	if after != "" {
		parts := strings.Split(after, ".")
		if len(parts) != 2 || !financeUUIDPattern.MatchString(parts[0]) || len(parts[1]) != 64 {
			return page, specialist.ErrSlotInvalid
		}
		if _, err := hex.DecodeString(parts[1]); err != nil {
			return page, specialist.ErrSlotInvalid
		}
		anchorID = parts[0]
	}
	ctx, cancel := context.WithTimeout(ctx, specialistWriteTimeout)
	defer cancel()
	tx, err := c.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return page, err
	}
	defer tx.Rollback()
	var allowed bool
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM identities WHERE id=$1::uuid) AND NOT apgic_account_restricted($1::uuid)
 AND NOT EXISTS(SELECT 1 FROM delete_account_requests WHERE identity_id=$1::uuid AND state<>'REQUESTED')`, actor).Scan(&allowed); err != nil {
		return page, err
	}
	if !allowed {
		return page, specialist.ErrOfferNotAuthorized
	}
	source := strings.Replace(withdrawalSource, "clock_timestamp()", "transaction_timestamp()", 1) + reservationPageEligible
	args := []any{actor}
	tail := ""
	if anchorID != "" {
		anchor, e := scanReservationWithdrawal(tx.QueryRowContext(ctx, source+" AND h.id=$2::uuid", actor, anchorID))
		if errors.Is(e, specialist.ErrOfferNotAuthorized) {
			return page, specialist.ErrSlotConflict
		}
		if e != nil {
			return page, e
		}
		if reservationCursor(anchor) != after {
			return page, specialist.ErrSlotConflict
		}
		// The anchor is already proven eligible in this exact read snapshot.
		tail = " AND (" + reservationPageRank + ",s.starts_at,h.id) > (SELECT " + reservationPageRank + ",s.starts_at,h.id FROM booking_holds h JOIN booking_slots s ON s.id=h.slot_id LEFT JOIN bookings b ON b.hold_id=h.id WHERE h.id=$2::uuid AND h.client_identity_id=$1::uuid)"
		args = append(args, anchorID)
	}
	rows, err := tx.QueryContext(ctx, source+tail+" ORDER BY "+reservationPageRank+",s.starts_at,h.id LIMIT 51", args...)
	if err != nil {
		return page, err
	}
	for rows.Next() {
		item, e := scanReservationWithdrawal(rows)
		if e != nil {
			rows.Close()
			return page, e
		}
		page.Items = append(page.Items, item)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return page, err
	}
	if len(page.Items) > 50 {
		page.Items = page.Items[:50]
		page.NextCursor = reservationCursor(page.Items[49])
	}
	if err = tx.Commit(); err != nil {
		return specialist.ReservationPage{}, err
	}
	return page, nil
}
func (c *Checker) WithdrawClientReservation(ctx context.Context, actor, hold, revision string) (specialist.ReservationWithdrawal, error) {
	var out specialist.ReservationWithdrawal
	if !financeUUIDPattern.MatchString(actor) || !financeUUIDPattern.MatchString(hold) || len(revision) != 64 {
		return out, specialist.ErrSlotInvalid
	}
	if _, err := hex.DecodeString(revision); err != nil {
		return out, specialist.ErrSlotInvalid
	}
	ctx, cancel := context.WithTimeout(ctx, specialistWriteTimeout)
	defer cancel()
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	// Same checkout serialization before hold/booking locks prevents release
	// after a competing order snapshot was admitted.
	if _, err = tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1,7301))", actor); err != nil {
		return out, err
	}
	if _, err = tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1,0))", "apgic:checkout:"+hold); err != nil {
		return out, err
	}
	var locked string
	err = tx.QueryRowContext(ctx, `SELECT h.id::text FROM booking_holds h JOIN booking_slots s ON s.id=h.slot_id
 WHERE h.id=$1::uuid AND h.client_identity_id=$2::uuid AND s.tenant_scope='specialist/live'
 AND NOT apgic_account_restricted($2::uuid)
 AND NOT EXISTS(SELECT 1 FROM delete_account_requests WHERE identity_id=$2::uuid AND state<>'REQUESTED')
 FOR UPDATE OF h`, hold, actor).Scan(&locked)
	if errors.Is(err, sql.ErrNoRows) {
		return out, specialist.ErrOfferNotAuthorized
	}
	if err != nil {
		return out, err
	}
	err = tx.QueryRowContext(ctx, "SELECT id::text FROM bookings WHERE hold_id=$1::uuid FOR UPDATE", hold).Scan(&locked)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return out, err
	}
	out, err = scanReservationWithdrawal(tx.QueryRowContext(ctx, withdrawalSource+" AND h.id=$2::uuid", actor, hold))
	if err != nil {
		return out, err
	}
	if out.State == "CANCELLED" || out.State == "EXPIRED" {
		var same bool
		err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM audit_records WHERE actor_id=$1 AND action='BOOKING_WITHDRAWAL'
   AND policy_version='client-unfunded-withdrawal-v1' AND old_state->>'hold_id'=$2 AND old_state->>'revision'=$3)`, actor, hold, revision).Scan(&same)
		if err != nil {
			return out, err
		}
		if same {
			return out, tx.Commit()
		}
		return out, specialist.ErrSlotConflict
	}
	if !out.CanWithdraw || out.Revision != revision {
		return out, specialist.ErrSlotConflict
	}
	prior := out
	if out.BookingMaterialized {
		if _, err = cancelUnfundedBookingTx(ctx, tx, out.BookingID); errors.Is(err, sql.ErrNoRows) {
			return out, specialist.ErrSlotConflict
		} else if err != nil {
			return out, err
		}
		if err = enqueueBookingCancellationProjectionTx(ctx, tx, out.BookingID); err != nil {
			return out, err
		}
	} else {
		result, e := tx.ExecContext(ctx, `UPDATE booking_holds SET state=CASE WHEN expires_at<=clock_timestamp() THEN 'EXPIRED' ELSE 'RELEASED' END,
   updated_at=GREATEST(clock_timestamp(),updated_at) WHERE id=$1::uuid AND state='ACTIVE'
   AND NOT EXISTS(SELECT 1 FROM bookings WHERE hold_id=$1::uuid)`, hold)
		if e != nil {
			return out, e
		}
		n, e := result.RowsAffected()
		if e != nil {
			return out, e
		}
		if n != 1 {
			return out, specialist.ErrSlotConflict
		}
	}
	out, err = scanReservationWithdrawal(tx.QueryRowContext(ctx, withdrawalSource+" AND h.id=$2::uuid", actor, hold))
	if err != nil {
		return out, err
	}
	id, err := persistentid.New()
	if err != nil {
		return out, err
	}
	resource := "hold:" + hold
	if prior.BookingMaterialized {
		resource = "booking:" + prior.BookingID
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO audit_records(id,actor_id,action,scope,resource_ref,old_state,new_state,reason,policy_version,correlation_id)
 VALUES($1::uuid,$2,'BOOKING_WITHDRAWAL','BOOKING',$3,jsonb_build_object('state',$4::text,'hold_id',$5::text,'revision',$6::text),
 jsonb_build_object('state',$7::text),'CLIENT_REQUEST_NO_ORDER','client-unfunded-withdrawal-v1',$8)`, id, actor, resource, prior.State, hold, revision, out.State, "client-withdrawal:"+id); err != nil {
		return out, err
	}
	return out, tx.Commit()
}
