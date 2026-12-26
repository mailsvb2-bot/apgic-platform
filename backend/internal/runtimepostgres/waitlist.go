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
 AND NOT EXISTS(SELECT 1 FROM delete_account_requests WHERE identity_id=$1::uuid AND state<>'REQUESTED')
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
	tx, err := c.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var allowed bool
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM identities WHERE id=$1::uuid) AND NOT apgic_account_restricted($1::uuid)
    AND NOT EXISTS(SELECT 1 FROM delete_account_requests WHERE identity_id=$1::uuid AND state<>'REQUESTED')`, owner).Scan(&allowed); err != nil {
		return nil, err
	}
	if !allowed {
		return nil, demand.ErrWaitlistDenied
	}
	rows, err := tx.QueryContext(ctx, `SELECT w.id::text,w.intent_id::text,w.mode,COALESCE(w.specialist_id::text,''),COALESCE(w.booking_id::text,''),w.before_at,
    EXISTS(SELECT 1 FROM booking_reschedules r WHERE r.id=w.id),w.availability_notified_at,
    n.id::text,n.waitlist_notice_at,
    CASE WHEN n.id IS NULL THEN NULL
      WHEN dispatch.delivery_id IS NOT NULL AND delivery.state='DELIVERED' THEN 'DELIVERED'
      WHEN dispatch.delivery_id IS NOT NULL AND delivery.state='SENT' THEN 'SENT'
      WHEN dispatch.delivery_id IS NOT NULL AND delivery.state='SUPPRESSED' THEN 'SUPPRESSED'
      WHEN dispatch.delivery_id IS NOT NULL THEN 'DISPATCH_UNCONFIRMED'
      WHEN NOT EXISTS(SELECT 1 FROM account_email_credentials a WHERE a.identity_id=w.identity_id) THEN 'NO_VERIFIED_EMAIL'
      WHEN EXISTS(SELECT 1 FROM notification_deliveries d WHERE d.intent_id=n.id AND d.channel='EMAIL' AND d.state='PENDING') THEN 'QUEUED'
      ELSE 'REGISTERED'
    END
    FROM client_waitlist w
    LEFT JOIN notification_intents n ON n.waitlist_id=w.id AND n.recipient_identity_id=w.identity_id
      AND n.purpose='WAITLIST_AVAILABLE' AND n.waitlist_notice_at=w.availability_notified_at
      AND n.expires_at=w.before_at AND n.created_at=n.waitlist_notice_at
      AND n.idempotency_key='waitlist:'||w.id::text||':'||extract(epoch from n.waitlist_notice_at)::text
    LEFT JOIN notification_email_dispatches dispatch ON dispatch.intent_id=n.id
    LEFT JOIN notification_deliveries delivery ON delivery.id=dispatch.delivery_id AND delivery.intent_id=n.id AND delivery.channel='EMAIL'
    WHERE w.identity_id=$1::uuid ORDER BY w.created_at,w.id`, owner)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]demand.WaitRequest, 0)
	for rows.Next() {
		var r demand.WaitRequest
		var noticeID, noticeState sql.NullString
		var episode sql.NullTime
		if err = rows.Scan(&r.ID, &r.IntentID, &r.Mode, &r.SpecialistID, &r.BookingID, &r.Before, &r.Rescheduled, &r.AvailabilityNotifiedAt,
			&noticeID, &episode, &noticeState); err != nil {
			return nil, err
		}
		if noticeID.Valid && episode.Valid && noticeState.Valid {
			r.AvailabilityNotice = &demand.WaitlistNoticeEvidence{IntentID: noticeID.String, EpisodeAt: episode.Time, State: noticeState.String}
		}
		result = append(result, r)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	if err = rows.Close(); err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return result, nil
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
