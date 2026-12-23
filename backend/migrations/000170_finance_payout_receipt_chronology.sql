-- A receipt cannot prove a payout that occurs after the receipt arrived.
-- Preserve old append-only rows but exclude them from payout and reconciliation.
ALTER TABLE finance_provider_evidence ADD CONSTRAINT finance_payout_receipt_chronology
  CHECK (evidence_kind <> 'PAYOUT_EXECUTED' OR occurred_at <= received_at) NOT VALID;

CREATE OR REPLACE VIEW finance_authorized_payout_evidence AS
SELECT e.id,e.settlement_instruction_id,e.occurred_at,e.received_at
FROM finance_provider_evidence e
JOIN finance_settlement_instructions s ON s.id=e.settlement_instruction_id
JOIN payment_provider_config_versions p ON p.id=s.provider_config_id
JOIN finance_payout_decisions d ON d.settlement_instruction_id=s.id AND d.decision='ALLOW'
WHERE e.evidence_kind='PAYOUT_EXECUTED'
  AND e.provider_instance_id=p.provider_instance_id AND e.currency=s.currency
  AND e.gross_amount_minor=s.beneficiary_amount_minor
  AND d.decided_at<=e.occurred_at AND e.occurred_at<=e.received_at;
REVOKE ALL ON finance_authorized_payout_evidence FROM PUBLIC;
