package runtimepostgres

import (
	"context"
	"database/sql"
	"errors"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/finance"
)

func (c *Checker) FinanceStoreSubscriptionReadback(ctx context.Context, actor, grant, sessionRef, auditID, entitlement string) (finance.StoreSubscriptionReadback, error) {
	var out finance.StoreSubscriptionReadback
	if c == nil || c.db == nil || ctx == nil || !financeUUIDPattern.MatchString(actor) || !financeUUIDPattern.MatchString(grant) || !financeUUIDPattern.MatchString(auditID) {
		return out, finance.ErrOperatorNotGranted
	}
	if !financeUUIDPattern.MatchString(entitlement) {
		return out, finance.ErrResolutionInvalid
	}
	ctx, cancel := context.WithTimeout(ctx, financeTimeout)
	defer cancel()
	tx, err := c.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	if err = financeReadbackAuthorizationTx(ctx, tx, actor, grant, sessionRef, auditID, "store-subscription/"+entitlement, finance.StoreSubscriptionReadbackAction); err != nil {
		return out, err
	}
	out.OperatorIdentityID = actor
	out.RenewalEvidence = "NOT_CONFIGURED"
	err = tx.QueryRowContext(ctx, `
 SELECT e.id::text,o.id::text,r.selected_method_code,transaction_timestamp(),
 CASE WHEN original.proven THEN 'SIGNED_ORIGINAL_CAPTURE' ELSE 'NOT_PROVEN' END,
 CASE WHEN original.proven THEN o.amount_minor END,CASE WHEN original.proven THEN o.currency END,CASE WHEN original.proven THEN v.verified_at END,
 apgic_store_subscription_access_status(e.id),
 (apgic_account_restricted(e.identity_id) OR EXISTS(SELECT 1 FROM delete_account_requests d WHERE d.identity_id=e.identity_id AND d.state<>'REQUESTED')),
 CASE WHEN apgic_store_subscription_access_status(e.id) IN ('UNVERIFIED','REVIEW_REQUIRED') THEN 'REVIEW_REQUIRED'
 WHEN p.last_event_id IS NULL THEN 'NO_PROJECTION'
 WHEN current_signed.found THEN 'SIGNED_NONFINANCIAL_OBSERVATION' ELSE 'LEGACY_LOCAL_RECORD' END,
 ev.event_type,ev.occurred_at,p.last_provider_sequence::text,
 coalesce(pos.last_applied_sequence,0)::text,(coalesce(pos.last_applied_sequence,0)::numeric+1)::text,
 signed_count.total,stale_count.total,deferred_count.total
 FROM store_entitlements e JOIN store_transaction_verifications v ON v.id=e.verification_id AND v.identity_id=e.identity_id AND v.product_ref=e.product_ref AND v.entitlement_kind=e.kind
 JOIN orders o ON o.id=v.order_id
 JOIN payment_attempts pa ON pa.id=v.payment_attempt_id AND pa.order_id=o.id
 JOIN payment_routing_decisions r ON r.id=pa.routing_decision_id AND r.order_id=o.id
 JOIN payment_provider_config_versions cfg ON cfg.id=r.provider_config_id AND cfg.provider_instance_id=v.provider_instance_id
 LEFT JOIN payment_effects pe ON pe.id=v.payment_effect_id AND pe.attempt_id=pa.id AND pe.effect_kind='CAPTURED' AND pe.ledger_entry_id=v.ledger_entry_id
 LEFT JOIN payment_webhook_receipts w ON w.id=pe.receipt_id AND w.provider_instance_id=cfg.provider_instance_id
 LEFT JOIN ledger_entries le ON le.id=pe.ledger_entry_id
 LEFT JOIN bookings b ON b.id=o.booking_id AND b.client_identity_id=e.identity_id
 LEFT JOIN store_subscription_projections p ON p.entitlement_id=e.id AND p.identity_id=e.identity_id AND p.provider_instance_id=v.provider_instance_id
 AND (SELECT count(*) FROM store_subscription_projections one_p WHERE one_p.entitlement_id=e.id)=1
 LEFT JOIN store_subscription_lifecycle_events ev ON ev.id=p.last_event_id AND ev.entitlement_id=e.id AND ev.identity_id=e.identity_id AND ev.provider_instance_id=v.provider_instance_id
 LEFT JOIN connector_stream_positions pos ON pos.connector_instance_id=v.provider_instance_id AND pos.stream_id='store-subscription/'||e.id::text
 CROSS JOIN LATERAL(SELECT coalesce(pa.state='SUCCEEDED' AND pa.amount_minor=o.amount_minor AND pa.currency=o.currency
 AND w.signature_verified AND le.amount_minor=o.amount_minor AND le.currency=o.currency
 AND le.provider_evidence_ref=pe.provider_evidence_ref AND b.id IS NOT NULL,false) proven) original
 CROSS JOIN LATERAL(SELECT count(*) total FROM (SELECT `+storeSubscriptionObservationColumns+storeSubscriptionObservationJoins+`) signed_rows) signed_count
 CROSS JOIN LATERAL(SELECT EXISTS(SELECT 1 FROM (SELECT `+storeSubscriptionObservationColumns+storeSubscriptionObservationJoins+`) signed_rows WHERE signed_rows.is_current) found) current_signed
 CROSS JOIN LATERAL(SELECT count(*) total FROM store_subscription_lifecycle_events stale
 JOIN connector_delivery_receipts sr ON sr.connector_instance_id=stale.provider_instance_id AND sr.external_event_id=stale.provider_event_id
 AND sr.stream_id='store-subscription/'||e.id::text AND sr.state='APPLIED'
 AND sr.payload->>'entitlement_id'=e.id::text AND sr.payload->>'original_transaction_id'=v.external_transaction_id
 AND sr.payload->>'external_transaction_id'=stale.external_transaction_id AND sr.payload->>'subscription_ref'=stale.subscription_ref
 AND sr.payload->>'provider_sequence'=stale.provider_sequence::text AND sr.payload->>'event_type'=stale.event_type
 AND sr.payload->>'provider_evidence_ref'=stale.provider_evidence_ref
 WHERE stale.entitlement_id=e.id AND stale.identity_id=e.identity_id AND stale.provider_instance_id=v.provider_instance_id
 AND stale.subscription_ref=p.subscription_ref AND stale.provider_sequence<=p.last_provider_sequence
 AND stale.event_type IN ('GRACE_STARTED','HOLD_STARTED','EXPIRED','REVOCATION') AND stale.ledger_entry_id IS NULL AND stale.currency IS NULL AND stale.amount_minor IS NULL
 AND NOT EXISTS(SELECT 1 FROM store_lifecycle_effects effect WHERE effect.lifecycle_event_id=stale.id)) stale_count
 CROSS JOIN LATERAL(SELECT count(*) total FROM connector_delivery_receipts dr
 WHERE dr.connector_instance_id=v.provider_instance_id AND dr.stream_id='store-subscription/'||e.id::text AND dr.state='DEFERRED') deferred_count
 WHERE e.id=$1::uuid AND e.kind='SUBSCRIPTION' AND r.selected_rail_code='STORE_BILLING' AND r.selected_method_code IN ('APPLE_IAP','GOOGLE_PLAY_BILLING')`, entitlement).Scan(
		&out.EntitlementID, &out.OriginalOrderID, &out.StoreMethod, &out.ObservedAt, &out.OriginalCaptureProof, &out.OriginalCapturedMinor, &out.OriginalCurrency, &out.OriginalVerifiedAt, &out.EffectiveAccessState, &out.SubjectRestricted, &out.LatestEvidence, &out.LatestEventType, &out.LatestEventAt, &out.LastDomainSequence, &out.LastTransportSequence, &out.NextExpectedTransportSequence, &out.SignedAppliedObservations, &out.SignedStaleObservations, &out.DeferredReceipts)
	if errors.Is(err, sql.ErrNoRows) {
		return out, finance.ErrStoreSubscriptionNotFound
	}
	if err != nil {
		return out, err
	}
	if err = tx.Commit(); err != nil {
		return out, err
	}
	return out, nil
}
