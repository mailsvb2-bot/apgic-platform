package runtimepostgres

// One read-only direct-bank evidence projection for both owner history and
// buyer status. A provider state, webhook digest or Init alone is not capture,
// refund or fiscal receipt proof. No provider payload leaves PostgreSQL.
const academyDirectAttemptJoin = `
 JOIN LATERAL (SELECT attempt.*,cfg.id routed_config_id,cfg.provider_instance_id routed_provider_id FROM payment_attempts attempt
 JOIN payment_routing_decisions r ON r.id=attempt.routing_decision_id
 JOIN payment_provider_config_versions cfg ON cfg.id=r.provider_config_id
 JOIN connector_instances ci ON ci.id=cfg.provider_instance_id
 WHERE attempt.order_id=o.id AND ci.provider_kind='TBANK'
 AND r.selected_rail_code='APGIC_PAYMENT_PROVIDER' AND r.selected_method_code='BANK_CARD'
 ORDER BY attempt.created_at DESC,attempt.id DESC LIMIT 1) pa ON true`

const academyDirectCaptureJoin = `
 LEFT JOIN LATERAL (SELECT sv.id verification_id,le.amount_minor,pe.occurred_at FROM store_transaction_verifications sv
 JOIN payment_effects pe ON pe.id=sv.payment_effect_id AND pe.effect_kind='CAPTURED' AND pe.attempt_id=pa.id AND pe.ledger_entry_id=sv.ledger_entry_id
 JOIN ledger_entries le ON le.id=sv.ledger_entry_id AND le.provider_evidence_ref=pe.provider_evidence_ref
 JOIN payment_webhook_receipts w ON w.id=pe.receipt_id AND w.signature_verified AND w.provider_instance_id=pa.routed_provider_id
 WHERE sv.payment_attempt_id=pa.id AND sv.order_id=o.id AND sv.identity_id=o.direct_buyer_identity_id
 AND sv.product_ref=o.product_id::text AND sv.entitlement_kind='ONE_TIME' AND sv.provider_instance_id=pa.routed_provider_id
 AND sv.provider_evidence_ref=pe.provider_evidence_ref
 AND pa.state='SUCCEEDED' AND pa.amount_minor=o.amount_minor AND pa.currency=o.currency
 AND le.amount_minor=o.amount_minor AND le.currency=o.currency AND le.economic_event_ref='payment/'||pa.id::text) capture ON true`

const academyDirectRefundJoin = `
 LEFT JOIN LATERAL (SELECT rr.* FROM refund_requests rr
 WHERE rr.order_id=o.id AND rr.original_payment_attempt_id=pa.id AND rr.booking_id IS NULL
 ORDER BY rr.created_at DESC,rr.id DESC LIMIT 1) refund ON true
 LEFT JOIN LATERAL (SELECT le.amount_minor,re.occurred_at FROM refund_effects re
 JOIN ledger_entries le ON le.id=re.ledger_entry_id AND le.provider_evidence_ref=re.provider_evidence_ref
 JOIN payment_webhook_receipts w ON w.id=re.receipt_id AND w.signature_verified AND w.provider_instance_id=pa.routed_provider_id
 WHERE re.refund_request_id=refund.id AND refund.state='SUCCEEDED' AND capture.verification_id IS NOT NULL
 AND refund.original_provider_config_id=pa.routed_config_id AND refund.provider_evidence_ref=re.provider_evidence_ref
 AND refund.amount_minor=o.amount_minor AND refund.currency=o.currency AND le.amount_minor=refund.amount_minor
 AND le.currency=refund.currency AND le.economic_event_ref='refund/'||refund.id::text) reversal ON true`
