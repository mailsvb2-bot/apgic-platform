package demand

import (
	"context"
	"errors"
	"strings"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/booking"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/commerce"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/legal"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/payments"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/persistentid"
)

const (
	checkoutNotice = "APGIC не принимает деньги. Оплату исполняет внешний провайдер, получатель — специалист."
	platformRole   = "MARKETPLACE_INTERMEDIARY"
	routingVersion = "routing-conformance-v1"
)

type CheckoutOption struct {
	MethodCode         string `json:"method_code"`
	RailCode           string `json:"rail_code"`
	ProviderID         string `json:"provider_id"`
	ExecutionOwner     string `json:"execution_owner"`
	AmountMinor        int64  `json:"amount_minor"`
	Currency           string `json:"currency"`
	PaymentRecipientID string `json:"payment_recipient_id"`
	PlatformRole       string `json:"platform_role"`
	APGICAcceptsFunds  bool   `json:"apgic_accepts_funds"`
	ResumeCreated      bool   `json:"resume_created,omitempty"`
	ResumeOrderID      string `json:"resume_order_id,omitempty"`
}

type CheckoutInstruction struct {
	ID                 string        `json:"id"`
	HoldID             string        `json:"hold_id"`
	BookingID          string        `json:"booking_id"`
	BookingState       booking.State `json:"booking_state"`
	OrderID            string        `json:"order_id"`
	ProviderID         string        `json:"provider_id"`
	MethodCode         string        `json:"method_code"`
	RailCode           string        `json:"rail_code"`
	AmountMinor        int64         `json:"amount_minor"`
	Currency           string        `json:"currency"`
	ExecutionOwner     string        `json:"execution_owner"`
	PaymentRecipientID string        `json:"payment_recipient_id"`
	PlatformRole       string        `json:"platform_role"`
	APGICAcceptsFunds  bool          `json:"apgic_accepts_funds"`
	Notice             string        `json:"notice"`
	ReasonCode         string        `json:"reason_code"`
	PaymentURL         string        `json:"payment_url,omitempty"`
}

func externalProviders() []payments.ProviderInstance {
	return []payments.ProviderInstance{{
		Manifest: payments.ProviderManifest{
			Version:                   "conformance-external-v1",
			ProviderID:                "external-bank",
			Certified:                 true,
			CertificationEvidenceRefs: []string{"conformance:not-production-psp"},
			ExecutionOwner:            payments.ExternalExecutionOwner,
			Methods:                   []payments.MethodCode{payments.MethodBankCard, payments.MethodSBP},
			Rails:                     []payments.RailCode{payments.RailBankTransfer},
			Currencies:                []string{"RUB"},
			Jurisdictions:             []string{JurisdictionRU},
		},
		Status: payments.ProviderActive,
		Health: payments.HealthHealthy,
	}}
}

// LiveCheckoutStore is the existing durable Commerce owner for production
// payments. It never uses the conformance manifest or in-memory catalog price.
type LiveCheckoutStore interface {
	LiveCheckoutOptions(context.Context, string, string) ([]CheckoutOption, error)
	StartLiveCheckout(context.Context, string, string, string, int64, string, ...string) (*CheckoutInstruction, error)
	ReadLiveOrder(context.Context, string, string, bool) (*OrderStatus, error)
}

func (s *Service) LiveCheckoutOptions(ctx context.Context, holdID, buyer string) ([]CheckoutOption, error) {
	if store, ok := s.journeyStore.(LiveCheckoutStore); s.liveSupplyMode && ok {
		return store.LiveCheckoutOptions(ctx, holdID, buyer)
	}
	return nil, ErrLivePaymentUnavailable
}

func (s *Service) StartLiveCheckout(ctx context.Context, holdID, buyer, method string, amount int64, currency string, expectedOrderID ...string) (*CheckoutInstruction, error) {
	if store, ok := s.journeyStore.(LiveCheckoutStore); s.liveSupplyMode && ok {
		return store.StartLiveCheckout(ctx, holdID, buyer, method, amount, currency, expectedOrderID...)
	}
	return nil, ErrLivePaymentUnavailable
}

func (s *Service) CheckoutOptions(holdID, clientIdentityID string) ([]CheckoutOption, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	// The bundled provider manifest is explicitly conformance-only. Never
	// advertise fabricated bank/card/SBP payment capability in production,
	// including when a historical fixture hold still exists in PostgreSQL.
	if s.liveSupplyMode {
		return nil, ErrLivePaymentUnavailable
	}
	hold, slot, err := s.activeHoldLocked(holdID, clientIdentityID)
	if err != nil {
		return nil, err
	}
	recipient := s.recipientLocked(slot.SpecialistID)
	amount := priceOfOffer(s.catalog.candidates, slot.OfferID, slot.SpecialistID)
	methods := payments.EligibleMethods(payments.CatalogContext{
		Currency:     "RUB",
		Jurisdiction: JurisdictionRU,
		Rail:         payments.RailBankTransfer,
	}, externalProviders())
	options := make([]CheckoutOption, 0, len(methods))
	for _, method := range methods {
		if method == payments.MethodWallet {
			continue
		}
		options = append(options, CheckoutOption{
			MethodCode:         string(method),
			RailCode:           string(payments.RailBankTransfer),
			ProviderID:         "external-bank",
			ExecutionOwner:     payments.ExternalExecutionOwner,
			AmountMinor:        amount,
			Currency:           "RUB",
			PaymentRecipientID: recipient,
			PlatformRole:       platformRole,
			APGICAcceptsFunds:  false,
		})
	}
	if err := rejectCustody(recipient, payments.ExternalExecutionOwner); err != nil {
		return nil, err
	}
	_ = hold
	return options, nil
}

type specialistProductContext struct {
	Ownership               commerce.Ownership
	ProductID               string
	OrganizationDirectionID string
}

func productContextForSpecialist(specialistID, specialistIdentityID string) (specialistProductContext, error) {
	if specialistID == "" || specialistIdentityID == "" {
		return specialistProductContext{}, commerce.ErrOwnershipIncomplete
	}
	organizationID, err := persistentid.FromRef("catalog-specialist-organization", specialistID)
	if err != nil {
		return specialistProductContext{}, err
	}
	directionID, err := persistentid.FromRef("catalog-specialist-direction", specialistID+":consultation")
	if err != nil {
		return specialistProductContext{}, err
	}
	productID, err := persistentid.FromRef("catalog-specialist-product", specialistID)
	if err != nil {
		return specialistProductContext{}, err
	}
	ownership := commerce.Ownership{
		OwnerType:             commerce.OwnerOrganization,
		OwnerID:               organizationID,
		CommercialOwnerRef:    "organization/" + organizationID,
		AuthorRefs:            []string{specialistIdentityID},
		RevenueBeneficiaryRef: specialistIdentityID,
	}
	if err := ownership.Validate(); err != nil {
		return specialistProductContext{}, err
	}
	return specialistProductContext{
		Ownership:               ownership,
		ProductID:               productID,
		OrganizationDirectionID: directionID,
	}, nil
}

func (s *Service) CreateCheckout(holdID, clientIdentityID, methodCode string) (*CheckoutInstruction, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	// In production the real provider must be certified and routed by the
	// canonical Payment control plane before checkout can be enabled.
	// Block even replaying an old conformance instruction: no invented PSP.
	if s.liveSupplyMode {
		return nil, ErrLivePaymentUnavailable
	}
	hold, err := s.ownedHoldForReplayLocked(holdID, clientIdentityID)
	if err != nil {
		return nil, err
	}
	if existing := s.instructions[hold.ID]; existing != nil {
		if existing.MethodCode != methodCode {
			return nil, ErrCheckoutLocked
		}
		return s.replayCheckoutLocked(hold, existing)
	}
	if hold.State != "ACTIVE" {
		return nil, ErrHoldNotActive
	}
	slot, ok := s.slot(hold.SlotID)
	if !ok {
		return nil, ErrSlotNotFound
	}
	if s.slotBookedLocked(slot.ID) {
		return nil, ErrSlotBooked
	}
	method := payments.MethodCode(methodCode)
	if method == payments.MethodWallet || method == "" {
		return nil, ErrMethodNotEligible
	}
	recipient := s.recipientLocked(slot.SpecialistID)
	if err := rejectCustody(recipient, payments.ExternalExecutionOwner); err != nil {
		return nil, err
	}
	productContext, err := productContextForSpecialist(slot.SpecialistID, recipient)
	if err != nil {
		return nil, err
	}
	ownership := productContext.Ownership
	amount := priceOfOffer(s.catalog.candidates, slot.OfferID, slot.SpecialistID)
	now := s.now().UTC()
	orderID, err := newJourneyID()
	if err != nil {
		return nil, err
	}
	legalSnapshot := legal.TransactionSnapshot{
		SellerOrServiceProviderID: recipient,
		CommercialOwnerID:         ownership.CommercialOwnerRef,
		PaymentRecipientID:        recipient,
		PlatformRole:              platformRole,
		FiscalResponsibilityID:    recipient,
		RefundResponsibilityID:    recipient,
		PayoutBeneficiaryID:       ownership.RevenueBeneficiaryRef,
		PolicyVersion:             "legal-conformance-v1",
	}
	if err := legalSnapshot.Validate(); err != nil {
		return nil, err
	}
	orderSnapshot, err := commerce.NewOrderSnapshot(commerce.OrderSnapshot{
		ID:                      orderID,
		BookingID:               hold.BookingID,
		OfferRef:                "offer:" + slot.SpecialistID,
		PriceSourceRef:          "catalog:conformance",
		AmountMinor:             amount,
		Currency:                "RUB",
		CommissionMinor:         0,
		PricingPolicyVersion:    "pricing-conformance-v1",
		CommissionPolicyVersion: "commission-conformance-v1",
		LegalSnapshotRef:        legalSnapshot.PolicyVersion,
		ProductID:               productContext.ProductID,
		OrganizationDirectionID: productContext.OrganizationDirectionID,
		ProductOwnerRef:         "organization/" + ownership.OwnerID,
		AuthorRefs:              append([]string(nil), ownership.AuthorRefs...),
		SellerRef:               recipient,
		CommercialOwnerRef:      ownership.CommercialOwnerRef,
		PaymentRecipientRef:     recipient,
		PlatformRole:            platformRole,
		FiscalResponsibilityRef: recipient,
		RefundResponsibilityRef: recipient,
		PayoutBeneficiaryRef:    ownership.RevenueBeneficiaryRef,
		CapturedAt:              now,
	})
	if err != nil {
		return nil, err
	}
	decision, err := payments.SelectProvider(payments.TransactionContext{
		OrderID:      orderID,
		AmountMinor:  amount,
		Currency:     "RUB",
		Jurisdiction: JurisdictionRU,
		Method:       method,
		Rail:         payments.RailBankTransfer,
	}, externalProviders(), payments.RoutingPolicy{
		Version:          routingVersion,
		OrderedProviders: []payments.ProviderID{"external-bank"},
	})
	if err != nil {
		return nil, ErrMethodNotEligible
	}
	instruction := payments.PaymentInstruction{
		OrderID:          orderID,
		ProviderID:       decision.ProviderID,
		Method:           method,
		Rail:             payments.RailBankTransfer,
		AmountMinor:      amount,
		Currency:         "RUB",
		IdempotencyKey:   hold.ID + ":" + methodCode,
		RoutingPolicyRef: decision.PolicyVersion,
	}
	if err := instruction.Validate(); err != nil {
		return nil, err
	}
	booked, err := booking.New(
		hold.BookingID,
		slot.ID,
		hold.ID,
		hold.ClientIdentityID,
		hold.ExpiresAt,
		slot.StartsAt,
		slot.EndsAt,
		now,
	)
	if err != nil {
		return nil, err
	}
	result, err := booked.Transition(booking.StatePendingPayment, now)
	if err != nil {
		return nil, err
	}
	checkoutID, err := checkoutInstructionIDForOrder(orderID)
	if err != nil {
		return nil, err
	}
	created := &CheckoutInstruction{
		ID:                 checkoutID,
		HoldID:             hold.ID,
		BookingID:          hold.BookingID,
		BookingState:       result.To,
		OrderID:            orderID,
		ProviderID:         string(decision.ProviderID),
		MethodCode:         methodCode,
		RailCode:           string(payments.RailBankTransfer),
		AmountMinor:        amount,
		Currency:           "RUB",
		ExecutionOwner:     payments.ExternalExecutionOwner,
		PaymentRecipientID: recipient,
		PlatformRole:       platformRole,
		APGICAcceptsFunds:  false,
		Notice:             checkoutNotice,
		ReasonCode:         decision.ReasonCode,
	}
	if s.journeyStore != nil {
		reason, err := s.journeyStore.CreateCheckout(CheckoutPersistence{
			Booking:              booked,
			Instruction:          created,
			LegalSnapshot:        legalSnapshot,
			Order:                orderSnapshot,
			RoutingPolicyVersion: decision.PolicyVersion,
			DecidedAt:            now,
		})
		if err != nil {
			return nil, err
		}
		if err := journeyReasonError(reason); err != nil {
			if errors.Is(err, ErrCheckoutAlreadyExists) || errors.Is(err, ErrHoldNotActive) || errors.Is(err, ErrSlotBooked) {
				if refreshErr := s.refreshJourneyLocked(); refreshErr != nil {
					return nil, refreshErr
				}
				if existing := s.instructions[hold.ID]; existing != nil {
					if existing.MethodCode != methodCode {
						return nil, ErrCheckoutLocked
					}
					return s.replayCheckoutLocked(s.holds[hold.ID], existing)
				}
			}
			return nil, err
		}
	}
	s.bookings[booked.ID] = booked
	hold.State = "CONSUMED"
	hold.BookingState = result.To
	delete(s.slotHolds, slot.ID)
	s.instructions[hold.ID] = created
	copyInstruction := *created
	return &copyInstruction, nil
}

// replayCheckoutLocked applies one invariant to both direct retries and
// PostgreSQL conflict refreshes. A stale/mismatched instruction is never returned.
func (s *Service) replayCheckoutLocked(hold *Hold, existing *CheckoutInstruction) (*CheckoutInstruction, error) {
	if hold == nil || existing == nil || hold.State != "CONSUMED" ||
		hold.BookingState != booking.StatePendingPayment ||
		existing.HoldID != hold.ID || existing.BookingID != hold.BookingID {
		return nil, ErrHoldNotActive
	}
	booked := s.bookings[existing.BookingID]
	if booked == nil || booked.HoldID != hold.ID || booked.ID != hold.BookingID ||
		booked.ClientIdentityID != hold.ClientIdentityID ||
		booked.State != booking.StatePendingPayment {
		return nil, ErrHoldNotActive
	}
	copyInstruction := *existing
	return &copyInstruction, nil
}

func (s *Service) ownedHoldForReplayLocked(holdID, clientIdentityID string) (*Hold, error) {
	if err := s.expireHoldsLocked(); err != nil {
		return nil, err
	}
	hold, ok := s.holds[holdID]
	if !ok {
		return nil, ErrHoldNotFound
	}
	if hold.ClientIdentityID != clientIdentityID {
		return nil, ErrIdentityMismatch
	}
	return hold, nil
}

func (s *Service) ownedHoldLocked(holdID, clientIdentityID string) (*Hold, Slot, error) {
	hold, err := s.ownedHoldForReplayLocked(holdID, clientIdentityID)
	if err != nil {
		return nil, Slot{}, err
	}
	slot, ok := s.slot(hold.SlotID)
	if !ok {
		return nil, Slot{}, ErrSlotNotFound
	}
	return hold, slot, nil
}

func (s *Service) activeHoldLocked(holdID, clientIdentityID string) (*Hold, Slot, error) {
	hold, slot, err := s.ownedHoldLocked(holdID, clientIdentityID)
	if err != nil {
		return nil, Slot{}, err
	}
	if hold.State != "ACTIVE" {
		return nil, Slot{}, ErrHoldNotActive
	}
	return hold, slot, nil
}

func (s *Service) recipientLocked(specialistID string) string {
	for _, candidate := range s.catalog.candidates {
		if candidate.Profile.ID == specialistID {
			return candidate.Profile.IdentityID
		}
	}
	return ""
}

func rejectCustody(recipient, executionOwner string) error {
	foldedRecipient := strings.ToLower(recipient)
	if recipient == "" || strings.Contains(foldedRecipient, "apgic") || executionOwner != payments.ExternalExecutionOwner {
		return ErrCustodyForbidden
	}
	return nil
}
