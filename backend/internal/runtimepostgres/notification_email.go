package runtimepostgres

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/notification"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/persistentid"
)

// DeliverWaitlistEmail uses the canonical intent and delivery claim. SMTP
// acceptance is SENT, never DELIVERED. A reserved uncertain send is not replayed.
func (c *Checker) DeliverWaitlistEmail(ctx context.Context, provider string, limit int, send func(context.Context, string) error) (int, error) {
	if c == nil || c.db == nil || ctx == nil || !academyMediaUUID(provider) || limit < 1 || limit > 1000 || send == nil {
		return 0, notification.ErrInvalidDelivery
	}
	cycle, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	var enabled bool
	if err := c.db.QueryRowContext(cycle, `SELECT EXISTS(SELECT 1 FROM connector_instances WHERE id=$1::uuid
		AND capability_class='NOTIFICATION_PROVIDER' AND provider_kind='SMTP' AND status='ACTIVE')`, provider).Scan(&enabled); err != nil {
		return 0, err
	}
	if !enabled {
		return 0, notification.ErrInvalidDelivery
	}
	rows, err := c.db.QueryContext(cycle, `SELECT i.id::text,i.waitlist_id::text,i.recipient_identity_id::text,i.idempotency_key,i.created_at
		FROM notification_intents i JOIN client_waitlist w ON w.id=i.waitlist_id
		JOIN account_email_credentials a ON a.identity_id=i.recipient_identity_id
		WHERE i.purpose='WAITLIST_AVAILABLE' AND i.not_before<=clock_timestamp() AND i.expires_at>clock_timestamp()
		AND w.identity_id=i.recipient_identity_id AND w.availability_notified_at=i.waitlist_notice_at
		AND w.before_at>clock_timestamp() AND NOT apgic_account_restricted(w.identity_id)
		AND NOT EXISTS(SELECT 1 FROM booking_holds h LEFT JOIN bookings b ON b.hold_id=h.id
			WHERE h.waitlist_id=w.id AND ((h.state='ACTIVE' AND h.expires_at>clock_timestamp()) OR b.state IN ('PENDING_PAYMENT','CONFIRMED')))
		AND NOT EXISTS(SELECT 1 FROM booking_reschedules r WHERE r.id=w.id)
		AND NOT EXISTS(SELECT 1 FROM delete_account_requests d WHERE d.identity_id=w.identity_id AND d.state<>'REQUESTED')
		AND NOT EXISTS(SELECT 1 FROM notification_email_dispatches q WHERE q.intent_id=i.id)
		ORDER BY i.created_at,i.id LIMIT $1`, limit)
	if err != nil {
		return 0, err
	}
	type candidate struct {
		intent notification.Intent
		owner  string
	}
	var candidates []candidate
	for rows.Next() {
		var item candidate
		if err = rows.Scan(&item.intent.ID, &item.intent.WaitlistID, &item.owner, &item.intent.IdempotencyKey, &item.intent.CreatedAt); err != nil {
			rows.Close()
			return 0, err
		}
		item.intent.Purpose = "WAITLIST_AVAILABLE"
		item.intent.DataClass = "PERSONAL"
		item.intent.Transactional = true
		candidates = append(candidates, item)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return 0, err
	}
	service, err := notification.NewTransportService(c)
	if err != nil {
		return 0, err
	}
	policy, err := notification.NewDeliveryPolicy("waitlist-email-v1", []notification.Channel{notification.ChannelEmail}, false, false)
	if err != nil {
		return 0, err
	}
	var count int
	var cycleErr error
	for _, item := range candidates {
		if cycle.Err() != nil {
			return count, errors.Join(cycleErr, cycle.Err())
		}
		delivery, err := persistentid.New()
		if err != nil {
			return count, err
		}
		audit, err := persistentid.New()
		if err != nil {
			return count, err
		}
		plan, _, err := service.Claim(cycle, item.intent, notification.DeliveryRequest{
			DeliveryID: delivery, AuditID: audit, ActorID: "system:notification",
			Channel: notification.ChannelEmail, EndpointRef: "verified-account/" + item.owner,
			ProviderInstanceID: provider, OccurredAt: time.Now().UTC(),
		}, policy)
		if err != nil {
			cycleErr = errors.Join(cycleErr, err)
			continue
		}
		if plan.State != notification.DeliveryPending {
			continue
		}
		recipient, err := c.reserveWaitlistEmail(cycle, plan)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			cycleErr = errors.Join(cycleErr, err)
			continue
		}
		attempt, stop := context.WithTimeout(cycle, 15*time.Second)
		err = send(attempt, recipient)
		stop()
		if err != nil {
			// A transport failure may occur after SMTP accepted DATA.
			// Keep the durable reservation and expose uncertainty in admin.
			cycleErr = errors.Join(cycleErr, errors.New("waitlist SMTP outcome uncertain"))
			continue
		}
		_, err = c.db.ExecContext(cycle, `UPDATE notification_deliveries SET state='SENT',
			updated_at=GREATEST(updated_at,clock_timestamp()) WHERE id=$1::uuid AND state='PENDING'`, plan.DeliveryID)
		if err != nil {
			cycleErr = errors.Join(cycleErr, err)
			continue
		}
		count++
	}
	return count, cycleErr
}

// The dispatch reservation is the final authorization boundary. Lock the
// current preference so concurrent edit/delete is ordered against dispatch.
func (c *Checker) reserveWaitlistEmail(ctx context.Context, plan notification.DeliveryPlan) (string, error) {
	var recipient string
	err := c.db.QueryRowContext(ctx, `WITH eligible AS (
		SELECT d.id,i.id AS intent_id,a.email FROM notification_deliveries d
		JOIN notification_intents i ON i.id=d.intent_id
		JOIN client_waitlist w ON w.id=i.waitlist_id
		JOIN account_email_credentials a ON a.identity_id=i.recipient_identity_id
		JOIN connector_instances p ON p.id=d.provider_instance_id
		WHERE d.id=$1::uuid AND d.intent_id=$2::uuid AND d.provider_instance_id=$3::uuid
		AND d.state='PENDING' AND d.channel='EMAIL' AND i.purpose='WAITLIST_AVAILABLE'
		AND d.endpoint_ref='verified-account/'||i.recipient_identity_id::text
		AND p.capability_class='NOTIFICATION_PROVIDER' AND p.provider_kind='SMTP' AND p.status='ACTIVE'
		AND i.channel_preferences->>'EMAIL'='true' AND i.not_before<=clock_timestamp() AND i.expires_at>clock_timestamp()
		AND w.identity_id=i.recipient_identity_id AND w.availability_notified_at=i.waitlist_notice_at
		AND w.before_at>clock_timestamp() AND NOT apgic_account_restricted(w.identity_id)
		AND NOT EXISTS(SELECT 1 FROM booking_holds h LEFT JOIN bookings b ON b.hold_id=h.id
			WHERE h.waitlist_id=w.id AND ((h.state='ACTIVE' AND h.expires_at>clock_timestamp()) OR b.state IN ('PENDING_PAYMENT','CONFIRMED')))
		AND NOT EXISTS(SELECT 1 FROM booking_reschedules r WHERE r.id=w.id)
		AND NOT EXISTS(SELECT 1 FROM delete_account_requests x WHERE x.identity_id=w.identity_id AND x.state<>'REQUESTED')
		FOR UPDATE OF w,d
	), reserved AS (
		INSERT INTO notification_email_dispatches(delivery_id,intent_id)
		SELECT id,intent_id FROM eligible ON CONFLICT DO NOTHING RETURNING delivery_id
	)
	SELECT e.email FROM eligible e JOIN reserved r ON r.delivery_id=e.id`, plan.DeliveryID, plan.IntentID, plan.ProviderInstanceID).Scan(&recipient)
	return recipient, err
}
