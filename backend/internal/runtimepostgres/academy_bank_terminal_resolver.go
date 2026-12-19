package runtimepostgres

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/academy"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/payments"
)

// AcademyBankForTerminal selects a trusted operator-approved bank credential
// for a webhook's UNTRUSTED terminal selector. This does NOT authenticate the
// webhook: AcademyCommitBankCapture must independently verify its signature
// and the persisted original Commerce order, terminal, amount and GetState.
// A webhook cannot introduce or authorize a different seller or terminal.
func (c *Checker) AcademyBankForTerminal(ctx context.Context, terminal string) (*payments.TBankAcquiring, error) {
	return c.BankForTerminal(ctx, terminal)
}

// BankForTerminal resolves the shared Commerce seller binding, independent of
// the product fulfillment kind. The caller still verifies signed evidence.
func (c *Checker) BankForTerminal(ctx context.Context, terminal string) (*payments.TBankAcquiring, error) {
	if ctx == nil || c == nil || c.db == nil || terminal == "" || len(terminal) > 128 {
		return nil, academy.ErrUnavailable
	}
	var configID, approvedDigest string
	err := c.db.QueryRowContext(ctx, `
 SELECT seller.provider_config_id::text,seller.approved_config_sha256
 FROM commerce_bank_seller_bindings seller
 JOIN payment_provider_config_versions cfg ON cfg.id=seller.provider_config_id
 JOIN connector_instances ci ON ci.id=cfg.provider_instance_id
 WHERE seller.terminal_key=$1 AND seller.revoked_at IS NULL
  AND seller.credential_version_ref=cfg.credential_version_ref
  AND cfg.status='ACTIVE' AND ci.status='ACTIVE'
  AND ci.capability_class='PAYMENT_PROVIDER' AND ci.provider_kind='TBANK'
 `, terminal).Scan(&configID, &approvedDigest)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, academy.ErrDenied
	}
	if err != nil {
		return nil, err
	}
	return bankFromApprovedBinding(configID, terminal, approvedDigest)
}

// BankForOrderTerminal resolves only the immutable original routing version.
// Revocation blocks new Init but must not erase already incurred obligations.
// No fallback to a newer terminal credential is permitted.
func (c *Checker) BankForOrderTerminal(ctx context.Context, orderID, terminal string) (*payments.TBankAcquiring, error) {
	return c.bankForOrderAttemptTerminal(ctx, orderID, "", terminal)
}

// BankForAttemptTerminal binds recovery to the persisted original attempt,
// even when another attempt for the same order used the same terminal.
func (c *Checker) BankForAttemptTerminal(ctx context.Context, orderID, attemptID, terminal string) (*payments.TBankAcquiring, error) {
	if !academyMediaUUID(attemptID) {
		return nil, academy.ErrDenied
	}
	return c.bankForOrderAttemptTerminal(ctx, orderID, attemptID, terminal)
}

func (c *Checker) bankForOrderAttemptTerminal(ctx context.Context, orderID, attemptID, terminal string) (*payments.TBankAcquiring, error) {
	if ctx == nil || c == nil || c.db == nil || !academyMediaUUID(orderID) || terminal == "" || len(terminal) > 128 {
		return nil, academy.ErrDenied
	}
	var configID, digest string
	err := c.db.QueryRowContext(ctx, `SELECT cfg.id::text,seller.approved_config_sha256
 FROM orders o JOIN payment_attempts pa ON pa.order_id=o.id
 JOIN payment_routing_decisions route ON route.id=pa.routing_decision_id
 JOIN payment_provider_config_versions cfg ON cfg.id=route.provider_config_id
 JOIN connector_instances ci ON ci.id=cfg.provider_instance_id
 JOIN commerce_bank_seller_bindings seller ON seller.product_owner_ref=o.product_owner_ref
 AND seller.provider_config_id=cfg.id AND seller.credential_version_ref=cfg.credential_version_ref
 AND seller.approved_at<=pa.created_at AND (seller.revoked_at IS NULL OR seller.revoked_at>=pa.created_at)
 WHERE o.id=$1::uuid AND (NULLIF($3,'') IS NULL OR pa.id=NULLIF($3,'')::uuid) AND seller.terminal_key=$2 AND ci.provider_kind='TBANK'
 AND ci.capability_class='PAYMENT_PROVIDER' AND route.selected_method_code='BANK_CARD'
 AND route.selected_rail_code='APGIC_PAYMENT_PROVIDER'
 AND pa.state IN ('SENT','PENDING','AMBIGUOUS','SUCCEEDED')
 AND (pa.provider_reference IS NULL OR split_part(pa.provider_reference,'/',2)=$2)
 ORDER BY pa.created_at DESC,pa.id DESC,seller.approved_at DESC,seller.id DESC LIMIT 1`, orderID, terminal, attemptID).Scan(&configID, &digest)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, academy.ErrDenied
	}
	if err != nil {
		return nil, err
	}
	return bankFromApprovedBinding(configID, terminal, digest)
}

func bankFromApprovedBinding(configID, terminal, approvedDigest string) (*payments.TBankAcquiring, error) {
	seller, err := academyLoadApprovedBankSellerSecret(configID, terminal, approvedDigest)
	if err != nil {
		return nil, err
	}
	caPath := os.Getenv("APGIC_TBANK_CA_BUNDLE_PATH")
	if !filepath.IsAbs(caPath) {
		return nil, academy.ErrUnavailable
	}
	ca, err := os.ReadFile(caPath)
	if err != nil {
		return nil, academy.ErrUnavailable
	}
	bank, err := payments.NewTBankAcquiringWithCABundle(terminal, seller.Password, ca)
	if err != nil {
		return nil, academy.ErrUnavailable
	}
	return bank, nil
}
