package demand

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"sync"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/booking"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/consultation"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/identity"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/marketplace"
)

const holdTTL = 15 * time.Minute

var (
	ErrTextRequired            = errors.New("help intent free text is required")
	ErrIntentNotFound          = errors.New("help intent not found")
	ErrTopicRequired           = errors.New("at least one topic is required")
	ErrTopicUnknown            = errors.New("topic is outside the conformance catalog")
	ErrNotConfirmed            = errors.New("help intent must be confirmed before matching")
	ErrSpecialistNotFound      = errors.New("specialist not found")
	ErrSlotNotFound            = errors.New("slot not found")
	ErrSlotNotExclusive        = errors.New("slot is not exclusive")
	ErrSlotUnavailable         = errors.New("slot is not available")
	ErrSlotHeld                = errors.New("slot already has an active hold")
	ErrSlotBooked              = errors.New("slot already has a live booking")
	ErrIdentityMismatch        = errors.New("client identity does not own the help intent")
	ErrBookingIdentityMismatch = errors.New("client identity does not own the booking")
	ErrBookingNotFound         = errors.New("booking not found")
	ErrHoldNotFound            = errors.New("slot hold not found")
	ErrHoldNotActive           = errors.New("slot hold is not active")
	ErrMethodNotEligible       = errors.New("payment method is not eligible")
	ErrLivePaymentUnavailable  = errors.New("real payment provider is not configured for live checkout")
	ErrCheckoutLocked          = errors.New("checkout method is already locked")
	ErrCustodyForbidden        = errors.New("APGIC must not accept funds")
	ErrOrderNotFound           = errors.New("checkout order not found")
	ErrEvidenceMismatch        = errors.New("provider evidence does not match the instruction")
	ErrDuplicateEffect         = errors.New("order already has a captured economic effect")
	ErrCancelNotAllowed        = errors.New("booking cannot be cancelled")
	ErrConsultNotReady         = errors.New("consultation is not ready")
	ErrConsultEvidence         = errors.New("consultation completion evidence required")
	ErrRecoveryInvalid         = errors.New("invalid communication recovery input")
	ErrNotDeletion             = errors.New("deactivation is not account deletion")
	ErrPurposeConsent          = errors.New("purpose-specific consent required")
)

type Intent struct {
	ID                string                       `json:"id"`
	ClientIdentityID  string                       `json:"client_identity_id"`
	FreeText          string                       `json:"free_text"`
	Topics            []string                     `json:"topics"`
	Goals             []string                     `json:"goals"`
	Context           map[string]string            `json:"context"`
	Status            marketplace.HelpIntentStatus `json:"status"`
	ReasonCodes       []string                     `json:"reason_codes"`
	Notice            string                       `json:"notice"`
	DiagnosisAsserted bool                         `json:"diagnosis_asserted"`
	CatalogMode       string                       `json:"catalog_mode"`
}

type MatchCard struct {
	OfferID      string   `json:"offer_id,omitempty"`
	SpecialistID string   `json:"specialist_id"`
	DisplayName  string   `json:"display_name"`
	Profession   string   `json:"profession"`
	PriceMinor   int64    `json:"price_minor"`
	Currency     string   `json:"currency"`
	Format       string   `json:"format"`
	Sponsored    bool     `json:"sponsored"`
	ReasonCodes  []string `json:"reason_codes"`
}

type Hold struct {
	ID               string `json:"id"`
	BookingID        string `json:"booking_id"`
	SlotID           string `json:"slot_id"`
	ClientIdentityID string `json:"client_identity_id"`
	// Canonical immutable provenance is shared by booking and growth attribution.
	// It is derived from the validated HelpIntent/slot, never client-supplied.
	WaitlistID   string        `json:"-"`
	IntentID     string        `json:"-"`
	OfferID      string        `json:"-"`
	State        string        `json:"state"`
	BookingState booking.State `json:"booking_state"`
	ExpiresAt    time.Time     `json:"expires_at"`
	ReasonCode   string        `json:"reason_code"`
}

type Service struct {
	mu              sync.Mutex
	now             func() time.Time
	catalog         catalog
	intents         map[string]*Intent
	owners          map[string]*identity.Identity
	holds           map[string]*Hold
	slotHolds       map[string]string
	bookings        map[string]*booking.Booking
	instructions    map[string]*CheckoutInstruction
	evidence        map[string]*PaymentEvidence
	orderEvidence   map[string]string
	reversals       map[string]*Cancellation
	ledgerState     ledgerState
	ledgerStore     LedgerStore
	journeyStore    JourneyStore
	journeyRefSlots []Slot
	liveSupplyMode  bool
	notices         map[string]*BookingNotice
	sessions        map[string]*consultation.Session
	projection      marketplace.SearchProjection
	searchStale     bool
	deletions       map[string]*AccountDeletion
	specialistStore PublishedSpecialistStore
	interpreter     SemanticInterpreter
}

func NewConformanceService(now func() time.Time) *Service {
	service, _ := newConformanceService(now, nil, nil, nil)
	return service
}

func NewConformanceServiceWithLedgerStore(now func() time.Time, ledgerStore LedgerStore) *Service {
	service, _ := newConformanceService(now, ledgerStore, nil, nil)
	return service
}

func NewConformanceServiceWithStores(now func() time.Time, ledgerStore LedgerStore, journeyStore JourneyStore) (*Service, error) {
	return newConformanceService(now, ledgerStore, journeyStore, nil)
}

func NewConformanceServiceWithStoresAndSpecialists(
	now func() time.Time,
	ledgerStore LedgerStore,
	journeyStore JourneyStore,
	specialistStore PublishedSpecialistStore,
) (*Service, error) {
	return newConformanceService(now, ledgerStore, journeyStore, specialistStore)
}

// NewLiveServiceWithStoresAndSpecialists runs the same APGIC business owners
// without conformance profiles, invented offers, synthetic prices or slots.
// It never bootstraps test data into a production database.
func NewLiveServiceWithStoresAndSpecialists(
	now func() time.Time,
	ledgerStore LedgerStore,
	journeyStore JourneyStore,
	specialistStore PublishedSpecialistStore,
) (*Service, error) {
	if journeyStore == nil || specialistStore == nil {
		return nil, errors.New("production catalog requires durable journey and specialist stores")
	}
	if _, ok := specialistStore.(LiveBookableStore); !ok {
		return nil, errors.New("production catalog requires PostgreSQL bookable offer owner")
	}
	if _, ok := journeyStore.(LiveJourneyStore); !ok {
		return nil, errors.New("production journey requires canonical live booking persistence")
	}
	service, err := newConformanceService(now, ledgerStore, nil, specialistStore)
	if err != nil {
		return nil, err
	}
	service.journeyStore = journeyStore
	service.liveSupplyMode = true
	service.catalog = liveCatalog()
	// Intents continue to use canonical durable persistence. Historical
	// conformance holds/bookings remain in PostgreSQL but are not rehydrated
	// as live offers, avoiding loss or false monetization of existing records.
	if err := service.refreshCatalogLocked(); err != nil {
		return nil, err
	}
	snapshot, err := journeyStore.(LiveJourneyStore).LoadLiveJourney()
	if err != nil {
		return nil, err
	}
	if err := service.applyJourneySnapshotLocked(snapshot); err != nil {
		return nil, err
	}
	return service, nil
}

func newConformanceService(
	now func() time.Time,
	ledgerStore LedgerStore,
	journeyStore JourneyStore,
	specialistStore PublishedSpecialistStore,
) (*Service, error) {
	if now == nil {
		now = time.Now
	}
	service := &Service{
		now:             now,
		catalog:         conformanceCatalog(now().UTC()),
		intents:         map[string]*Intent{},
		owners:          map[string]*identity.Identity{},
		holds:           map[string]*Hold{},
		slotHolds:       map[string]string{},
		bookings:        map[string]*booking.Booking{},
		instructions:    map[string]*CheckoutInstruction{},
		evidence:        map[string]*PaymentEvidence{},
		orderEvidence:   map[string]string{},
		reversals:       map[string]*Cancellation{},
		notices:         map[string]*BookingNotice{},
		sessions:        map[string]*consultation.Session{},
		deletions:       map[string]*AccountDeletion{},
		ledgerStore:     ledgerStore,
		journeyStore:    journeyStore,
		specialistStore: specialistStore,
	}
	if journeyStore == nil {
		return service, nil
	}
	service.journeyRefSlots = append([]Slot(nil), service.catalog.slots...)
	slots, err := journeyStore.BootstrapCatalog(service.journeyRefSlots)
	if err != nil {
		return nil, err
	}
	service.catalog.slots = slots
	if err := journeyStore.Expire(service.now().UTC()); err != nil {
		return nil, err
	}
	snapshot, err := journeyStore.LoadJourney(service.journeyRefSlots)
	if err != nil {
		return nil, err
	}
	if err := service.applyJourneySnapshotLocked(snapshot); err != nil {
		return nil, err
	}
	return service, nil
}

func (s *Service) applyJourneySnapshotLocked(snapshot JourneySnapshot) error {
	intents := make(map[string]*Intent, len(snapshot.Intents))
	owners := make(map[string]*identity.Identity, len(snapshot.Intents))
	for _, intent := range snapshot.Intents {
		if intent == nil {
			continue
		}
		copyIntent := cloneIntent(intent)
		copyIntent.CatalogMode = s.catalogMode()
		copyIntent.Notice = InterpretationNotice
		copyIntent.DiagnosisAsserted = false
		copyIntent.ReasonCodes = interpretationReasons(copyIntent.Context, copyIntent.Topics, copyIntent.Status == marketplace.HelpIntentConfirmed)
		owner, err := identity.New(copyIntent.ClientIdentityID, identity.RoleClient)
		if err != nil {
			return err
		}
		intents[copyIntent.ID] = copyIntent
		owners[owner.ID] = owner
	}
	holds := make(map[string]*Hold, len(snapshot.Holds))
	slotHolds := make(map[string]string)
	for _, hold := range snapshot.Holds {
		if hold == nil {
			continue
		}
		copyHold := *hold
		holds[hold.ID] = &copyHold
		if hold.State == "ACTIVE" {
			slotHolds[hold.SlotID] = hold.ID
		}
	}
	bookings := make(map[string]*booking.Booking, len(snapshot.Bookings))
	for _, booked := range snapshot.Bookings {
		if booked == nil {
			continue
		}
		copyBooking := *booked
		bookings[booked.ID] = &copyBooking
		if hold := holds[booked.HoldID]; hold != nil {
			hold.BookingState = booked.State
		}
	}
	instructions := make(map[string]*CheckoutInstruction, len(snapshot.Instructions))
	for _, instruction := range snapshot.Instructions {
		if instruction == nil {
			continue
		}
		copyInstruction := *instruction
		copyInstruction.Notice = checkoutNotice
		copyInstruction.APGICAcceptsFunds = false
		instructions[instruction.HoldID] = &copyInstruction
	}
	evidence := make(map[string]*PaymentEvidence, len(snapshot.Evidence))
	orderEvidence := make(map[string]string, len(snapshot.Evidence))
	for _, item := range snapshot.Evidence {
		if item == nil {
			continue
		}
		copyEvidence := *item
		copyEvidence.Notice = evidenceNotice
		copyEvidence.APGICAcceptsFunds = false
		key := copyEvidence.ProviderID + "/" + copyEvidence.ProviderEventID
		evidence[key] = &copyEvidence
		orderEvidence[copyEvidence.OrderID] = key
	}
	reversals := make(map[string]*Cancellation, len(snapshot.Reversals))
	for _, item := range snapshot.Reversals {
		if item == nil {
			continue
		}
		copyCancellation := *item
		copyCancellation.Notice = cancelNotice
		copyCancellation.APGICAcceptsFunds = false
		copyCancellation.APGICReturnsFunds = false
		reversals[copyCancellation.OrderID] = &copyCancellation
	}
	s.intents = intents
	s.owners = owners
	s.holds = holds
	s.slotHolds = slotHolds
	s.bookings = bookings
	s.instructions = instructions
	s.evidence = evidence
	s.orderEvidence = orderEvidence
	s.reversals = reversals
	return nil
}

func (s *Service) refreshCatalogLocked() error {
	if s.liveSupplyMode {
		store, ok := s.specialistStore.(LiveBookableStore)
		if !ok {
			return ErrSpecialistSupplyUnavailable
		}
		offers, err := store.BookableOffers()
		if err != nil {
			return err
		}
		s.catalog = liveCatalogFromOffers(offers)
		return nil
	}
	fresh := conformanceCatalog(s.now().UTC())
	if s.journeyStore != nil {
		s.journeyRefSlots = append([]Slot(nil), fresh.slots...)
		slots, err := s.journeyStore.BootstrapCatalog(s.journeyRefSlots)
		if err != nil {
			return err
		}
		fresh.slots = slots
	}
	s.catalog = fresh
	return nil
}

func (s *Service) refreshJourneyLocked() error {
	if s.journeyStore == nil {
		return nil
	}
	if err := s.refreshCatalogLocked(); err != nil {
		return err
	}
	if s.liveSupplyMode {
		store, ok := s.journeyStore.(LiveJourneyStore)
		if !ok {
			return ErrSpecialistSupplyUnavailable
		}
		snapshot, err := store.LoadLiveJourney()
		if err != nil {
			return err
		}
		return s.applyJourneySnapshotLocked(snapshot)
	}
	snapshot, err := s.journeyStore.LoadJourney(s.journeyRefSlots)
	if err != nil {
		return err
	}
	return s.applyJourneySnapshotLocked(snapshot)
}

func (s *Service) CreateIntent(freeText string) (*Intent, error) {
	ownerID, err := newJourneyID()
	if err != nil {
		return nil, err
	}
	return s.CreateIntentForIdentity(ownerID, freeText)
}

func (s *Service) CreateIntentForIdentity(clientIdentityID, freeText string) (*Intent, error) {
	if isBlank(freeText) {
		return nil, ErrTextRequired
	}
	owner, err := identity.New(clientIdentityID, identity.RoleClient)
	if err != nil {
		return nil, err
	}
	suggestion := s.interpretIntent(context.Background(), freeText)
	intentID, err := newJourneyID()
	if err != nil {
		return nil, err
	}
	draft, err := marketplace.NewHelpIntent(intentID, freeText, marketplace.HelpIntentInterpretation{
		Topics: suggestion.Topics,
		Goals:  suggestion.Goals,
		Context: map[string]string{
			"format":       FormatOnline,
			"language":     LanguageRU,
			"jurisdiction": JurisdictionRU,
			"age_group":    AgeGroupAdult,
		},
	})
	if err != nil {
		return nil, err
	}
	intent := &Intent{
		ID:                draft.ID,
		ClientIdentityID:  owner.ID,
		FreeText:          draft.FreeText,
		Topics:            append([]string(nil), draft.Topics...),
		Goals:             append([]string(nil), draft.Goals...),
		Context:           cloneMap(draft.Context),
		Status:            draft.Status,
		ReasonCodes:       append([]string(nil), suggestion.ReasonCodes...),
		Notice:            InterpretationNotice,
		DiagnosisAsserted: false,
		CatalogMode:       s.catalogMode(),
	}
	intent.Context[interpretationSourceKey] = suggestion.ReasonCodes[0]
	if len(suggestion.ReasonCodes) > 2 && suggestion.ReasonCodes[len(suggestion.ReasonCodes)-1] == ReasonInterpretationFallback {
		intent.Context[interpretationSourceKey] = ReasonInterpretationFallback
	}
	if s.journeyStore != nil {
		if err := s.journeyStore.CreateIntent(intent); err != nil {
			return nil, err
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.intents[intent.ID] = intent
	if existing := s.owners[owner.ID]; existing != nil {
		if _, err := existing.AddRole(identity.RoleClient); err != nil {
			return nil, err
		}
	} else {
		s.owners[owner.ID] = owner
	}
	return cloneIntent(intent), nil
}

func (s *Service) RequireIntentOwner(intentID, clientIdentityID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.refreshJourneyLocked(); err != nil {
		return err
	}
	intent, ok := s.intents[intentID]
	if !ok {
		return ErrIntentNotFound
	}
	if intent.ClientIdentityID != clientIdentityID {
		return ErrIdentityMismatch
	}
	return nil
}

func (s *Service) RequireBookingOwner(bookingID, clientIdentityID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.refreshJourneyLocked(); err != nil {
		return err
	}
	if booked, ok := s.bookings[bookingID]; ok && booked != nil {
		if booked.ClientIdentityID != clientIdentityID {
			return ErrBookingIdentityMismatch
		}
		return nil
	}
	for _, hold := range s.holds {
		if hold == nil || hold.BookingID != bookingID {
			continue
		}
		if hold.ClientIdentityID != clientIdentityID {
			return ErrBookingIdentityMismatch
		}
		return nil
	}
	return ErrBookingNotFound
}

func (s *Service) ConfirmIntent(id string, topics, goals []string, context map[string]string) (*Intent, error) {
	cleanedTopics := compact(topics)
	if len(cleanedTopics) == 0 {
		return nil, ErrTopicRequired
	}
	for _, topic := range cleanedTopics {
		if !s.knownTopic(topic) {
			return nil, ErrTopicUnknown
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.refreshJourneyLocked(); err != nil {
		return nil, err
	}
	intent, ok := s.intents[id]
	if !ok {
		return nil, ErrIntentNotFound
	}
	merged := cloneMap(intent.Context)
	for key, value := range context {
		switch key {
		case "format", "language", "jurisdiction", "age_group":
			if clean := cleanToken(value); clean != "" {
				merged[key] = clean
			}
		}
	}
	updated := cloneIntent(intent)
	domain := marketplace.HelpIntent{
		ID:       updated.ID,
		FreeText: updated.FreeText,
		Status:   updated.Status,
	}
	domain.Confirm(cleanedTopics, compact(goals), merged)
	updated.Topics = append([]string(nil), domain.Topics...)
	updated.Goals = append([]string(nil), domain.Goals...)
	updated.Context = cloneMap(domain.Context)
	updated.Status = domain.Status
	updated.ReasonCodes = interpretationReasons(updated.Context, updated.Topics, true)
	updated.DiagnosisAsserted = false
	if s.journeyStore != nil {
		if err := s.journeyStore.ConfirmIntent(updated, s.now().UTC()); err != nil {
			return nil, err
		}
	}
	*intent = *updated
	return cloneIntent(intent), nil
}

func (s *Service) catalogMode() string {
	if s.liveSupplyMode {
		return CatalogModeLive
	}
	return CatalogModeConformance
}

// CatalogMode returns a product-observable mode. An unconfigured live offer
// never inherits the prices, availability, or verified status of a test fixture.
func (s *Service) CatalogMode() string {
	return s.catalogMode()
}

func (s *Service) Matches(intentID, topic string) ([]MatchCard, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.refreshJourneyLocked(); err != nil {
		return nil, "", err
	}
	intent, ok := s.intents[intentID]
	if !ok {
		return nil, "", ErrIntentNotFound
	}
	if topic == "" && len(intent.Topics) > 0 {
		topic = intent.Topics[0]
	}
	domainIntent := marketplace.HelpIntent{
		ID:       intent.ID,
		FreeText: intent.FreeText,
		Topics:   append([]string(nil), intent.Topics...),
		Goals:    append([]string(nil), intent.Goals...),
		Context:  cloneMap(intent.Context),
		Status:   intent.Status,
	}
	matches, err := marketplace.MatchEligible(s.catalog.policy, marketplace.MatchRequest{
		Intent:       domainIntent,
		Topic:        topic,
		Jurisdiction: contextOr(intent.Context, "jurisdiction", JurisdictionRU),
		Format:       contextOr(intent.Context, "format", FormatOnline),
		AgeGroup:     contextOr(intent.Context, "age_group", AgeGroupAdult),
		Language:     contextOr(intent.Context, "language", LanguageRU),
	}, s.catalog.candidates)
	if err != nil {
		return nil, topic, ErrNotConfirmed
	}
	ranked := marketplace.Rank(marketplace.RankingPolicy{Version: RankingVersion}, matches)
	cards := make([]MatchCard, 0, len(ranked))
	for _, match := range ranked {
		cards = append(cards, MatchCard{
			OfferID:      match.OfferID,
			SpecialistID: match.SpecialistID,
			DisplayName:  match.DisplayName,
			Profession:   professionOf(s.catalog.candidates, match.SpecialistID),
			PriceMinor:   priceOfOffer(s.catalog.candidates, match.OfferID, match.SpecialistID),
			Currency:     "RUB",
			Format:       FormatOnline,
			Sponsored:    match.Sponsored,
			ReasonCodes:  append([]string(nil), match.ReasonCodes...),
		})
	}
	return cards, topic, nil
}

func (s *Service) Slots(specialistID string) ([]Slot, error) {
	return s.SlotsForOffer(specialistID, "")
}

// SlotsForOffer keeps a specialist's distinct priced topics separate.
// The offer identifier comes from a trusted MatchCard; it does not grant
// authorization or override the publication and Product qualification.
func (s *Service) SlotsForOffer(specialistID, offerID string) ([]Slot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.journeyStore == nil {
		if err := s.refreshCatalogLocked(); err != nil {
			return nil, err
		}
	}
	// With a journey store, Expire also refreshes the canonical live offers,
	// holds and bookings. Do not issue a second redundant catalog query here.
	if err := s.expireHoldsLocked(); err != nil {
		return nil, err
	}
	if _, ok := s.catalog.names[specialistID]; !ok || specialistID == "spec-draft" {
		return nil, ErrSpecialistNotFound
	}
	now := s.now().UTC()
	out := make([]Slot, 0, 2)
	for _, slot := range s.catalog.slots {
		if slot.SpecialistID != specialistID || (offerID != "" && slot.OfferID != offerID) || !slot.StartsAt.After(now) {
			continue
		}
		if _, held := s.slotHolds[slot.ID]; held || s.slotBookedLocked(slot.ID) {
			continue
		}
		out = append(out, slot)
	}
	return out, nil
}

func (s *Service) AcquireHold(intentID, slotID, clientIdentityID string) (*Hold, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.expireHoldsLocked(); err != nil {
		return nil, err
	}
	return s.acquireHoldLocked(intentID, slotID, clientIdentityID, "")
}

func (s *Service) acquireHoldLocked(intentID, slotID, clientIdentityID, waitlistID string) (*Hold, error) {
	intent, ok := s.intents[intentID]
	if !ok {
		return nil, ErrIntentNotFound
	}
	if intent.Status != marketplace.HelpIntentConfirmed {
		return nil, ErrNotConfirmed
	}
	if intent.ClientIdentityID != clientIdentityID {
		return nil, ErrIdentityMismatch
	}
	// The public live offer query intentionally hides held slots. Replays
	// therefore use the immutable PostgreSQL hold provenance, NOT current
	// availability. Cross-intent / legacy unidentified hold replay fails
	// closed while a true retry retains its original ID across API restarts.
	// An idempotent replay of an already-durable active hold must not depend on
	// whether the current catalog projection still advertises the slot. The
	// projection can legitimately roll forward while the hold remains active.
	if existingID, held := s.slotHolds[slotID]; held {
		existing := s.holds[existingID]
		if existing != nil && existing.ClientIdentityID == clientIdentityID && existing.State == "ACTIVE" {
			if s.liveSupplyMode && (existing.IntentID == "" || existing.IntentID != intentID || existing.OfferID == "") {
				// An active reservation belongs to its original confirmed HelpIntent,
				// not simply to the same client. Treat disjoint or legacy provenance
				// as unavailable without allowing the caller to reuse its authority.
				return nil, ErrSlotUnavailable
			}
			copyHold := *existing
			return &copyHold, nil
		}
		return nil, ErrSlotHeld
	}
	// A confirmed booking is canonical PostgreSQL truth even when the
	// rolling catalog no longer lists its historical slot after restart.
	// Check occupancy before treating a stale catalog ID as nonexistent.
	// This also prevents another client from acquiring an already-booked slot.
	if s.slotBookedLocked(slotID) {
		return nil, ErrSlotBooked
	}
	slot, ok := s.slot(slotID)
	if !ok {
		return nil, ErrSlotNotFound
	}
	if s.liveSupplyMode {
		if err := s.authorizeLiveSlotForIntentLocked(intent, slot); err != nil {
			return nil, err
		}
	}
	if !slot.Exclusive {
		return nil, ErrSlotNotExclusive
	}
	now := s.now().UTC()
	if !slot.StartsAt.After(now) {
		return nil, ErrSlotUnavailable
	}
	if s.slotBookedLocked(slot.ID) {
		return nil, ErrSlotBooked
	}
	expires := now.Add(holdTTL)
	if !slot.StartsAt.After(expires) {
		return nil, ErrSlotUnavailable
	}
	holdID, err := newJourneyID()
	if err != nil {
		return nil, err
	}
	bookingID, err := bookingIDForHold(holdID)
	if err != nil {
		return nil, err
	}
	hold := &Hold{
		ID:               holdID,
		BookingID:        bookingID,
		SlotID:           slot.ID,
		ClientIdentityID: clientIdentityID,
		WaitlistID:       waitlistID,
		IntentID:         intentID,
		OfferID:          slot.OfferID,
		State:            "ACTIVE",
		BookingState:     booking.StateHeld,
		ExpiresAt:        expires,
		ReasonCode:       "BOOK_HOLD_ACQUIRED",
	}
	if s.journeyStore != nil {
		reason, err := s.journeyStore.AcquireHold(hold, slot, now)
		if err != nil {
			return nil, err
		}
		if err := journeyReasonError(reason); err != nil {
			return nil, err
		}
	}
	s.holds[hold.ID] = hold
	s.slotHolds[slot.ID] = hold.ID
	copyHold := *hold
	return &copyHold, nil
}

// authorizeLiveSlotForIntentLocked applies the same supply/qualification
// boundary to a new hold and an idempotent hold replay. It must be called
// under the service lock, after the canonical live catalog is refreshed.
func (s *Service) authorizeLiveSlotForIntentLocked(intent *Intent, slot Slot) error {
	if intent == nil || slot.Topic == "" || slot.OfferID == "" ||
		!containsTopic(intent.Topics, slot.Topic) {
		return ErrSlotUnavailable
	}
	domainIntent := marketplace.HelpIntent{
		ID: intent.ID, FreeText: intent.FreeText, Topics: intent.Topics,
		Goals: intent.Goals, Context: intent.Context, Status: intent.Status,
	}
	eligible, err := marketplace.MatchEligible(s.catalog.policy, marketplace.MatchRequest{
		Intent: domainIntent, Topic: slot.Topic,
		Jurisdiction: contextOr(intent.Context, "jurisdiction", JurisdictionRU),
		Format:       contextOr(intent.Context, "format", FormatOnline),
		AgeGroup:     contextOr(intent.Context, "age_group", AgeGroupAdult),
		Language:     contextOr(intent.Context, "language", LanguageRU),
	}, s.catalog.candidates)
	if err != nil {
		return err
	}
	for _, candidate := range eligible {
		if candidate.SpecialistID == slot.SpecialistID && candidate.OfferID == slot.OfferID {
			return nil
		}
	}
	return ErrSlotUnavailable
}

// HoldStatus refreshes expiry and returns a copy only to the owning client.
// A hold identifier alone never grants access to booking information.
func (s *Service) HoldStatus(holdID, clientIdentityID string) (*Hold, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.expireHoldsLocked(); err != nil {
		return nil, err
	}
	hold, ok := s.holds[holdID]
	if !ok || hold == nil {
		return nil, ErrHoldNotFound
	}
	if hold.ClientIdentityID != clientIdentityID {
		return nil, ErrBookingIdentityMismatch
	}
	copyHold := *hold
	if booked := s.bookings[hold.BookingID]; booked != nil {
		copyHold.BookingState = booked.State
	}
	return &copyHold, nil
}

func containsTopic(topics []string, topic string) bool {
	for _, current := range topics {
		if current == topic {
			return true
		}
	}
	return false
}

func (s *Service) knownTopic(topic string) bool {
	for _, rule := range s.catalog.policy.Rules {
		if rule.Topic == topic {
			return true
		}
	}
	return false
}

func (s *Service) slot(id string) (Slot, bool) {
	for _, slot := range s.catalog.slots {
		if slot.ID == id {
			return slot, true
		}
	}
	return Slot{}, false
}

func (s *Service) expireHoldsLocked() error {
	now := s.now().UTC()
	if s.journeyStore != nil {
		if err := s.journeyStore.Expire(now); err != nil {
			return err
		}
		return s.refreshJourneyLocked()
	}
	for slotID, holdID := range s.slotHolds {
		hold := s.holds[holdID]
		if hold == nil || !hold.ExpiresAt.After(now) {
			if hold != nil {
				hold.State = "EXPIRED"
				hold.BookingState = booking.StateExpired
			}
			delete(s.slotHolds, slotID)
		}
	}
	for _, booked := range s.bookings {
		if booked == nil || (booked.State != booking.StateHeld && booked.State != booking.StatePendingPayment) || booked.HoldExpiresAt.After(now) {
			continue
		}
		if _, err := booked.Transition(booking.StateExpired, now); err != nil {
			return err
		}
		if hold := s.holds[booked.HoldID]; hold != nil {
			hold.BookingState = booking.StateExpired
		}
	}
	return nil
}

func (s *Service) slotBookedLocked(slotID string) bool {
	for _, booked := range s.bookings {
		if booked == nil || booked.SlotID != slotID {
			continue
		}
		switch booked.State {
		case booking.StateHeld, booking.StatePendingPayment, booking.StateConfirmed:
			return true
		}
	}
	return false
}

func professionOf(candidates []marketplace.Candidate, id string) string {
	for _, candidate := range candidates {
		if candidate.Profile.ID == id {
			return candidate.Profile.Profession
		}
	}
	return ""
}

func priceOfOffer(candidates []marketplace.Candidate, offerID, specialistID string) int64 {
	for _, candidate := range candidates {
		if candidate.OfferID == offerID && candidate.Profile.ID == specialistID {
			return candidate.PriceMinor
		}
	}
	return 0
}

func contextOr(values map[string]string, key, fallback string) string {
	if values == nil || values[key] == "" {
		return fallback
	}
	return values[key]
}

func compact(values []string) []string {
	out := make([]string, 0, len(values))
	seen := map[string]struct{}{}
	for _, value := range values {
		cleaned := cleanToken(value)
		if cleaned == "" {
			continue
		}
		if _, ok := seen[cleaned]; ok {
			continue
		}
		seen[cleaned] = struct{}{}
		out = append(out, cleaned)
	}
	return out
}

func cloneMap(values map[string]string) map[string]string {
	if values == nil {
		return map[string]string{}
	}
	out := make(map[string]string, len(values))
	for key, value := range values {
		out[key] = value
	}
	return out
}

func cloneIntent(intent *Intent) *Intent {
	copyIntent := *intent
	copyIntent.Topics = append([]string(nil), intent.Topics...)
	copyIntent.Goals = append([]string(nil), intent.Goals...)
	copyIntent.Context = cloneMap(intent.Context)
	copyIntent.ReasonCodes = append([]string(nil), intent.ReasonCodes...)
	return &copyIntent
}

func newID(prefix string) string {
	var buf [6]byte
	if _, err := rand.Read(buf[:]); err != nil {
		panic(err)
	}
	return prefix + hex.EncodeToString(buf[:])
}
