package runtimepostgres

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/calendar"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/specialist"
)

// All parties use the existing booking-reschedule owner when a proposal is
// accepted. The proposal itself deliberately reserves no time or funds.
func (c *Checker) ProposeBookingReschedule(ctx context.Context, actor, bookingID, id string, start time.Time) (specialist.RescheduleRequest, error) {
	return c.proposeBookingReschedule(ctx, actor, bookingID, id, start, nil, nil)
}

// Both absolute and relative new proposals are anchored to the exact appointment seen.
// Legacy unanchored clients keep the existing compatibility entry point.
func (c *Checker) ProposeBookingRescheduleExpected(ctx context.Context, actor, bookingID, id string, start, originalStart, originalEnd time.Time) (specialist.RescheduleRequest, error) {
	if originalStart.IsZero() || !originalEnd.After(originalStart) {
		return specialist.RescheduleRequest{}, specialist.ErrSlotInvalid
	}
	return c.proposeBookingReschedule(ctx, actor, bookingID, id, start, &originalStart, &originalEnd)
}

func (c *Checker) proposeBookingReschedule(ctx context.Context, actor, bookingID, id string, start time.Time, expectedStart, expectedEnd *time.Time) (specialist.RescheduleRequest, error) {
	var out specialist.RescheduleRequest
	if !financeUUIDPattern.MatchString(actor) || !financeUUIDPattern.MatchString(bookingID) || !financeUUIDPattern.MatchString(id) || start.IsZero() || start.Second() != 0 || start.Nanosecond() != 0 {
		return out, specialist.ErrSlotInvalid
	}
	ctx, cancel := context.WithTimeout(ctx, specialistWriteTimeout)
	defer cancel()
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	// Bind the operation to the exact authenticated proposer and target.
	if _, err = tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1, 0))", "apgic:booking-reschedule:"+id); err != nil {
		return out, err
	}
	var oldActor, oldBooking string
	var oldStart, oldOriginalStart, oldOriginalEnd time.Time
	err = tx.QueryRowContext(ctx, `SELECT q.proposed_by::text,q.booking_id::text,q.proposed_start,s.starts_at,s.ends_at FROM booking_reschedule_requests q JOIN booking_slots s ON s.id=q.source_slot_id WHERE q.id=$1::uuid`, id).Scan(&oldActor, &oldBooking, &oldStart, &oldOriginalStart, &oldOriginalEnd)
	if err == nil {
		if oldActor != actor || oldBooking != bookingID || !oldStart.Equal(start) || (expectedStart != nil && (!oldOriginalStart.Equal(*expectedStart) || !oldOriginalEnd.Equal(*expectedEnd))) {
			return out, specialist.ErrSlotConflict
		}
	} else if errors.Is(err, sql.ErrNoRows) {
		result, e := tx.ExecContext(ctx, `INSERT INTO booking_reschedule_requests(id,booking_id,source_slot_id,source_hold_id,proposed_by,proposed_start)
   SELECT $1::uuid,b.id,b.slot_id,b.hold_id,$2::uuid,$4 FROM bookings b JOIN booking_slots s ON s.id=b.slot_id
   WHERE b.id=$3::uuid AND $2::uuid IN (b.client_identity_id,s.specialist_identity_id)
   AND b.client_identity_id<>s.specialist_identity_id AND NOT s.retired
   AND s.tenant_scope='specialist/live' AND b.state='CONFIRMED' AND b.starts_at>clock_timestamp()+interval '15 minutes'
   AND $4::timestamptz>clock_timestamp()+interval '15 minutes' AND $4<>b.starts_at
   AND NOT apgic_account_restricted($2::uuid)
   AND ($5::timestamptz IS NULL OR (b.starts_at=$5 AND b.ends_at=$6))`, id, actor, bookingID, start.UTC(), expectedStart, expectedEnd)
		if e != nil {
			return out, participantRescheduleError(e)
		}
		n, e := result.RowsAffected()
		if e != nil {
			return out, e
		}
		if n != 1 {
			if expectedStart != nil {
				var authorized bool
				e = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM bookings b JOIN booking_slots s ON s.id=b.slot_id WHERE b.id=$1::uuid AND $2::uuid IN (b.client_identity_id,s.specialist_identity_id) AND s.tenant_scope='specialist/live' AND NOT apgic_account_restricted($2::uuid))`, bookingID, actor).Scan(&authorized)
				if e != nil {
					return out, e
				}
				if authorized {
					return out, specialist.ErrSlotConflict
				}
			}
			return out, specialist.ErrOfferNotAuthorized
		}
	} else {
		return out, err
	}
	if err = tx.Commit(); err != nil {
		return out, participantRescheduleError(err)
	}
	return c.readRescheduleRequest(ctx, actor, bookingID, id)
}

const participantRequestState = `CASE WHEN q.state='PENDING' AND (b.slot_id<>q.source_slot_id OR b.hold_id IS DISTINCT FROM q.source_hold_id OR b.state<>'CONFIRMED' OR
 b.starts_at<=transaction_timestamp()+interval '15 minutes' OR q.proposed_start<=transaction_timestamp()+interval '15 minutes')
 THEN 'STALE' ELSE q.state END`

const participantRequestProjection = `SELECT q.id::text,q.booking_id::text,q.proposed_start,src.starts_at,src.ends_at,
 ` + participantRequestState + ` AS effective_state,q.proposed_by=$1::uuid,q.created_at
 FROM booking_reschedule_requests q JOIN bookings b ON b.id=q.booking_id
 JOIN booking_slots src ON src.id=q.source_slot_id
 WHERE q.booking_id=$2::uuid AND $1::uuid IN (b.client_identity_id,src.specialist_identity_id)
 AND NOT apgic_account_restricted($1::uuid)`

func scanRescheduleRequest(row interface{ Scan(...any) error }) (specialist.RescheduleRequest, error) {
	var q specialist.RescheduleRequest
	err := row.Scan(&q.ID, &q.BookingID, &q.ProposedStart, &q.OriginalStart, &q.OriginalEnd, &q.State, &q.Mine, &q.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return q, specialist.ErrOfferNotAuthorized
	}
	return q, err
}

func (c *Checker) readRescheduleRequest(ctx context.Context, actor, bookingID, id string) (specialist.RescheduleRequest, error) {
	return scanRescheduleRequest(c.db.QueryRowContext(ctx, participantRequestProjection+" AND q.id=$3::uuid", actor, bookingID, id))
}

const participantAppointmentSource = ` FROM bookings b JOIN booking_slots s ON s.id=b.slot_id
 WHERE b.id=$2::uuid AND $1::uuid IN (b.client_identity_id,s.specialist_identity_id)
 AND s.tenant_scope='specialist/live' AND NOT apgic_account_restricted($1::uuid)`

// ReadBookingCalendarExport uses the same canonical participant authority as
// the signed appointment/proposals view. One statement binds the appointment
// and all applied revisions, independent of external calendar availability.
func (c *Checker) ReadBookingCalendarExport(ctx context.Context, actor, bookingID string) (calendar.BookingExport, error) {
	var out calendar.BookingExport
	if !financeUUIDPattern.MatchString(actor) || !financeUUIDPattern.MatchString(bookingID) {
		return out, specialist.ErrSlotInvalid
	}
	ctx, cancel := context.WithTimeout(ctx, specialistWriteTimeout)
	defer cancel()
	err := c.db.QueryRowContext(ctx, `SELECT b.id::text,b.state,b.starts_at,b.ends_at,b.updated_at,
 (SELECT count(*) FROM booking_reschedules rev WHERE rev.booking_id=b.id)`+participantAppointmentSource, actor, bookingID).
		Scan(&out.BookingID, &out.State, &out.StartsAt, &out.EndsAt, &out.UpdatedAt, &out.Revision)
	if errors.Is(err, sql.ErrNoRows) {
		return calendar.BookingExport{}, specialist.ErrOfferNotAuthorized
	}
	return out, err
}

func (c *Checker) ReadBookingRescheduleRequests(ctx context.Context, actor, bookingID string) (specialist.RescheduleSnapshot, error) {
	return c.ReadBookingRescheduleRequestsWithReceipt(ctx, actor, bookingID, "")
}

// The exact receipt and current appointment share the same signed snapshot.
// The bounded history cannot evict an explicitly requested receipt.
func (c *Checker) ReadBookingRescheduleRequestsWithReceipt(ctx context.Context, actor, bookingID, receiptID string) (specialist.RescheduleSnapshot, error) {
	var out specialist.RescheduleSnapshot
	if !financeUUIDPattern.MatchString(actor) || !financeUUIDPattern.MatchString(bookingID) || (receiptID != "" && !financeUUIDPattern.MatchString(receiptID)) {
		return out, specialist.ErrSlotInvalid
	}
	ctx, cancel := context.WithTimeout(ctx, specialistWriteTimeout)
	defer cancel()
	// Both authority and appointment/proposal evidence belong to exactly the
	// same read snapshot; a concurrent acceptance cannot produce mixed state.
	tx, err := c.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	err = tx.QueryRowContext(ctx, `SELECT b.id::text,b.state,b.starts_at,b.ends_at`+participantAppointmentSource, actor, bookingID).Scan(&out.Booking.BookingID, &out.Booking.State, &out.Booking.StartsAt, &out.Booking.EndsAt)
	if errors.Is(err, sql.ErrNoRows) {
		return out, specialist.ErrOfferNotAuthorized
	}
	if err != nil {
		return out, err
	}
	rows, err := tx.QueryContext(ctx, participantRequestProjection+
		" ORDER BY CASE WHEN q.id=NULLIF($3,'')::uuid THEN 0 WHEN "+participantRequestState+"='PENDING' THEN 1 ELSE 2 END,q.created_at DESC,q.id LIMIT 100",
		actor, bookingID, receiptID)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	out.Requests = make([]specialist.RescheduleRequest, 0)
	for rows.Next() {
		q, e := scanRescheduleRequest(rows)
		if e != nil {
			return specialist.RescheduleSnapshot{}, e
		}
		out.Requests = append(out.Requests, q)
	}
	if err = rows.Err(); err != nil {
		return specialist.RescheduleSnapshot{}, err
	}
	if err = rows.Close(); err != nil {
		return specialist.RescheduleSnapshot{}, err
	}
	if err = tx.Commit(); err != nil {
		return specialist.RescheduleSnapshot{}, err
	}
	return out, nil
}

func (c *Checker) DecideBookingReschedule(ctx context.Context, actor, bookingID, id, decision string) (specialist.RescheduleRequest, error) {
	var out specialist.RescheduleRequest
	if !financeUUIDPattern.MatchString(actor) || !financeUUIDPattern.MatchString(bookingID) || !financeUUIDPattern.MatchString(id) {
		return out, specialist.ErrSlotInvalid
	}
	ctx, cancel := context.WithTimeout(ctx, specialistWriteTimeout)
	defer cancel()
	if decision == "ACCEPTED" {
		var source, profile string
		var start time.Time
		err := c.db.QueryRowContext(ctx, `SELECT q.source_slot_id::text,sp.id::text,q.proposed_start
   FROM booking_reschedule_requests q JOIN bookings b ON b.id=q.booking_id JOIN booking_slots s ON s.id=q.source_slot_id
   JOIN specialist_profiles sp ON sp.identity_id=s.specialist_identity_id
   WHERE q.id=$1::uuid AND q.booking_id=$2::uuid AND $3::uuid IN(b.client_identity_id,s.specialist_identity_id) AND q.proposed_by<>$3::uuid`, id, bookingID, actor).Scan(&source, &profile, &start)
		if errors.Is(err, sql.ErrNoRows) {
			return out, specialist.ErrOfferNotAuthorized
		}
		if err != nil {
			return out, err
		}
		target, err := catalogSlotUUID(publicSlotRef(profile, start))
		if err != nil {
			return out, err
		}
		err = c.rescheduleBooking(ctx, actor, bookingID, source, target, "", "participant agreed consultation transfer", id, [32]byte{}, time.Now().UTC(), "participant")
		if err != nil {
			return out, participantRescheduleError(err)
		}
	} else if decision == "DECLINED" || decision == "CANCELLED" {
		tx, err := c.db.BeginTx(ctx, nil)
		if err != nil {
			return out, err
		}
		defer tx.Rollback()
		if _, err = tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1, 0))", "apgic:booking-reschedule:"+id); err != nil {
			return out, err
		}
		result, err := tx.ExecContext(ctx, `UPDATE booking_reschedule_requests q SET state=$4,decided_by=$3::uuid,decided_at=clock_timestamp()
  FROM bookings b, booking_slots s WHERE q.id=$1::uuid AND q.booking_id=$2::uuid AND q.booking_id=b.id AND s.id=q.source_slot_id
  AND $3::uuid IN (b.client_identity_id,s.specialist_identity_id) AND (q.proposed_by=$3::uuid)=($4='CANCELLED')
  AND q.state='PENDING'`, id, bookingID, actor, decision)
		if err != nil {
			return out, participantRescheduleError(err)
		}
		n, e := result.RowsAffected()
		if e != nil {
			return out, e
		}
		if n == 0 {
			var same bool
			err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM booking_reschedule_requests q WHERE q.id=$1::uuid AND q.booking_id=$2::uuid AND q.decided_by=$3::uuid AND q.state=$4)`, id, bookingID, actor, decision).Scan(&same)
			if err != nil {
				return out, err
			}
			if !same {
				return out, specialist.ErrSlotConflict
			}
		}
		if err = tx.Commit(); err != nil {
			return out, participantRescheduleError(err)
		}
	} else {
		return out, specialist.ErrSlotInvalid
	}
	return c.readRescheduleRequest(ctx, actor, bookingID, id)
}

func participantRescheduleError(err error) error {
	if err != nil && (strings.Contains(err.Error(), "booking reschedule request invalid") || strings.Contains(err.Error(), "overlapping live specialist slot") || strings.Contains(err.Error(), "live booking offer no longer eligible") || strings.Contains(err.Error(), "booking_slots_live_identity_start_unique") || strings.Contains(err.Error(), "booking_slots_pkey")) {
		return specialist.ErrSlotConflict
	}
	return err
}

// Prepare the exact agreed time under the same transaction as the canonical
// paid transfer. An overlapping source is retired, not deleted or rewritten.
// Other specialists' slots, holds and bookings cannot be silently moved.
func prepareParticipantRescheduleSlot(ctx context.Context, tx *sql.Tx, actor, bookingID, sourceID, targetID, id, owner string, oldStart, oldEnd time.Time) error {
	var start time.Time
	var proposer, state, offer, profile string
	err := tx.QueryRowContext(ctx, `SELECT q.proposed_start,q.proposed_by::text,q.state,s.specialist_offer_id::text,sp.id::text
 FROM booking_reschedule_requests q JOIN booking_slots s ON s.id=q.source_slot_id
 JOIN specialist_profiles sp ON sp.identity_id=s.specialist_identity_id
 WHERE q.id=$1::uuid AND q.booking_id=$2::uuid AND q.source_slot_id=$3::uuid`, id, bookingID, sourceID).Scan(&start, &proposer, &state, &offer, &profile)
	if err != nil {
		return err
	}
	expected, err := catalogSlotUUID(publicSlotRef(profile, start))
	if err != nil {
		return err
	}
	if state != "PENDING" || actor == proposer || expected != targetID || start.Equal(oldStart) || !start.After(time.Now().UTC().Add(15*time.Minute)) {
		return specialist.ErrSlotConflict
	}
	end := start.Add(oldEnd.Sub(oldStart))
	// Lock the offer before the specialist's slot range, consistent with AddBookableSlot.
	if _, err = tx.ExecContext(ctx, "SELECT 1 FROM specialist_bookable_offers WHERE id=$1::uuid FOR SHARE", offer); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(hashtextextended('apgic:live-slot:'||$1::text,0))", owner); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE booking_reschedule_requests SET state='ACCEPTED',decided_by=$2::uuid,decided_at=clock_timestamp()
 WHERE id=$1::uuid AND state='PENDING'`, id, actor); err != nil {
		return participantRescheduleError(err)
	}
	// The specialist has accepted the exact time. Retire intersecting open
	// availability (not another participant's reservation), preserving history.
	// Lock all such slots first so the hold owner cannot win unnoticed.
	rows, err := tx.QueryContext(ctx, `SELECT id::text FROM booking_slots WHERE specialist_identity_id=$1::uuid
   AND tenant_scope='specialist/live' AND NOT retired AND id<>$2::uuid
   AND starts_at<$4 AND ends_at>$3 ORDER BY id FOR UPDATE`, owner, targetID, start, end)
	if err != nil {
		return err
	}
	var conflicts []string
	for rows.Next() {
		var slot string
		if err = rows.Scan(&slot); err != nil {
			rows.Close()
			return err
		}
		conflicts = append(conflicts, slot)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	for _, slot := range conflicts {
		if slot != sourceID {
			var occupied bool
			err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM bookings WHERE slot_id=$1::uuid AND state IN('HELD','PENDING_PAYMENT','CONFIRMED')) OR
   EXISTS(SELECT 1 FROM booking_holds WHERE slot_id=$1::uuid AND state='ACTIVE' AND expires_at>clock_timestamp())`, slot).Scan(&occupied)
			if err != nil {
				return err
			}
			if occupied {
				return specialist.ErrSlotConflict
			}
		}
		if _, err = tx.ExecContext(ctx, `UPDATE booking_slots SET retired=true,schedule_revision_id=$2::uuid WHERE id=$1::uuid AND NOT retired`, slot, id); err != nil {
			return err
		}
	}

	var storedStart, storedEnd time.Time
	var storedOwner, storedOffer string
	var retired bool
	err = tx.QueryRowContext(ctx, `SELECT starts_at,ends_at,specialist_identity_id::text,COALESCE(specialist_offer_id::text,''),retired
 FROM booking_slots WHERE id=$1::uuid FOR UPDATE`, targetID).Scan(&storedStart, &storedEnd, &storedOwner, &storedOffer, &retired)
	if errors.Is(err, sql.ErrNoRows) {
		_, err = tx.ExecContext(ctx, `INSERT INTO booking_slots(id,specialist_identity_id,tenant_scope,starts_at,ends_at,exclusive,specialist_offer_id,schedule_revision_id)
  VALUES($1::uuid,$2::uuid,'specialist/live',$3,$4,true,$5::uuid,$6::uuid)`, targetID, owner, start, end, offer, id)
	} else if err == nil {
		if storedOwner != owner || storedOffer != offer || !storedStart.Equal(start) || !storedEnd.Equal(end) {
			return specialist.ErrSlotConflict
		}
		if retired {
			_, err = tx.ExecContext(ctx, `UPDATE booking_slots SET retired=false,schedule_revision_id=$2::uuid WHERE id=$1::uuid`, targetID, id)
		}
	}
	return participantRescheduleError(err)
}
