package runtimepostgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/demand"
)

// QueueWaitlistAvailability uses the existing demand matching owner. The
// marker and canonical intent commit together; neither proves delivery.
func (c *Checker) QueueWaitlistAvailability(ctx context.Context, limit int) (int, error) {
	if limit < 1 || limit > 1000 {
		return 0, fmt.Errorf("invalid waitlist batch size")
	}
	rows, err := c.db.QueryContext(ctx, `SELECT w.identity_id::text
		FROM client_waitlist w
		WHERE w.before_at>clock_timestamp()
		AND NOT apgic_account_restricted(w.identity_id)
		AND NOT EXISTS(SELECT 1 FROM booking_holds h LEFT JOIN bookings b ON b.hold_id=h.id
			WHERE h.waitlist_id=w.id AND ((h.state='ACTIVE' AND h.expires_at>clock_timestamp()) OR b.state IN ('PENDING_PAYMENT','CONFIRMED')))
		AND NOT EXISTS(SELECT 1 FROM booking_reschedules r WHERE r.id=w.id)
		AND NOT EXISTS(SELECT 1 FROM delete_account_requests d WHERE d.identity_id=w.identity_id AND d.state<>'REQUESTED')
		GROUP BY w.identity_id
		ORDER BY min(w.availability_checked_at) NULLS FIRST, w.identity_id LIMIT $1`, limit)
	if err != nil {
		return 0, err
	}
	var owners []string
	for rows.Next() {
		var owner string
		if err = rows.Scan(&owner); err != nil {
			rows.Close()
			return 0, err
		}
		owners = append(owners, owner)
	}
	err = rows.Err()
	rows.Close()
	if err != nil || len(owners) == 0 {
		return 0, err
	}
	service, err := demand.NewLiveServiceWithStoresAndSpecialists(nil, c, c, c)
	if err != nil {
		return 0, err
	}
	count := 0
	var cycleErr error
	for _, owner := range owners {
		// Advance even unmatched owners so a fixed batch cannot starve later owners.
		if _, err := c.db.ExecContext(ctx, `UPDATE client_waitlist SET availability_checked_at=clock_timestamp()
			WHERE identity_id::text=$1 AND before_at>clock_timestamp()
			AND NOT EXISTS(SELECT 1 FROM booking_reschedules r WHERE r.id=client_waitlist.id)`, owner); err != nil {
			cycleErr = errors.Join(cycleErr, err)
			continue
		}
		views, err := service.Waitlist(ctx, owner)
		if err != nil {
			cycleErr = errors.Join(cycleErr, err)
			continue
		}
		for _, view := range views {
			if view.Hold != nil || view.Request.Rescheduled {
				continue
			}
			// The marker identifies an availability episode, not the lifetime of a
			// preference. Rearm after the canonical candidates disappear so a later
			// cancellation or newly published time can notify this client again.
			// Keep the immutable intent; its marker mismatch suppresses stale claims
			// and dispatch reservations. Do not disturb an already acquired hold.
			if len(view.Candidates) == 0 {
				if marker := view.Request.AvailabilityNotifiedAt; marker != nil {
					_, err := c.db.ExecContext(ctx, `UPDATE client_waitlist w SET availability_notified_at=NULL
						WHERE w.id=$1::uuid AND w.identity_id=$2::uuid AND w.availability_notified_at=$3
						AND w.before_at>clock_timestamp() AND NOT apgic_account_restricted(w.identity_id)
						AND NOT EXISTS(SELECT 1 FROM booking_reschedules r WHERE r.id=w.id)
						AND NOT EXISTS(SELECT 1 FROM booking_holds h LEFT JOIN bookings b ON b.hold_id=h.id
							WHERE h.waitlist_id=w.id AND ((h.state='ACTIVE' AND h.expires_at>clock_timestamp()) OR b.state IN ('PENDING_PAYMENT','CONFIRMED')))`, view.Request.ID, owner, *marker)
					if err != nil {
						cycleErr = errors.Join(cycleErr, err)
					}
				}
				continue
			}
			if view.Request.AvailabilityNotifiedAt != nil {
				continue
			}
			result, err := c.db.ExecContext(ctx, `WITH marked AS (UPDATE client_waitlist w SET availability_notified_at=clock_timestamp()
				WHERE w.id=$1::uuid AND w.identity_id=$2::uuid AND w.availability_notified_at IS NULL
				AND w.before_at=$3 AND w.before_at>clock_timestamp() AND NOT apgic_account_restricted(w.identity_id)
				AND NOT EXISTS(SELECT 1 FROM booking_holds h LEFT JOIN bookings b ON b.hold_id=h.id
					WHERE h.waitlist_id=w.id AND ((h.state='ACTIVE' AND h.expires_at>clock_timestamp()) OR b.state IN ('PENDING_PAYMENT','CONFIRMED')))
				AND NOT EXISTS(SELECT 1 FROM booking_reschedules r WHERE r.id=w.id)
				AND NOT EXISTS(SELECT 1 FROM delete_account_requests d WHERE d.identity_id=w.identity_id AND d.state<>'REQUESTED')
			RETURNING w.id,w.identity_id,w.availability_notified_at,w.before_at)
			INSERT INTO notification_intents(id,waitlist_id,waitlist_notice_at,purpose,idempotency_key,transactional,data_class,
			channel_policy_version,created_at,recipient_identity_id,template_version,channel_preferences,not_before,expires_at,consent_basis,sensitive_preview_policy)
			SELECT gen_random_uuid(),id,availability_notified_at,'WAITLIST_AVAILABLE',
			'waitlist:'||id::text||':'||extract(epoch from availability_notified_at)::text,true,'PERSONAL',
			'waitlist-email-v1',availability_notified_at,identity_id,'waitlist-available-v1',
			'{"PUSH":false,"EMAIL":true,"SMS":false}'::jsonb,availability_notified_at,before_at,'REQUESTED_WAITLIST','GENERIC_ONLY'
			FROM marked`, view.Request.ID, owner, view.Request.Before)
			if err != nil {
				cycleErr = errors.Join(cycleErr, err)
				continue
			}
			n, err := result.RowsAffected()
			if err != nil {
				cycleErr = errors.Join(cycleErr, err)
				continue
			}
			count += int(n)
		}
	}
	return count, cycleErr
}
