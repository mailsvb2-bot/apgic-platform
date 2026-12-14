package runtimepostgres

import (
	"context"
	"database/sql"
	"errors"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/demand"
)

func (c *Checker) SaveWaitlist(ctx context.Context, owner string, r demand.WaitRequest) (demand.WaitRequest, error) {
	ctx, cancel := context.WithTimeout(ctx, journeyWriteTimeout)
	defer cancel()
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return r, err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('apgic:waitlist:'||$1,0))`, owner); err != nil {
		return r, err
	}
	var valid bool
	err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM help_intents i WHERE i.id::text=$2 AND i.identity_id::text=$1 AND i.state='CONFIRMED')
 AND NOT apgic_account_restricted($1::uuid)
 AND ($3<>'SPECIFIC' OR EXISTS(SELECT 1 FROM specialist_profiles p WHERE p.id::text=$4 AND p.review_state='APPROVED' AND p.profile_complete))
 AND ($3<>'EARLIER' OR EXISTS(SELECT 1 FROM bookings b JOIN booking_holds h ON h.id=b.hold_id WHERE b.id::text=$5 AND b.client_identity_id::text=$1 AND b.state='CONFIRMED' AND h.help_intent_id::text=$2 AND b.starts_at=$6))
 AND $6>clock_timestamp()`, owner, r.IntentID, r.Mode, r.SpecialistID, r.BookingID, r.Before).Scan(&valid)
	if err != nil {
		return r, err
	}
	if !valid {
		return r, demand.ErrWaitlistInvalid
	}
	// Completed earlier requests are replaceable preferences. Their immutable
	// booking revision and audit remain the replay authority.
	if _, err = tx.ExecContext(ctx, `DELETE FROM client_waitlist w WHERE w.identity_id::text=$1 AND w.booking_id::text=$2 AND w.mode='EARLIER' AND EXISTS(SELECT 1 FROM booking_reschedules r WHERE r.id=w.id)`, owner, r.BookingID); err != nil {
		return r, err
	}
	err = tx.QueryRowContext(ctx, `SELECT id::text FROM client_waitlist WHERE identity_id::text=$1 AND intent_id::text=$2 AND mode=$3 AND COALESCE(specialist_id::text,'')=$4 AND COALESCE(booking_id::text,'')=$5`, owner, r.IntentID, r.Mode, r.SpecialistID, r.BookingID).Scan(&r.ID)
	if err == nil {
		var activeCount int
		if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM client_waitlist w WHERE identity_id::text=$1 AND id<>$2::uuid AND before_at>clock_timestamp() AND NOT EXISTS(SELECT 1 FROM booking_reschedules r WHERE r.id=w.id)`, owner, r.ID).Scan(&activeCount); err != nil {
			return r, err
		}
		if activeCount >= 20 {
			return r, demand.ErrWaitlistInvalid
		}
		var updated sql.Result
		updated, err = tx.ExecContext(ctx, `UPDATE client_waitlist SET before_at=$2, availability_notified_at=CASE WHEN before_at IS DISTINCT FROM $2 THEN NULL ELSE availability_notified_at END, availability_checked_at=CASE WHEN before_at IS DISTINCT FROM $2 THEN NULL ELSE availability_checked_at END WHERE id=$1::uuid AND NOT EXISTS(SELECT 1 FROM booking_reschedules r WHERE r.id=client_waitlist.id)`, r.ID, r.Before)
		if err == nil {
			var n int64
			n, err = updated.RowsAffected()
			if err == nil && n != 1 {
				return r, demand.ErrWaitlistInvalid
			}
		}
	} else if errors.Is(err, sql.ErrNoRows) {
		var count int
		if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM client_waitlist w WHERE identity_id::text=$1 AND before_at>clock_timestamp() AND NOT EXISTS(SELECT 1 FROM booking_reschedules r WHERE r.id=w.id)`, owner).Scan(&count); err != nil {
			return r, err
		}
		if count >= 20 {
			return r, demand.ErrWaitlistInvalid
		}
		// Generate the ID in PostgreSQL only on first persistence.
		err = tx.QueryRowContext(ctx, `INSERT INTO client_waitlist(id,identity_id,intent_id,mode,specialist_id,booking_id,before_at) VALUES(gen_random_uuid(),$1::uuid,$2::uuid,$3,NULLIF($4,'')::uuid,NULLIF($5,'')::uuid,$6) RETURNING id::text`, owner, r.IntentID, r.Mode, r.SpecialistID, r.BookingID, r.Before).Scan(&r.ID)
	}
	if err != nil {
		return r, err
	}
	return r, tx.Commit()
}

func (c *Checker) ReadWaitlist(ctx context.Context, owner string) ([]demand.WaitRequest, error) {
	ctx, cancel := context.WithTimeout(ctx, journeyWriteTimeout)
	defer cancel()
	rows, err := c.db.QueryContext(ctx, `SELECT id::text,intent_id::text,mode,COALESCE(specialist_id::text,''),COALESCE(booking_id::text,''),before_at,EXISTS(SELECT 1 FROM booking_reschedules r WHERE r.id=client_waitlist.id),availability_notified_at FROM client_waitlist WHERE identity_id::text=$1 AND NOT apgic_account_restricted(identity_id) ORDER BY created_at,id`, owner)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]demand.WaitRequest, 0)
	for rows.Next() {
		var r demand.WaitRequest
		if err = rows.Scan(&r.ID, &r.IntentID, &r.Mode, &r.SpecialistID, &r.BookingID, &r.Before, &r.Rescheduled, &r.AvailabilityNotifiedAt); err != nil {
			return nil, err
		}
		result = append(result, r)
	}
	return result, rows.Err()
}

func (c *Checker) DeleteWaitlist(ctx context.Context, owner, id string) error {
	ctx, cancel := context.WithTimeout(ctx, journeyWriteTimeout)
	defer cancel()
	res, err := c.db.ExecContext(ctx, `DELETE FROM client_waitlist WHERE identity_id::text=$1 AND id::text=$2`, owner, id)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err == nil && n == 0 {
		return demand.ErrWaitlistNotFound
	}
	return err
}
