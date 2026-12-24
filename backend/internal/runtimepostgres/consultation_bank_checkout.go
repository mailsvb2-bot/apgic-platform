package runtimepostgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/booking"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/commerce"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/demand"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/legal"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/payments"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/persistentid"
)

type liveCheckoutBasis struct {
	slot, offer, product, owner, direction, commercial, beneficiary, authors, linkedBooking string
	config, terminal, digest, provider, currency                                            string
	price                                                                                   int64
	expires, starts, ends                                                                   time.Time
}

// Only the exact, still-payable canonical booking created by the Duty handoff
// may reuse a consumed hold. Its accepted quote and original slot must agree
// with the current published offer; no unrelated consumed hold is payable.
// Callers use the same predicate before presenting an option and under the
// R2 checkout transaction before creating its one immutable order.
const dutyCheckoutLink = `b.id IS NOT NULL AND b.state='HELD'
 AND b.client_identity_id=h.client_identity_id AND b.slot_id=h.slot_id
 AND b.hold_expires_at=h.expires_at AND b.starts_at=s.starts_at AND b.ends_at=s.ends_at
 AND d.client_identity_id=h.client_identity_id AND d.help_intent_id=h.help_intent_id
 AND d.specialist_identity_id=s.specialist_identity_id AND d.offer_id=offer.id
 AND d.price_minor=offer.price_minor AND d.currency=offer.currency
 AND d.state IN ('ACCEPTED','EXPIRED','INVALIDATED') AND d.responded_at IS NOT NULL
 AND NOT EXISTS (SELECT 1 FROM orders existing WHERE existing.booking_id=b.id)`

const liveCheckoutSourceSQL = `SELECT s.id::text,offer.id::text,p.id::text,
 lower(p.owner_type)||'/'||p.owner_id::text,p.organization_direction_id::text,
 p.commercial_owner_ref,p.revenue_beneficiary_ref,to_json(p.author_refs)::text,
 cfg.id::text,seller.terminal_key,seller.approved_config_sha256,ci.provider_kind,
 offer.currency,offer.price_minor,h.expires_at,s.starts_at,s.ends_at,COALESCE(b.id::text,'')
 FROM booking_holds h JOIN booking_slots s ON s.id=h.slot_id
 JOIN specialist_bookable_offers offer ON offer.id=s.specialist_offer_id AND offer.id=h.specialist_offer_id
 LEFT JOIN bookings b ON b.hold_id=h.id
 LEFT JOIN instant_booking_links l ON l.booking_id=b.id
 LEFT JOIN instant_dispatches d ON d.id=l.dispatch_id
 JOIN products p ON p.id=offer.product_id
 JOIN commerce_bank_seller_bindings seller ON seller.product_owner_ref=lower(p.owner_type)||'/'||p.owner_id::text
 JOIN payment_provider_config_versions cfg ON cfg.id=seller.provider_config_id AND cfg.credential_version_ref=seller.credential_version_ref
 JOIN connector_instances ci ON ci.id=cfg.provider_instance_id
 JOIN LATERAL (SELECT health,guardrail_action,observed_at FROM payment_provider_health_snapshots
 WHERE provider_config_id=cfg.id ORDER BY observed_at DESC,created_at DESC,id DESC LIMIT 1) health ON true
 WHERE h.id=$1::uuid AND h.client_identity_id=$2::uuid AND ((h.state='ACTIVE' AND b.id IS NULL) OR (h.state='CONSUMED' AND ` + dutyCheckoutLink + `))
 AND NOT s.retired AND h.expires_at>clock_timestamp() AND s.starts_at>clock_timestamp()
 AND s.tenant_scope='specialist/live' AND apgic_live_offer_valid(offer.id)
 AND NOT apgic_account_restricted(h.client_identity_id) AND NOT apgic_account_restricted(s.specialist_identity_id)
 AND seller.revoked_at IS NULL AND cfg.status='ACTIVE' AND ci.status='ACTIVE'
 AND ci.capability_class='PAYMENT_PROVIDER' AND ci.provider_kind='TBANK'
 AND cfg.effective_from<=now() AND 'RU'=ANY(cfg.jurisdiction_codes) AND 'RUB'=ANY(cfg.currencies)
 AND 'BANK_CARD'=ANY(cfg.method_codes) AND 'APGIC_PAYMENT_PROVIDER'=ANY(cfg.rail_codes)
 AND health.health='HEALTHY' AND health.guardrail_action='ALLOW_NEW_ATTEMPTS'
 AND health.observed_at BETWEEN now()-interval '10 minutes' AND now()`

func (c *Checker) liveCheckoutSource(ctx context.Context, hold, buyer string) (liveCheckoutBasis, academyBankSellerSecret, error) {
	var b liveCheckoutBasis
	var seller academyBankSellerSecret
	if c == nil || c.db == nil || os.Getenv("APGIC_TBANK_CONSULTATION_CHECKOUT_ENABLED") != "true" ||
		os.Getenv("APGIC_ACADEMY_TBANK_WEBHOOK_ENABLED") != "true" {
		return b, seller, demand.ErrLivePaymentUnavailable
	}
	if !academyMediaUUID(hold) || !academyMediaUUID(buyer) {
		return b, seller, demand.ErrHoldNotFound
	}
	err := c.db.QueryRowContext(ctx, liveCheckoutSourceSQL, hold, buyer).Scan(
		&b.slot, &b.offer, &b.product, &b.owner, &b.direction, &b.commercial, &b.beneficiary, &b.authors,
		&b.config, &b.terminal, &b.digest, &b.provider, &b.currency, &b.price, &b.expires, &b.starts, &b.ends, &b.linkedBooking)
	if errors.Is(err, sql.ErrNoRows) {
		return b, seller, demand.ErrLivePaymentUnavailable
	}
	if err != nil {
		return b, seller, err
	}
	seller, err = academyLoadApprovedBankSellerSecret(b.config, b.terminal, b.digest)
	if err != nil || seller.CommercialOwnerRef != b.commercial || seller.PayoutBeneficiaryRef != b.beneficiary ||
		seller.PlatformRole != "MARKETPLACE_INTERMEDIARY" || seller.PaymentRecipientRef == "" ||
		seller.CommissionMinor < 0 || seller.CommissionMinor > b.price {
		return b, seller, demand.ErrLivePaymentUnavailable
	}
	return b, seller, nil
}

func (c *Checker) LiveCheckoutOptions(ctx context.Context, hold, buyer string) ([]demand.CheckoutOption, error) {
	if c == nil || c.db == nil || ctx == nil || !academyMediaUUID(hold) || !academyMediaUUID(buyer) ||
		os.Getenv("APGIC_TBANK_CONSULTATION_CHECKOUT_ENABLED") != "true" || os.Getenv("APGIC_ACADEMY_TBANK_WEBHOOK_ENABLED") != "true" {
		return nil, demand.ErrLivePaymentUnavailable
	}
	attempt, instruction, terminal, digest, found, err := c.readExistingConsultationCheckout(ctx, hold, buyer)
	if err != nil {
		return nil, err
	}
	if found {
		if attempt.State != "CREATED" || attempt.ProviderReference.Valid {
			return []demand.CheckoutOption{}, nil
		}
		if _, err := academyLoadApprovedBankSellerSecret(attempt.ProviderConfigID, terminal, digest); err != nil {
			return nil, demand.ErrLivePaymentUnavailable
		}
		return []demand.CheckoutOption{{MethodCode: "BANK_CARD", RailCode: "APGIC_PAYMENT_PROVIDER",
			ProviderID: "TBANK", ExecutionOwner: payments.ExternalExecutionOwner, AmountMinor: attempt.AmountMinor,
			Currency: attempt.Currency, PaymentRecipientID: instruction.PaymentRecipientID, PlatformRole: instruction.PlatformRole,
			ResumeCreated: true}}, nil
	}
	b, seller, err := c.liveCheckoutSource(ctx, hold, buyer)
	if err != nil {
		return nil, err
	}
	return []demand.CheckoutOption{{MethodCode: "BANK_CARD", RailCode: "APGIC_PAYMENT_PROVIDER",
		ProviderID: b.provider, ExecutionOwner: payments.ExternalExecutionOwner, AmountMinor: b.price,
		Currency: b.currency, PaymentRecipientID: seller.PaymentRecipientRef, PlatformRole: seller.PlatformRole}}, nil
}

func (c *Checker) StartLiveCheckout(ctx context.Context, hold, buyer, method string, amount int64, currency string) (*demand.CheckoutInstruction, error) {
	if method != "BANK_CARD" {
		return nil, demand.ErrMethodNotEligible
	}
	if c == nil || c.db == nil || ctx == nil || !academyMediaUUID(hold) || !academyMediaUUID(buyer) ||
		os.Getenv("APGIC_TBANK_CONSULTATION_CHECKOUT_ENABLED") != "true" || os.Getenv("APGIC_ACADEMY_TBANK_WEBHOOK_ENABLED") != "true" {
		return nil, demand.ErrLivePaymentUnavailable
	}
	if amount <= 0 || currency != "RUB" {
		return nil, demand.ErrEvidenceMismatch
	}
	if resumed, found, err := c.resumeCreatedConsultationCheckout(ctx, hold, buyer, amount, currency); found || err != nil {
		return resumed, err
	}
	b, seller, err := c.liveCheckoutSource(ctx, hold, buyer)
	if err != nil {
		return nil, err
	}
	if amount <= 0 || currency != "RUB" || b.price != amount || b.currency != currency {
		return nil, demand.ErrEvidenceMismatch
	}
	root := os.Getenv("APGIC_TBANK_CA_BUNDLE_PATH")
	if !filepath.IsAbs(root) {
		return nil, demand.ErrLivePaymentUnavailable
	}
	roots, err := os.ReadFile(root)
	if err != nil {
		return nil, demand.ErrLivePaymentUnavailable
	}
	bank, err := payments.NewTBankAcquiringWithCABundle(b.terminal, seller.Password, roots)
	if err != nil {
		return nil, demand.ErrLivePaymentUnavailable
	}
	receipt, err := bankSellerReceipt(seller, b.price)
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	bookingID := b.linkedBooking
	if bookingID == "" {
		bookingID, err = demandBookingIDForHold(hold)
		if err != nil {
			return nil, err
		}
	}
	orderID, err := persistentid.New()
	if err != nil {
		return nil, err
	}
	booked, err := booking.New(bookingID, b.slot, hold, buyer, b.expires, b.starts, b.ends, now)
	if err != nil {
		return nil, err
	}
	if _, err = booked.Transition(booking.StatePendingPayment, now); err != nil {
		return nil, err
	}
	var authors []string
	if err = json.Unmarshal([]byte(b.authors), &authors); err != nil {
		return nil, err
	}
	policy := legal.TransactionSnapshot{SellerOrServiceProviderID: seller.SellerRef,
		CommercialOwnerID: seller.CommercialOwnerRef, PaymentRecipientID: seller.PaymentRecipientRef,
		PlatformRole: seller.PlatformRole, FiscalResponsibilityID: seller.FiscalResponsibilityRef,
		RefundResponsibilityID: seller.RefundResponsibilityRef, PayoutBeneficiaryID: seller.PayoutBeneficiaryRef,
		PolicyVersion: seller.LegalPolicyVersion}
	if err = policy.Validate(); err != nil {
		return nil, err
	}
	order, err := commerce.NewOrderSnapshot(commerce.OrderSnapshot{
		ID: orderID, BookingID: bookingID, OfferRef: "offer/" + b.offer,
		PriceSourceRef: "specialist/bookable-offer/" + b.offer, AmountMinor: b.price, Currency: b.currency,
		CommissionMinor: seller.CommissionMinor, PricingPolicyVersion: seller.PricingPolicyVersion,
		CommissionPolicyVersion: seller.CommissionPolicyVersion, LegalSnapshotRef: seller.LegalPolicyVersion,
		ProductID: b.product, OrganizationDirectionID: b.direction, ProductOwnerRef: b.owner, AuthorRefs: authors,
		SellerRef: seller.SellerRef, CommercialOwnerRef: seller.CommercialOwnerRef, PaymentRecipientRef: seller.PaymentRecipientRef,
		PlatformRole: seller.PlatformRole, FiscalResponsibilityRef: seller.FiscalResponsibilityRef,
		RefundResponsibilityRef: seller.RefundResponsibilityRef, PayoutBeneficiaryRef: seller.PayoutBeneficiaryRef, CapturedAt: now})
	if err != nil {
		return nil, err
	}
	id, err := persistentid.FromRef("checkout-instruction", orderID)
	if err != nil {
		return nil, err
	}
	instruction := &demand.CheckoutInstruction{ID: id, HoldID: hold, BookingID: bookingID, BookingState: booking.StatePendingPayment,
		OrderID: orderID, ProviderID: b.provider, MethodCode: method, RailCode: "APGIC_PAYMENT_PROVIDER", AmountMinor: b.price,
		Currency: b.currency, ExecutionOwner: payments.ExternalExecutionOwner, PaymentRecipientID: seller.PaymentRecipientRef,
		PlatformRole: seller.PlatformRole, Notice: "Оплата выполняется внешним банком. Запись подтверждается после проверки платежа.",
		ReasonCode: payments.ReasonRouteSelected}
	reason, err := c.CreateCheckout(demand.CheckoutPersistence{Booking: booked, Instruction: instruction, LegalSnapshot: policy,
		Order: order, ProviderConfigID: b.config, RoutingPolicyVersion: seller.RoutingPolicyVersion, DecidedAt: now})
	if err != nil {
		return nil, err
	}
	if reason != "BOOK_CREATED" {
		return nil, demand.ErrCheckoutLocked
	}
	attempt, err := persistentid.FromRef("payment-attempt", orderID)
	if err != nil {
		return nil, err
	}
	result, err := c.executePreparedBankInit(ctx, buyer, AcademyBankAttempt{OrderID: orderID, AttemptID: attempt,
		ProviderConfigID: b.config, ProductID: b.product, BuyerID: buyer, AmountMinor: b.price, Currency: b.currency, State: "CREATED"},
		receipt, seller.Description, "https://apgic.ru/v1/payments/tbank/notification", bank, true)
	if err != nil {
		return nil, demand.ErrLivePaymentUnavailable
	}
	instruction.PaymentURL = result.PaymentURL
	return instruction, nil
}

// resumeCreatedConsultationCheckout continues only the original authorization.
func (c *Checker) readExistingConsultationCheckout(ctx context.Context, hold, buyer string) (AcademyBankAttempt, demand.CheckoutInstruction, string, string, bool, error) {
	var attempt AcademyBankAttempt
	var instruction demand.CheckoutInstruction
	var terminal, digest string
	err := c.db.QueryRowContext(ctx, `SELECT o.id::text,pa.id::text,cfg.id::text,o.product_id::text,
 o.amount_minor,o.currency,pa.state,pa.provider_reference,b.id::text,o.payment_recipient_ref,o.platform_role,
 seller.terminal_key,seller.approved_config_sha256
 FROM orders o JOIN bookings b ON b.id=o.booking_id JOIN booking_slots s ON s.id=b.slot_id
 JOIN payment_attempts pa ON pa.order_id=o.id
 JOIN payment_routing_decisions route ON route.id=pa.routing_decision_id
 JOIN payment_provider_config_versions cfg ON cfg.id=route.provider_config_id
 JOIN connector_instances ci ON ci.id=cfg.provider_instance_id
 JOIN commerce_bank_seller_bindings seller ON seller.product_owner_ref=o.product_owner_ref
 AND seller.provider_config_id=cfg.id AND seller.credential_version_ref=cfg.credential_version_ref
 AND seller.approved_at<=pa.created_at AND seller.revoked_at IS NULL
 WHERE b.hold_id=$1::uuid AND b.client_identity_id=$2::uuid AND s.tenant_scope='specialist/live'
 AND b.state='PENDING_PAYMENT' AND b.hold_expires_at>clock_timestamp() AND b.starts_at>clock_timestamp()
 AND ci.provider_kind='TBANK' AND route.selected_method_code='BANK_CARD'
 AND route.selected_rail_code='APGIC_PAYMENT_PROVIDER' AND cfg.status='ACTIVE' AND ci.status='ACTIVE'
 ORDER BY pa.created_at DESC,pa.id DESC LIMIT 1`, hold, buyer).
		Scan(&attempt.OrderID, &attempt.AttemptID, &attempt.ProviderConfigID, &attempt.ProductID,
			&attempt.AmountMinor, &attempt.Currency, &attempt.State, &attempt.ProviderReference,
			&instruction.BookingID, &instruction.PaymentRecipientID, &instruction.PlatformRole, &terminal, &digest)
	if errors.Is(err, sql.ErrNoRows) {
		return attempt, instruction, terminal, digest, false, nil
	}
	if err != nil {
		return attempt, instruction, terminal, digest, true, err
	}
	attempt.BuyerID = buyer
	return attempt, instruction, terminal, digest, true, nil
}

func (c *Checker) resumeCreatedConsultationCheckout(ctx context.Context, hold, buyer string, amount int64, currency string) (*demand.CheckoutInstruction, bool, error) {
	attempt, instruction, terminal, digest, found, err := c.readExistingConsultationCheckout(ctx, hold, buyer)
	if err != nil || !found {
		return nil, found, err
	}
	if attempt.State != "CREATED" || attempt.ProviderReference.Valid {
		return nil, true, demand.ErrCheckoutLocked
	}
	if attempt.AmountMinor != amount || attempt.Currency != currency {
		return nil, true, demand.ErrEvidenceMismatch
	}
	attempt.BuyerID = buyer
	seller, err := academyLoadApprovedBankSellerSecret(attempt.ProviderConfigID, terminal, digest)
	if err != nil {
		return nil, true, demand.ErrLivePaymentUnavailable
	}
	bank, err := bankFromApprovedBinding(attempt.ProviderConfigID, terminal, digest)
	if err != nil {
		return nil, true, demand.ErrLivePaymentUnavailable
	}
	receipt, err := bankSellerReceipt(seller, amount)
	if err != nil {
		return nil, true, err
	}
	result, err := c.executePreparedBankInit(ctx, buyer, attempt, receipt, seller.Description,
		"https://apgic.ru/v1/payments/tbank/notification", bank, true)
	if err != nil {
		return nil, true, demand.ErrLivePaymentUnavailable
	}
	instruction.ID, err = persistentid.FromRef("checkout-instruction", attempt.OrderID)
	if err != nil {
		return nil, true, err
	}
	instruction.HoldID = hold
	instruction.OrderID = attempt.OrderID
	instruction.BookingState = booking.StatePendingPayment
	instruction.ProviderID = "TBANK"
	instruction.MethodCode = "BANK_CARD"
	instruction.RailCode = "APGIC_PAYMENT_PROVIDER"
	instruction.AmountMinor = amount
	instruction.Currency = currency
	instruction.ExecutionOwner = payments.ExternalExecutionOwner
	instruction.Notice = "Оплата выполняется внешним банком. Запись подтверждается после проверки платежа."
	instruction.ReasonCode = payments.ReasonRouteSelected
	instruction.PaymentURL = result.PaymentURL
	return &instruction, true, nil
}

// Live routing shares the existing order writer but cannot bootstrap a
// provider or synthesize health evidence. The approval is rechecked in SQL.
func (c *Checker) liveCheckoutRoutingTx(ctx context.Context, tx *sql.Tx, p demand.CheckoutPersistence) (string, string, []byte, []byte, error) {
	var config, health string
	var candidate, evidence []byte
	err := tx.QueryRowContext(ctx, `SELECT cfg.id::text,h.id::text,
 jsonb_build_array(jsonb_build_object('provider_config_id',cfg.id,'certification_evidence_refs',cfg.certification_evidence_refs,'eligible',true)),
 jsonb_build_object('health',h.health,'guardrail_action',h.guardrail_action,'evidence_refs',h.evidence_refs,'observed_at',h.observed_at)
 FROM payment_provider_config_versions cfg JOIN connector_instances ci ON ci.id=cfg.provider_instance_id
 JOIN commerce_bank_seller_bindings seller ON seller.provider_config_id=cfg.id AND seller.credential_version_ref=cfg.credential_version_ref
 JOIN LATERAL (SELECT * FROM payment_provider_health_snapshots WHERE provider_config_id=cfg.id
 ORDER BY observed_at DESC,created_at DESC,id DESC LIMIT 1) h ON true
 WHERE cfg.id=$1::uuid AND seller.product_owner_ref=$2 AND seller.revoked_at IS NULL
 AND cfg.status='ACTIVE' AND ci.status='ACTIVE' AND ci.capability_class='PAYMENT_PROVIDER' AND ci.provider_kind='TBANK'
 AND cfg.effective_from<=now() AND 'RU'=ANY(cfg.jurisdiction_codes) AND 'RUB'=ANY(cfg.currencies)
 AND 'BANK_CARD'=ANY(cfg.method_codes) AND 'APGIC_PAYMENT_PROVIDER'=ANY(cfg.rail_codes)
 AND h.health='HEALTHY' AND h.guardrail_action='ALLOW_NEW_ATTEMPTS'
 AND h.observed_at BETWEEN now()-interval '10 minutes' AND $3 FOR SHARE OF seller,ci`,
		p.ProviderConfigID, p.Order.ProductOwnerRef, p.DecidedAt).Scan(&config, &health, &candidate, &evidence)
	return config, health, candidate, evidence, err
}

func (c *Checker) ReadLiveOrder(ctx context.Context, id, buyer string, byBooking bool) (*demand.OrderStatus, error) {
	if !academyMediaUUID(id) || !academyMediaUUID(buyer) {
		return nil, demand.ErrOrderNotFound
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	var result demand.OrderStatus
	err := c.db.QueryRowContext(ctx, `SELECT o.id::text,b.id::text,b.state,o.amount_minor,o.currency,
 ci.provider_kind,route.selected_method_code,
 CASE WHEN pa.state='SUCCEEDED' AND EXISTS(SELECT 1 FROM payment_effects e
 JOIN payment_webhook_receipts w ON w.id=e.receipt_id AND w.signature_verified
 JOIN ledger_entries l ON l.id=e.ledger_entry_id AND l.economic_event_ref=o.id::text
 AND l.amount_minor=o.amount_minor AND l.currency=o.currency
 WHERE e.attempt_id=pa.id AND e.effect_kind='CAPTURED') THEN 'CAPTURED' ELSE 'PENDING_PROVIDER' END,
 COALESCE((SELECT r.state FROM refund_requests r WHERE r.order_id=o.id ORDER BY r.created_at DESC,r.id DESC LIMIT 1),'')
 FROM orders o JOIN bookings b ON b.id=o.booking_id JOIN booking_slots s ON s.id=b.slot_id
 JOIN LATERAL (SELECT * FROM payment_attempts WHERE order_id=o.id ORDER BY created_at DESC,id DESC LIMIT 1) pa ON true
 JOIN payment_routing_decisions route ON route.id=pa.routing_decision_id
 JOIN payment_provider_config_versions cfg ON cfg.id=route.provider_config_id
 JOIN connector_instances ci ON ci.id=cfg.provider_instance_id
 WHERE b.client_identity_id=$2::uuid AND s.tenant_scope='specialist/live'
 AND ((NOT $3::boolean AND o.id=$1::uuid) OR ($3::boolean AND b.id=$1::uuid))`, id, buyer, byBooking).
		Scan(&result.OrderID, &result.BookingID, &result.BookingState, &result.AmountMinor, &result.Currency,
			&result.ProviderID, &result.PaymentMethod, &result.PaymentState, &result.RefundState)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, demand.ErrOrderNotFound
	}
	if err != nil {
		return nil, err
	}
	return &result, nil
}
