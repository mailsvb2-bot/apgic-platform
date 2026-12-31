package demand

import (
	"context"
	"errors"
	"regexp"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/booking"
)

// OfferID is the immutable published price/version, not a mutable quote.
type ExactHoldSelection struct {
	HelpIntentID string `json:"help_intent_id"`
	SlotID       string `json:"slot_id"`
	OfferID      string `json:"offer_id"`
}
type ExactHoldReceipt struct {
	Hold
	HelpIntentID string `json:"help_intent_id"`
	OfferID      string `json:"offer_id"`
}

var exactHoldUUID = regexp.MustCompile(`(?i)^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)

func ValidExactHoldSelection(v ExactHoldSelection) bool {
	if !exactHoldUUID.MatchString(v.HelpIntentID) || !exactHoldUUID.MatchString(v.OfferID) || len(v.SlotID) != 56 || v.SlotID[36:42] != "-slot-" || !exactHoldUUID.MatchString(v.SlotID[:36]) {
		return false
	}
	stamp, err := time.Parse("20060102T1504Z", v.SlotID[42:])
	return err == nil && stamp.Format("20060102T1504Z") == v.SlotID[42:]
}

type exactLiveHoldStore interface {
	ReadExactLiveHold(context.Context, string, ExactHoldSelection, time.Time) (*Hold, error)
}

func exactHoldReceipt(hold *Hold, owner string, selection ExactHoldSelection, now time.Time) (*ExactHoldReceipt, error) {
	if hold == nil {
		return nil, ErrHoldNotFound
	}
	if hold.ClientIdentityID != owner || hold.IntentID != selection.HelpIntentID || hold.OfferID != selection.OfferID || hold.SlotID != selection.SlotID || hold.WaitlistID != "" {
		return nil, ErrHoldNotFound
	}
	if hold.State != "ACTIVE" || hold.BookingState != booking.StateHeld || !hold.ExpiresAt.After(now) {
		return nil, ErrHoldNotActive
	}
	return &ExactHoldReceipt{Hold: *hold, HelpIntentID: selection.HelpIntentID, OfferID: selection.OfferID}, nil
}

// ReadExactLiveHold recovers the original selected reservation without invoking
// expiration, an availability refresh, checkout, or another hold mutation.
func (s *Service) ReadExactLiveHold(ctx context.Context, owner string, selection ExactHoldSelection) (*ExactHoldReceipt, error) {
	if !s.liveSupplyMode {
		return nil, ErrSpecialistSupplyUnavailable
	}
	store, ok := s.journeyStore.(exactLiveHoldStore)
	if !ok {
		return nil, ErrSpecialistSupplyUnavailable
	}
	if !exactHoldUUID.MatchString(owner) || !ValidExactHoldSelection(selection) {
		return nil, ErrHoldNotFound
	}
	now := s.now().UTC()
	hold, err := store.ReadExactLiveHold(ctx, owner, selection, now)
	if err != nil {
		if errors.Is(err, ErrHoldNotFound) || errors.Is(err, ErrHoldNotActive) {
			return nil, err
		}
		return nil, ErrSpecialistSupplyUnavailable
	}
	return exactHoldReceipt(hold, owner, selection, now)
}

// AcquireExactLiveHold uses the same canonical Booking owner and verifies the
// selected immutable offer before any acquisition. A waitlist episode cannot
// substitute for a direct reservation.
func (s *Service) AcquireExactLiveHold(ctx context.Context, owner string, selection ExactHoldSelection) (*ExactHoldReceipt, error) {
	if !s.liveSupplyMode {
		return nil, ErrSpecialistSupplyUnavailable
	}
	if !exactHoldUUID.MatchString(owner) || !ValidExactHoldSelection(selection) {
		return nil, ErrSlotUnavailable
	}
	store, ok := s.journeyStore.(exactLiveHoldStore)
	if !ok {
		return nil, ErrSpecialistSupplyUnavailable
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	// A duplicate explicit request across separate API processes must use
	// the same surviving canonical direct reservation, never a second hold.
	recoverExisting := func() (*ExactHoldReceipt, error) {
		now := s.now().UTC()
		h, e := store.ReadExactLiveHold(ctx, owner, selection, now)
		if e != nil {
			return nil, e
		}
		return exactHoldReceipt(h, owner, selection, now)
	}
	if existing, err := recoverExisting(); err == nil {
		return existing, nil
	} else if !errors.Is(err, ErrHoldNotFound) && !errors.Is(err, ErrHoldNotActive) {
		return nil, ErrSpecialistSupplyUnavailable
	}
	if err := s.expireHoldsLocked(); err != nil {
		return nil, err
	}
	if id, ok := s.slotHolds[selection.SlotID]; ok {
		existing := s.holds[id]
		if existing == nil || existing.OfferID != selection.OfferID || existing.IntentID != selection.HelpIntentID || existing.ClientIdentityID != owner || existing.WaitlistID != "" {
			return nil, ErrSlotUnavailable
		}
	} else {
		slot, ok := s.slot(selection.SlotID)
		if !ok || slot.OfferID != selection.OfferID {
			if existing, err := recoverExisting(); err == nil {
				return existing, nil
			}
			return nil, ErrSlotUnavailable
		}
	}
	acquired, err := s.acquireHoldLocked(selection.HelpIntentID, selection.SlotID, owner, "")
	if err != nil {
		if errors.Is(err, ErrSlotHeld) || errors.Is(err, ErrSlotUnavailable) || errors.Is(err, ErrSlotBooked) || errors.Is(err, ErrSlotNotFound) {
			if existing, e := recoverExisting(); e == nil {
				return existing, nil
			}
		}
		return nil, err
	}
	// A transport failure here is ambiguous; recover via the read-only route,
	// not by manufacturing a second hold.
	now := s.now().UTC()
	durable, err := store.ReadExactLiveHold(ctx, owner, selection, now)
	if err != nil || durable == nil || durable.ID != acquired.ID {
		return nil, ErrSpecialistSupplyUnavailable
	}
	return exactHoldReceipt(durable, owner, selection, now)
}
