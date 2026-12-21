-- A receipt cannot prove eligibility from a later instant. Retain historic
-- rows, but never let them outrank a genuine eligible or ineligible notice.
ALTER TABLE finance_provider_evidence ADD CONSTRAINT finance_eligibility_receipt_chronology
  CHECK (evidence_kind <> 'PAYOUT_ELIGIBILITY' OR occurred_at <= received_at) NOT VALID;

CREATE VIEW finance_verified_payout_eligibility AS
SELECT e.id,e.settlement_instruction_id,e.payout_eligible,e.compliance_evidence_ref,e.occurred_at,e.received_at
FROM finance_provider_evidence e
JOIN finance_settlement_instructions s ON s.id=e.settlement_instruction_id
JOIN payment_provider_config_versions p ON p.id=s.provider_config_id
WHERE e.evidence_kind='PAYOUT_ELIGIBILITY' AND e.provider_instance_id=p.provider_instance_id
  AND e.currency=s.currency AND e.occurred_at<=e.received_at;
REVOKE ALL ON finance_verified_payout_eligibility FROM PUBLIC;

CREATE OR REPLACE VIEW finance_verified_payout_authorizations AS
SELECT d.id,d.settlement_instruction_id,d.decided_at
FROM finance_payout_decisions d
JOIN finance_verified_settlement_evidence s ON s.id=d.settlement_evidence_id
  AND s.settlement_instruction_id=d.settlement_instruction_id
JOIN finance_verified_payout_eligibility e ON e.id=d.eligibility_evidence_id
  AND e.settlement_instruction_id=d.settlement_instruction_id
WHERE d.decision='ALLOW' AND e.payout_eligible IS TRUE AND e.compliance_evidence_ref IS NOT NULL;
REVOKE ALL ON finance_verified_payout_authorizations FROM PUBLIC;
