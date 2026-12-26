package runtimepostgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/demand"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/persistentid"
)

// Called inside the exact signed capture transaction after booking confirmation.
// An intent is not provider delivery; no external send occurs here.
func persistBookingConfirmationNoticeTx(ctx context.Context, tx *sql.Tx, bookingID string) error {
	id, err := persistentid.FromRef("booking-confirmed-notice", bookingID)
	if err != nil {
		return err
	}
	var reason string
	err = tx.QueryRowContext(ctx, `SELECT reason_code FROM apgic_create_notification_intent(
 $1::uuid,$2::uuid,'BOOKING_CONFIRMED',$3,'TRANSACTIONAL_BOOKING','notification-v1',clock_timestamp())`,
		id, bookingID, "booking-confirmed:"+bookingID).Scan(&reason)
	if err != nil {
		return err
	}
	if reason != "NOTIF_INTENT_CREATED" && reason != "NOTIF_INTENT_DUPLICATE" {
		return fmt.Errorf("booking confirmation notification: %s", reason)
	}
	return nil
}

// LiveBookingNotice returns committed notification intent evidence, not a
// fabricated in-memory notice or proof of notification transport. Current
// booking ownership is checked again at the database boundary.
func (c *Checker) LiveBookingNotice(bookingID, identityID string) (*demand.BookingNotice, error) {
	if c == nil || c.db == nil || !academyMediaUUID(bookingID) || !academyMediaUUID(identityID) {
		return nil, demand.ErrOrderNotFound
	}
	ctx, cancel := academyContext()
	defer cancel()
	var out demand.BookingNotice
	err := c.db.QueryRowContext(ctx, `SELECT n.id::text,n.booking_id::text,n.purpose,n.transactional
 FROM notification_intents n JOIN bookings b ON b.id=n.booking_id
 JOIN booking_slots s ON s.id=b.slot_id
 WHERE n.booking_id=$1::uuid AND n.recipient_identity_id=$2::uuid AND b.client_identity_id=$2::uuid
 AND s.tenant_scope='specialist/live' AND n.purpose='BOOKING_CONFIRMED'
 AND n.idempotency_key='booking-confirmed:'||b.id::text
 AND b.state IN ('CONFIRMED','IN_PROGRESS','COMPLETED')
 AND NOT apgic_account_restricted(b.client_identity_id)`, bookingID, identityID).Scan(&out.ID, &out.BookingID, &out.Purpose, &out.Transactional)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	out.RequiresGrowthOptIn = !out.Transactional
	out.Idempotent = true
	return &out, nil
}
