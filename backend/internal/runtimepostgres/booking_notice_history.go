package runtimepostgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/clientpersonal"
)

// Both the legacy projection and keyset history use the same canonical booking
// recipient/provenance predicate. The waitlist branch has its own existing owner.
const bookingNoticeEligibilitySQL = ` FROM notification_intents n JOIN bookings b ON b.id=n.booking_id JOIN booking_slots s ON s.id=b.slot_id
 WHERE n.recipient_identity_id=$1::uuid AND s.tenant_scope='specialist/live'
 AND ((n.purpose IN ('BOOKING_CONFIRMED','BOOKING_RESCHEDULED','BOOKING_CANCELLED','BOOKING_REFUND_CONFIRMED') AND b.client_identity_id=$1::uuid)
 OR (n.purpose IN ('BOOKING_RESCHEDULED_SPECIALIST','BOOKING_CANCELLED_SPECIALIST') AND s.specialist_identity_id=$1::uuid))
 AND (
 (n.purpose='BOOKING_CONFIRMED' AND n.idempotency_key='booking-confirmed:'||b.id::text)
 OR (n.purpose='BOOKING_CANCELLED' AND n.idempotency_key='admin-booking-cancelled:'||b.id::text)
 OR (n.purpose='BOOKING_CANCELLED_SPECIALIST' AND n.idempotency_key='admin-booking-cancelled-specialist:'||b.id::text)
 OR (n.purpose='BOOKING_RESCHEDULED' AND EXISTS(SELECT 1 FROM booking_reschedules r WHERE r.booking_id=b.id AND n.idempotency_key='booking-rescheduled:'||r.id::text))
 OR (n.purpose='BOOKING_RESCHEDULED_SPECIALIST' AND EXISTS(SELECT 1 FROM booking_reschedules r WHERE r.booking_id=b.id AND n.idempotency_key='booking-rescheduled-specialist:'||r.id::text))
 OR (n.purpose='BOOKING_REFUND_CONFIRMED' AND n.idempotency_key='booking-refund-confirmed:'||n.refund_request_id::text)
 )`
const noticeDeliveryProjectionSQL = ` COALESCE((SELECT json_agg(json_build_object('channel',d.channel,'state',d.state,'count',d.total) ORDER BY d.channel,d.state)
 FROM (SELECT channel,state,count(*) total FROM notification_deliveries WHERE intent_id=n.id GROUP BY channel,state) d),'[]'::json)::text
`

// ReadBookingNotices reads only immutable notices for which the signed actor
// is both the actual recipient and the canonical participant of a live booking.
func (c *Checker) ReadBookingNotices(ctx context.Context, identity string) (clientpersonal.BookingNoticePage, error) {
	out := clientpersonal.BookingNoticePage{IdentityID: identity, Items: []clientpersonal.BookingNotice{}}
	if c == nil || c.db == nil {
		return out, fmt.Errorf("postgres unavailable")
	}
	ctx, cancel := context.WithTimeout(ctx, clientPersonalTimeout)
	defer cancel()
	tx, err := c.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	var allowed bool
	err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM identities WHERE id=$1::uuid) AND NOT apgic_account_restricted($1::uuid)
 AND NOT EXISTS(SELECT 1 FROM delete_account_requests WHERE identity_id=$1::uuid AND state<>'REQUESTED')`, identity).Scan(&allowed)
	if err != nil {
		return out, err
	}
	if !allowed {
		return out, clientpersonal.ErrBookingNoticeDenied
	}
	rows, err := tx.QueryContext(ctx, `SELECT n.id::text,n.booking_id::text,n.purpose,n.created_at,
 CASE WHEN n.purpose IN ('BOOKING_RESCHEDULED_SPECIALIST','BOOKING_CANCELLED_SPECIALIST') THEN 'SPECIALIST' ELSE 'CLIENT' END,
`+noticeDeliveryProjectionSQL+bookingNoticeEligibilitySQL+`
 ORDER BY n.created_at DESC,n.id DESC LIMIT $2`, identity, clientpersonal.BookingNoticeLimit+1)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var item clientpersonal.BookingNotice
		var deliveries string
		if err = rows.Scan(&item.ID, &item.BookingID, &item.Purpose, &item.CreatedAt, &item.RecipientRole, &deliveries); err != nil {
			return out, err
		}
		if err = json.Unmarshal([]byte(deliveries), &item.Deliveries); err != nil {
			return out, err
		}
		out.Items = append(out.Items, item)
	}
	if err = rows.Err(); err != nil {
		return out, err
	}
	if err = rows.Close(); err != nil {
		return out, err
	}
	if len(out.Items) > clientpersonal.BookingNoticeLimit {
		out.Items = out.Items[:clientpersonal.BookingNoticeLimit]
		out.Truncated = true
	}
	if err = tx.Commit(); err != nil {
		return out, err
	}
	return out, nil
}
