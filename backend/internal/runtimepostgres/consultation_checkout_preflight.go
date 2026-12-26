package runtimepostgres

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/academy"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/legal"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/payments"
)

// All new consultation payment choices, transaction admission and seller
// readiness use the same provider/route and freshness predicate. No reader
// creates an order or calls an external provider.
const consultationBankRoutePredicate = `seller.revoked_at IS NULL AND cfg.status='ACTIVE' AND ci.status='ACTIVE'
 AND ci.capability_class='PAYMENT_PROVIDER' AND ci.provider_kind='TBANK'
 AND cfg.effective_from<=now() AND 'RU'=ANY(cfg.jurisdiction_codes) AND 'RUB'=ANY(cfg.currencies)
 AND 'BANK_CARD'=ANY(cfg.method_codes) AND 'APGIC_PAYMENT_PROVIDER'=ANY(cfg.rail_codes)`
const consultationBankHealthPredicate = `health.health='HEALTHY' AND health.guardrail_action='ALLOW_NEW_ATTEMPTS'
 AND health.observed_at>=now()-interval '10 minutes'`
const consultationBankCallback = "https://apgic.ru/v1/payments/tbank/notification"

type consultationCheckoutDeps struct {
	checkoutEnabled, webhookEnabled bool
	loadSeller                      func(string, string, string) (academyBankSellerSecret, error)
	loadCA                          func() ([]byte, error)
	// Private integration-test transport only; production dependencies never set it.
	verifiedBankTransport func(academyBankSellerSecret, string) (*payments.TBankAcquiring, error)
}

func consultationCheckoutRelease() (bool, bool) {
	return os.Getenv("APGIC_TBANK_CONSULTATION_CHECKOUT_ENABLED") == "true", os.Getenv("APGIC_ACADEMY_TBANK_WEBHOOK_ENABLED") == "true"
}
func consultationCheckoutReleaseEnabled() bool { a, b := consultationCheckoutRelease(); return a && b }
func defaultConsultationCheckoutDeps() consultationCheckoutDeps {
	a, b := consultationCheckoutRelease()
	return consultationCheckoutDeps{checkoutEnabled: a, webhookEnabled: b, loadSeller: academyLoadApprovedBankSellerSecret, loadCA: func() ([]byte, error) {
		root := os.Getenv("APGIC_TBANK_CA_BUNDLE_PATH")
		if !filepath.IsAbs(root) {
			return nil, academy.ErrUnavailable
		}
		info, err := os.Stat(root)
		if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > 262144 {
			return nil, academy.ErrUnavailable
		}
		f, err := os.Open(root)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		return io.ReadAll(io.LimitReader(f, 262145))
	}}
}
func consultationSellerLegal(s academyBankSellerSecret) legal.TransactionSnapshot {
	return legal.TransactionSnapshot{SellerOrServiceProviderID: s.SellerRef, CommercialOwnerID: s.CommercialOwnerRef, PaymentRecipientID: s.PaymentRecipientRef, PlatformRole: s.PlatformRole, FiscalResponsibilityID: s.FiscalResponsibilityRef, RefundResponsibilityID: s.RefundResponsibilityRef, PayoutBeneficiaryID: s.PayoutBeneficiaryRef, PolicyVersion: s.LegalPolicyVersion}
}
func consultationSellerPolicyMatches(s academyBankSellerSecret, commercial, beneficiary string, amount int64) bool {
	return s.CommercialOwnerRef == commercial && s.PayoutBeneficiaryRef == beneficiary && s.PlatformRole == "MARKETPLACE_INTERMEDIARY" && s.CommissionMinor >= 0 && s.CommissionMinor <= amount && consultationSellerLegal(s).Validate() == nil && strings.TrimSpace(s.PricingPolicyVersion) != "" && strings.TrimSpace(s.CommissionPolicyVersion) != "" && strings.TrimSpace(s.RoutingPolicyVersion) != ""
}

// Local preflight verifies receipt and explicit CA trust before any new
// canonical order is written. OrderId here is only an adapter-format probe;
// it is never persisted, sent, reserved or claimed as purchase evidence.
func consultationLocalBankPreflight(s academyBankSellerSecret, terminal string, amount int64, loadCA func() ([]byte, error)) (*payments.TBankAcquiring, json.RawMessage, string) {
	receipt, err := bankSellerReceipt(s, amount)
	if err != nil || payments.ValidateTBankInitRequest(payments.TBankInitRequest{OrderID: "format-preflight-only", AmountMinor: amount, Description: s.Description, NotificationURL: consultationBankCallback, Receipt: receipt}) != nil {
		return nil, nil, "RECEIPT_INVALID"
	}
	roots, err := loadCA()
	if err != nil {
		return nil, nil, "LOCAL_TRUST_UNAVAILABLE"
	}
	bank, err := payments.NewTBankAcquiringWithCABundle(terminal, s.Password, roots)
	if err != nil {
		return nil, nil, "LOCAL_TRUST_UNAVAILABLE"
	}
	return bank, receipt, "VERIFIED_LOCAL"
}

// The transport is selected only after the canonical local CA and receipt
// checks pass. Default production dependencies have no override.
func (d consultationCheckoutDeps) bankPreflight(s academyBankSellerSecret, terminal string, amount int64) (*payments.TBankAcquiring, json.RawMessage, string) {
	bank, receipt, state := consultationLocalBankPreflight(s, terminal, amount, d.loadCA)
	if state == "VERIFIED_LOCAL" && d.verifiedBankTransport != nil {
		var err error
		bank, err = d.verifiedBankTransport(s, terminal)
		if err != nil || bank == nil || bank.TerminalKey() != terminal {
			return nil, nil, "LOCAL_TRUST_UNAVAILABLE"
		}
	}
	return bank, receipt, state
}
