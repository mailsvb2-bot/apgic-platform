package runtimepostgres

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/booking"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/demand"
)

// ReadExactLiveHold is deliberately a read-only projection of the durable
// direct hold owner. The old offer stays identifiable if it was paused, but
// an expired, transferred, released or already advanced booking never becomes
// a new payable reservation by reading this endpoint.
func (c *Checker) ReadExactLiveHold(ctx context.Context, owner string, selection demand.ExactHoldSelection, now time.Time) (*demand.Hold, error) {
	if c == nil || c.db == nil {
		return nil, demand.ErrSpecialistSupplyUnavailable
	}
	if !financeUUIDPattern.MatchString(owner) || !demand.ValidExactHoldSelection(selection) || now.IsZero() {
		return nil, demand.ErrHoldNotFound
	}
	slotID, err := catalogSlotUUID(selection.SlotID)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, journeyWriteTimeout)
	defer cancel()
	var hold demand.Hold
	var specialist, canonicalState string
	var start time.Time
	err = c.db.QueryRowContext(ctx, `
 SELECT h.id::text,offer.specialist_id::text,s.starts_at,
 h.client_identity_id::text,h.state,h.expires_at,h.help_intent_id::text,h.specialist_offer_id::text,
 COALESCE(b.id::text,''),COALESCE(b.state,'')
 FROM booking_holds h
 JOIN help_intents i ON i.id=h.help_intent_id AND i.identity_id=h.client_identity_id AND i.state='CONFIRMED'
 JOIN booking_slots s ON s.id=h.slot_id AND s.specialist_offer_id=h.specialist_offer_id AND s.tenant_scope='specialist/live'
 JOIN specialist_bookable_offers offer ON offer.id=h.specialist_offer_id
 LEFT JOIN bookings b ON b.hold_id=h.id
 WHERE h.client_identity_id=$1::uuid AND h.help_intent_id=$2::uuid AND h.slot_id=$3::uuid
   AND h.specialist_offer_id=$4::uuid AND h.waitlist_id IS NULL
   AND NOT EXISTS(SELECT 1 FROM booking_reschedules r WHERE r.old_hold_id=h.id)
   AND NOT apgic_account_restricted(h.client_identity_id)
   AND NOT EXISTS(SELECT 1 FROM delete_account_requests d WHERE d.identity_id=h.client_identity_id AND d.state<>'REQUESTED')
 ORDER BY (h.state='ACTIVE' AND h.expires_at>$5) DESC,h.created_at DESC,h.id DESC LIMIT 1`,
		owner, selection.HelpIntentID, slotID, selection.OfferID, now.UTC()).Scan(&hold.ID, &specialist, &start, &hold.ClientIdentityID, &hold.State, &hold.ExpiresAt, &hold.IntentID, &hold.OfferID, &hold.BookingID, &canonicalState)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, demand.ErrHoldNotFound
	}
	if err != nil {
		return nil, err
	}
	hold.SlotID = publicSlotRef(specialist, start)
	if hold.SlotID != selection.SlotID {
		return nil, demand.ErrHoldNotFound
	}
	if hold.State != "ACTIVE" || !hold.ExpiresAt.After(now) || (canonicalState != "" && canonicalState != string(booking.StateHeld)) {
		return nil, demand.ErrHoldNotActive
	}
	if hold.BookingID == "" {
		hold.BookingID, err = demandBookingIDForHold(hold.ID)
		if err != nil {
			return nil, err
		}
	}
	hold.BookingState = booking.StateHeld
	hold.ReasonCode = "BOOK_HOLD_ACQUIRED"
	return &hold, nil
}
