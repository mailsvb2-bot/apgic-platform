package demand

import (
	"context"
	"errors"
	"sort"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/booking"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/marketplace"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/specialist"
)

const (
	WaitSpecific = "SPECIFIC"
	WaitEarlier  = "EARLIER"

	WaitStatusWaiting     = "WAITING"
	WaitStatusAvailable   = "AVAILABLE"
	WaitStatusUnavailable = "UNAVAILABLE"
	WaitStatusExpired     = "EXPIRED"
	WaitStatusReserved    = "RESERVED"
	WaitStatusTransferred = "TRANSFERRED"
)

var (
	ErrWaitlistInvalid     = errors.New("invalid waitlist request")
	ErrWaitlistNotFound    = errors.New("waitlist request not found")
	ErrWaitlistUnavailable = errors.New("durable waitlist unavailable")
	ErrWaitlistDenied      = errors.New("waitlist identity denied")
)

type WaitRequest struct {
	ID                     string                  `json:"id"`
	IntentID               string                  `json:"help_intent_id"`
	Mode                   string                  `json:"mode"`
	SpecialistID           string                  `json:"specialist_id,omitempty"`
	BookingID              string                  `json:"booking_id,omitempty"`
	Before                 time.Time               `json:"before"`
	Rescheduled            bool                    `json:"rescheduled,omitempty"`
	AvailabilityNotifiedAt *time.Time              `json:"availability_notified_at,omitempty"`
	AvailabilityNotice     *WaitlistNoticeEvidence `json:"availability_notice,omitempty"`
}

// AvailabilityNotifiedAt identifies a scheduling episode; never transport proof.
type WaitlistNoticeEvidence struct {
	IntentID  string    `json:"notice_id"`
	EpisodeAt time.Time `json:"episode_at"`
	State     string    `json:"state"`
}

type WaitCandidate struct {
	Slot        Slot   `json:"slot"`
	PriceMinor  int64  `json:"price_minor"`
	Currency    string `json:"currency"`
	DisplayName string `json:"display_name"`
}

type WaitView struct {
	Request        WaitRequest     `json:"request"`
	Status         string          `json:"status"`
	SpecialistName string          `json:"specialist_name,omitempty"`
	Candidates     []WaitCandidate `json:"candidates"`
	Hold           *Hold           `json:"hold,omitempty"`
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

// A preference does not require open calendar slots or a priced offer. It
// does require a currently published specialist matching the confirmed
// intent. Reuse the public directory owner; never reveal private profiles.
func (s *Service) specificWaitlistName(ctx context.Context, i *Intent, id string) (string, error) {
	if i == nil || i.Status != marketplace.HelpIntentConfirmed {
		return "", nil
	}
	directory, ok := s.specialistStore.(interface {
		PublicProfile(context.Context, string) (specialist.PublicProfile, error)
	})
	if !ok {
		return "", ErrWaitlistUnavailable
	}
	profile, err := directory.PublicProfile(ctx, id)
	if errors.Is(err, specialist.ErrPublicProfileNotFound) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if profile.ID != id || !containsTopic(profile.Languages, contextOr(i.Context, "language", LanguageRU)) {
		return "", nil
	}
	// The current directory policy is for RU adult online consultation.
	if contextOr(i.Context, "jurisdiction", JurisdictionRU) != JurisdictionRU ||
		contextOr(i.Context, "format", FormatOnline) != FormatOnline ||
		contextOr(i.Context, "age_group", AgeGroupAdult) != AgeGroupAdult {
		return "", nil
	}
	for _, topic := range profile.PublishedTopics {
		if containsTopic(i.Topics, topic) {
			return profile.DisplayName, nil
		}
	}
	return "", nil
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
		name, err := s.specificWaitlistName(ctx, i, r.SpecialistID)
		if err != nil {
			return WaitRequest{}, err
		}
		if name == "" {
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
		// New clients bind the preference to the exact observed booking
		// incarnation. The durable owner rechecks this same instant at write.
		if !r.Before.IsZero() && !r.Before.Equal(b.StartsAt) {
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

func (s *Service) activeWaitlistHold(owner string, r WaitRequest) *Hold {
	for _, h := range s.holds {
		if h.WaitlistID == r.ID && h.ClientIdentityID == owner && h.IntentID == r.IntentID &&
			(h.BookingState == booking.StateConfirmed || h.BookingState == booking.StatePendingPayment ||
				(h.State == "ACTIVE" && h.BookingState == booking.StateHeld && h.ExpiresAt.After(s.now().UTC()))) {
			copyHold := *h
			return &copyHold
		}
	}
	return nil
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
		view := WaitView{Request: r, Status: WaitStatusWaiting, Candidates: []WaitCandidate{}}
		view.Hold = s.activeWaitlistHold(owner, r)
		if r.Mode == WaitSpecific {
			name, profileErr := s.specificWaitlistName(ctx, s.intents[r.IntentID], r.SpecialistID)
			// Publication is required for new matching, never for recovering
			// an already durable reservation or an expired preference.
			if profileErr != nil && view.Hold == nil && r.Before.After(s.now().UTC()) {
				return nil, profileErr
			}
			view.SpecialistName = name
			if name == "" {
				view.Status = WaitStatusUnavailable
			}
		} else if b := s.bookings[r.BookingID]; b == nil || b.ClientIdentityID != owner || b.State != booking.StateConfirmed {
			view.Status = WaitStatusUnavailable
		}
		if view.Hold != nil {
			view.Status = WaitStatusReserved
		} else if r.Rescheduled {
			view.Status = WaitStatusTransferred
		} else if !r.Before.After(s.now().UTC()) {
			view.Status = WaitStatusExpired
		} else if view.Status == WaitStatusWaiting {
			view.Candidates = s.waitCandidatesLocked(owner, r)
			if len(view.Candidates) > 0 {
				view.Status = WaitStatusAvailable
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
		if hold := s.activeWaitlistHold(owner, r); hold != nil {
			if hold.SlotID != slotID {
				return nil, ErrSlotUnavailable
			}
			return hold, nil
		}
		name, err := s.specificWaitlistName(ctx, s.intents[r.IntentID], r.SpecialistID)
		if err != nil {
			return nil, err
		}
		if name == "" || !r.Before.After(s.now().UTC()) {
			return nil, ErrWaitlistInvalid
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
