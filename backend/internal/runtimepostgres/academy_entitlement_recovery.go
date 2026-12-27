package runtimepostgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/academy"
)

// A recovery is a projection repair of an already committed capture, NOT a
// new payment or a new access grant. The existing capture transaction records
// the original entitlement ID and the dual signed-webhook/GetState proof in
// its immutable audit row. Require the complete original evidence graph.
const verifiedAcademyEntitlementRecovery = `
 FROM store_transaction_verifications v
 JOIN orders o ON o.id=v.order_id AND o.booking_id IS NULL
  AND o.direct_buyer_identity_id=v.identity_id AND o.product_id::text=v.product_ref
 JOIN payment_attempts pa ON pa.id=v.payment_attempt_id AND pa.order_id=o.id
  AND pa.state='SUCCEEDED' AND pa.amount_minor=o.amount_minor AND pa.currency=o.currency
  AND pa.provider_reference=v.external_transaction_id AND pa.provider_evidence_ref=v.provider_evidence_ref
 JOIN payment_routing_decisions route ON route.id=pa.routing_decision_id
  AND route.selected_rail_code='APGIC_PAYMENT_PROVIDER' AND route.selected_method_code='BANK_CARD'
 JOIN payment_provider_config_versions cfg ON cfg.id=route.provider_config_id
  AND cfg.provider_instance_id=v.provider_instance_id
 JOIN connector_instances ci ON ci.id=v.provider_instance_id AND ci.provider_kind='TBANK'
 JOIN payment_effects pe ON pe.id=v.payment_effect_id AND pe.attempt_id=pa.id
  AND pe.effect_kind='CAPTURED' AND pe.ledger_entry_id=v.ledger_entry_id
  AND pe.provider_evidence_ref=v.provider_evidence_ref
 JOIN payment_webhook_receipts receipt ON receipt.id=pe.receipt_id
  AND receipt.provider_instance_id=v.provider_instance_id AND receipt.signature_verified
  AND receipt.provider_event_id='tbank/captured/'||split_part(pa.provider_reference,'/',2)||'/'||split_part(pa.provider_reference,'/',3)
 JOIN ledger_entries le ON le.id=v.ledger_entry_id AND le.provider_evidence_ref=pe.provider_evidence_ref
  AND le.economic_event_ref='payment/'||pa.id::text AND le.amount_minor=o.amount_minor AND le.currency=o.currency
  AND le.credit_account_ref=o.payout_beneficiary_ref
 JOIN audit_records a ON a.action='payment.capture_committed' AND a.actor_id='provider/tbank'
  AND a.scope='order/'||o.id::text AND a.resource_ref='payment/'||pa.id::text
  AND a.reason='signed_webhook_and_bank_getstate_confirmed' AND a.policy_version='academy-tbank-capture-v1'
  AND a.new_state->>'order_id'=o.id::text AND a.new_state->>'attempt_id'=pa.id::text
 WHERE v.entitlement_kind='ONE_TIME' AND v.policy_snapshot_id IS NULL
 AND EXISTS(SELECT 1 FROM academy_courses course WHERE course.product_id=o.product_id AND o.offer_ref='academy/course/'||course.id::text)
 AND pa.provider_reference ~ '^tbank/[^/]+/[0-9]+$'
 AND v.provider_evidence_ref='tbank/confirmed/'||split_part(pa.provider_reference,'/',2)||'/'||split_part(pa.provider_reference,'/',3)
 AND NOT apgic_account_restricted(v.identity_id)
 AND NOT EXISTS(SELECT 1 FROM delete_account_requests d WHERE d.identity_id=v.identity_id AND d.state<>'REQUESTED')
 AND NOT EXISTS(SELECT 1 FROM refund_requests r WHERE r.order_id=o.id)
 AND NOT EXISTS(SELECT 1 FROM payment_effects reversal WHERE reversal.attempt_id=pa.id AND reversal.effect_kind='REFUNDED')
 AND NOT EXISTS(SELECT 1 FROM store_entitlements e WHERE e.verification_id=v.id)
`

// Read diagnosis shares the exact candidate predicate and refuses ambiguity or
// a conflicting original entitlement ID. This is eligibility, not a queued job.
const academyRecoveryCandidateValidSQL = `coalesce(a.new_state->>'entitlement_id','') ~ '^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$'
 AND NOT EXISTS(SELECT 1 FROM store_entitlements occupied WHERE occupied.id::text=lower(a.new_state->>'entitlement_id'))`

// restoreVerifiedAcademyEntitlementTx requires the original payment attempt
// lock (same lock acquired by refund admission). Do not ever overwrite an
// existing grant; in particular REVOKED and EXPIRED remain terminal.
func restoreVerifiedAcademyEntitlementTx(ctx context.Context, tx *sql.Tx, attemptID string) (string, bool, error) {
	var originalID, verificationID, buyerID, productID, lockedBuyerID string
	// Reuse the canonical account deletion/restriction lock. The attempt is
	// already locked by both callers; a try-lock avoids reversing a waiting
	// lock order with other account operations. A later worker cycle may retry.
	if err := tx.QueryRowContext(ctx, `SELECT o.direct_buyer_identity_id::text FROM payment_attempts pa JOIN orders o ON o.id=pa.order_id WHERE pa.id=$1::uuid AND o.booking_id IS NULL AND o.direct_buyer_identity_id IS NOT NULL`, attemptID).Scan(&lockedBuyerID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", false, nil
		}
		return "", false, err
	}
	var ownerLocked bool
	if err := tx.QueryRowContext(ctx, "SELECT pg_try_advisory_xact_lock(hashtextextended($1,7301))", lockedBuyerID).Scan(&ownerLocked); err != nil || !ownerLocked {
		return "", false, err
	}
	var verifiedAt time.Time
	var candidateValid bool
	// Require a uniquely matching immutable capture record; LIMIT 2 lets the
	// caller fail closed on ambiguous historical audit rather than guessing.
	rows, err := tx.QueryContext(ctx, `SELECT a.new_state->>'entitlement_id',v.id::text,v.identity_id::text,v.product_ref,v.verified_at,`+academyRecoveryCandidateValidSQL+` `+
		verifiedAcademyEntitlementRecovery+` AND pa.id=$1::uuid LIMIT 2`, attemptID)
	if err != nil {
		return "", false, err
	}
	if !rows.Next() {
		err = rows.Err()
		rows.Close()
		return "", false, err
	}
	if err = rows.Scan(&originalID, &verificationID, &buyerID, &productID, &verifiedAt, &candidateValid); err != nil {
		rows.Close()
		return "", false, err
	}
	ambiguous := rows.Next()
	err = rows.Err()
	rows.Close()
	if err != nil {
		return "", false, err
	}
	if ambiguous || !candidateValid || buyerID != lockedBuyerID || !academyMediaUUID(originalID) {
		return "", false, academy.ErrConflict
	}
	// Owner restriction/deletion and this repair now share the same identity
	// transaction lock; the evidence predicate was evaluated after acquiring it.
	result, err := tx.ExecContext(ctx, `INSERT INTO store_entitlements(id,identity_id,product_ref,kind,state,verification_id,activated_at,updated_at)
 VALUES($1::uuid,$2::uuid,$3,'ONE_TIME','ACTIVE',$4::uuid,$5,$5)
 ON CONFLICT(verification_id) DO NOTHING`, originalID, buyerID, productID, verificationID, verifiedAt)
	if err != nil {
		return "", false, err
	}
	n, err := result.RowsAffected()
	if err != nil || n != 1 {
		return "", false, err
	}
	auditID, err := academyID()
	if err != nil {
		return "", false, err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO audit_records(id,actor_id,action,scope,resource_ref,new_state,reason,policy_version,correlation_id)
 VALUES($1::uuid,'system:finance','academy.entitlement.restored',$2,$3,jsonb_build_object('entitlement_id',$4::text,'verification_id',$5::text),
 'original_verified_capture','academy-entitlement-recovery-v1',$3)`, auditID, "payment/"+attemptID, "entitlement/"+originalID, originalID, verificationID)
	if err != nil {
		return "", false, err
	}
	return originalID, true, nil
}

// RecoverAcademyEntitlements is bounded, restart-safe work in the existing
// financial recovery worker. It neither contacts the bank nor creates a new
// verification; the candidate query and restore both enforce the same proof.
func (c *Checker) RecoverAcademyEntitlements(parent context.Context, limit int) (int, error) {
	if c == nil || c.db == nil || parent == nil || limit < 1 || limit > 1000 {
		return 0, academy.ErrInvalid
	}
	ctx, cancel := context.WithTimeout(parent, 2*time.Minute)
	defer cancel()
	rows, err := c.db.QueryContext(ctx, `SELECT DISTINCT pa.id::text`+verifiedAcademyEntitlementRecovery+` ORDER BY pa.id::text LIMIT $1`, limit)
	if err != nil {
		return 0, err
	}
	var candidates []string
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			rows.Close()
			return 0, err
		}
		candidates = append(candidates, id)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return 0, err
	}
	count := 0
	var failures []error
	for _, attempt := range candidates {
		restored, e := c.recoverAcademyEntitlement(ctx, attempt)
		if e != nil {
			failures = append(failures, e)
		}
		if restored {
			count++
		}
		if ctx.Err() != nil {
			failures = append(failures, ctx.Err())
			break
		}
	}
	return count, errors.Join(failures...)
}

func (c *Checker) recoverAcademyEntitlement(ctx context.Context, attemptID string) (bool, error) {
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var locked string
	err = tx.QueryRowContext(ctx, `SELECT id::text FROM payment_attempts WHERE id=$1::uuid AND state='SUCCEEDED' FOR UPDATE SKIP LOCKED`, attemptID).Scan(&locked)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	_, restored, err := restoreVerifiedAcademyEntitlementTx(ctx, tx, locked)
	if err != nil {
		return false, fmt.Errorf("restore verified entitlement: %w", err)
	}
	if err = tx.Commit(); err != nil {
		return false, err
	}
	return restored, nil
}
