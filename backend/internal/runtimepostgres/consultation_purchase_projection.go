package runtimepostgres

// Shared with the signed booking/order detail, not another payment owner.
// Requires exact routed, signed capture and immutable canonical economics.
const liveConsultationCapturedSQL = `pa.state='SUCCEEDED'
 AND pa.amount_minor=o.amount_minor AND pa.currency=o.currency
 AND EXISTS(SELECT 1 FROM payment_effects e
 JOIN payment_webhook_receipts w ON w.id=e.receipt_id AND w.signature_verified
 JOIN ledger_entries l ON l.id=e.ledger_entry_id AND l.economic_event_ref=o.id::text
  AND l.amount_minor=o.amount_minor AND l.currency=o.currency
  AND l.provider_evidence_ref=e.provider_evidence_ref
 JOIN payment_routing_decisions routed ON routed.id=pa.routing_decision_id
 JOIN payment_provider_config_versions config ON config.id=routed.provider_config_id
  AND config.provider_instance_id=w.provider_instance_id
 WHERE e.attempt_id=pa.id AND e.effect_kind='CAPTURED')`

// A successful refund state alone does not establish that money was returned.
// Only a linked signed effect, exact ledger and original provider are evidence.
const liveConsultationRefundVerifiedSQL = `refund.state='SUCCEEDED' AND EXISTS(
 SELECT 1 FROM refund_effects re
 JOIN payment_webhook_receipts w ON w.id=re.receipt_id AND w.signature_verified
 JOIN payment_provider_config_versions cfg ON cfg.id=refund.original_provider_config_id
  AND cfg.provider_instance_id=w.provider_instance_id
 JOIN ledger_entries le ON le.id=re.ledger_entry_id AND le.amount_minor=refund.amount_minor
  AND le.currency=refund.currency AND le.provider_evidence_ref=re.provider_evidence_ref
 WHERE re.refund_request_id=refund.id AND refund.provider_evidence_ref=re.provider_evidence_ref
  AND refund.currency=o.currency AND refund.amount_minor<=o.amount_minor
  AND refund.original_payment_attempt_id=pa.id)`
