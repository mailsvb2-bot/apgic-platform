package demand

import (
	"context"
	"errors"
	"sort"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/booking"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/marketplace"
)

const (
	WaitSpecific = "SPECIFIC"
	WaitEarlier  = "EARLIER"
)

var (
	ErrWaitlistInvalid     = errors.New("invalid waitlist request")
	ErrWaitlistNotFound    = errors.New("waitlist request not found")
	ErrWaitlistUnavailable = errors.New("durable waitlist unavailable")
)

type WaitRequest struct {
	ID                     string     `json:"id"`
	IntentID               string     `json:"help_intent_id"`
	Mode                   string     `json:"mode"`
	SpecialistID           string     `json:"specialist_id,omitempty"`
	BookingID              string     `json:"booking_id,omitempty"`
	Before                 time.Time  `json:"before"`
	Rescheduled            bool       `json:"rescheduled,omitempty"`
	AvailabilityNotifiedAt *time.Time `json:"availability_notified_at,omitempty"`
}

type WaitCandidate struct {
	Slot        Slot   `json:"slot"`
	PriceMinor  int64  `json:"price_minor"`
	Currency    string `json:"currency"`
	DisplayName string `json:"display_name"`
}

type WaitView struct {
	Request    WaitRequest     `json:"request"`
	Candidates []WaitCandidate `json:"candidates"`
	Hold       *Hold           `json:"hold,omitempty"`
}

type WaitlistStore interface {
	SaveWaitlist(context.Context, string, WaitRequest) (WaitRequest, error)
	ReadWaitlist(context.Context, string) ([]WaitRequest, error)
	DeleteWaitlist(context.Context, string, string) error
}

func (s *Service) waitlistStore() (WaitlistStore, error) {
	if s == nil || !s.liveSupplyMode {
		return nil, ErrWaitlistUnavailable
	}
	store, ok := s.journeyStore.(WaitlistStore)
	if !ok {
		return nil, ErrWaitlistUnavailable
	}
	return store, nil
}

func (s *Service) JoinWaitlist(ctx context.Context, owner string, r WaitRequest) (WaitRequest, error) {
	store, err := s.waitlistStore()
	if err != nil {
		return WaitRequest{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err = s.refreshJourneyLocked(); err != nil {
		return WaitRequest{}, err
	}
	if r.Mode == WaitEarlier && r.IntentID == "" {
		if b := s.bookings[r.BookingID]; b != nil && b.ClientIdentityID == owner {
			if h := s.holds[b.HoldID]; h != nil {
				r.IntentID = h.IntentID
			}
		}
	}
	i := s.intents[r.IntentID]
	if i == nil || i.ClientIdentityID != owner || i.Status != marketplace.HelpIntentConfirmed {
		return WaitRequest{}, ErrWaitlistInvalid
	}
	now := s.now().UTC()
	switch r.Mode {
	case WaitSpecific:
		if r.SpecialistID == "" || r.BookingID != "" || !r.Before.After(now) || r.Before.After(now.AddDate(0, 0, 90)) {
			return WaitRequest{}, ErrWaitlistInvalid
		}
	case WaitEarlier:
		b := s.bookings[r.BookingID]
		if r.SpecialistID != "" || b == nil || b.ClientIdentityID != owner || b.State != booking.StateConfirmed || !b.StartsAt.After(now) {
			return WaitRequest{}, ErrWaitlistInvalid
		}
		hold := s.holds[b.HoldID]
		if hold == nil || hold.IntentID != r.IntentID {
			return WaitRequest{}, ErrWaitlistInvalid
		}
		r.Before = b.StartsAt
	default:
		return WaitRequest{}, ErrWaitlistInvalid
	}
	r.ID, err = newJourneyID()
	if err != nil {
		return WaitRequest{}, err
	}
	return store.SaveWaitlist(ctx, owner, r)
}

func (s *Service) waitCandidatesLocked(owner string, r WaitRequest) []WaitCandidate {
	result := make([]WaitCandidate, 0)
	i := s.intents[r.IntentID]
	if i == nil || i.ClientIdentityID != owner || i.Status != marketplace.HelpIntentConfirmed {
		return result
	}
	before := r.Before
	var originalOffer string
	var originalDuration time.Duration
	if r.Mode == WaitEarlier {
		if r.Rescheduled {
			return result
		}
		b := s.bookings[r.BookingID]
		if b == nil || b.ClientIdentityID != owner || b.State != booking.StateConfirmed {
			return result
		}
		origin := s.holds[b.HoldID]
		if origin == nil || origin.OfferID == "" {
			return result
		}
		originalOffer = origin.OfferID
		originalDuration = b.EndsAt.Sub(b.StartsAt)
		if b.StartsAt.Before(before) {
			before = b.StartsAt
		}
	}
	for _, slot := range s.catalog.slots {
		if !slot.Exclusive || !slot.StartsAt.After(s.now().UTC().Add(holdTTL)) || slot.EndsAt.After(before) || (r.Mode == WaitSpecific && slot.SpecialistID != r.SpecialistID) {
			continue
		}
		if r.Mode == WaitEarlier && (slot.OfferID != originalOffer || slot.EndsAt.Sub(slot.StartsAt) != originalDuration) {
			continue
		}
		if s.slotBookedLocked(slot.ID) || s.slotHolds[slot.ID] != "" || s.authorizeLiveSlotForIntentLocked(i, slot) != nil {
			continue
		}
		price := priceOfOffer(s.catalog.candidates, slot.OfferID, slot.SpecialistID)
		if price <= 0 {
			continue
		}
		result = append(result, WaitCandidate{Slot: slot, PriceMinor: price, Currency: "RUB", DisplayName: s.catalog.names[slot.SpecialistID]})
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].Slot.StartsAt.Equal(result[j].Slot.StartsAt) {
			return result[i].Slot.ID < result[j].Slot.ID
		}
		return result[i].Slot.StartsAt.Before(result[j].Slot.StartsAt)
	})
	if len(result) > 20 {
		result = result[:20]
	}
	return result
}

func (s *Service) Waitlist(ctx context.Context, owner string) ([]WaitView, error) {
	store, err := s.waitlistStore()
	if err != nil {
		return nil, err
	}
	requests, err := store.ReadWaitlist(ctx, owner)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err = s.expireHoldsLocked(); err != nil {
		return nil, err
	}
	result := make([]WaitView, 0, len(requests))
	for _, r := range requests {
		view := WaitView{Request: r, Candidates: s.waitCandidatesLocked(owner, r)}
		for _, h := range s.holds {
			if h.WaitlistID == r.ID && h.ClientIdentityID == owner && h.IntentID == r.IntentID && (h.BookingState == booking.StateConfirmed || h.BookingState == booking.StatePendingPayment || (h.State == "ACTIVE" && h.BookingState == booking.StateHeld && h.ExpiresAt.After(s.now().UTC()))) {
				copyHold := *h
				view.Hold = &copyHold
				view.Candidates = []WaitCandidate{}
				break
			}
		}
		result = append(result, view)
	}
	return result, nil
}

func (s *Service) LeaveWaitlist(ctx context.Context, owner, id string) error {
	store, err := s.waitlistStore()
	if err != nil {
		return err
	}
	return store.DeleteWaitlist(ctx, owner, id)
}

type waitlistRescheduler interface {
	ClientWaitlistReschedule(context.Context, string, string, string) (string, error)
}

func (s *Service) RescheduleWaitlist(ctx context.Context, owner, id, slotID string) (*BookingStatus, error) {
	if _, err := s.waitlistStore(); err != nil {
		return nil, err
	}
	store, ok := s.journeyStore.(waitlistRescheduler)
	if !ok {
		return nil, ErrWaitlistUnavailable
	}
	bookingID, err := store.ClientWaitlistReschedule(ctx, owner, id, slotID)
	if err != nil {
		return nil, err
	}
	return s.ReadBookingStatus(bookingID, owner)
}

// AcceptWaitlist delegates reservation to the existing booking owner. The old
// confirmed booking is deliberately untouched; this is not an implicit refund.
func (s *Service) AcceptWaitlist(ctx context.Context, owner, id, slotID string) (*Hold, error) {
	store, err := s.waitlistStore()
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err = s.expireHoldsLocked(); err != nil {
		return nil, err
	}
	requests, err := store.ReadWaitlist(ctx, owner)
	if err != nil {
		return nil, err
	}
	for _, r := range requests {
		if r.ID != id {
			continue
		}
		if r.Mode == WaitEarlier {
			return nil, ErrWaitlistInvalid
		}
		for _, hold := range s.holds {
			if hold.WaitlistID == r.ID && hold.ClientIdentityID == owner && hold.IntentID == r.IntentID && hold.SlotID == slotID && (hold.BookingState == booking.StateConfirmed || ((hold.BookingState == booking.StateHeld || hold.BookingState == booking.StatePendingPayment) && hold.ExpiresAt.After(s.now().UTC()))) {
				copyHold := *hold
				return &copyHold, nil
			}
		}
		for _, candidate := range s.waitCandidatesLocked(owner, r) {
			if candidate.Slot.ID == slotID {
				return s.acquireHoldLocked(r.IntentID, slotID, owner, r.ID)
			}
		}
		return nil, ErrSlotUnavailable
	}
	return nil, ErrWaitlistNotFound
}
