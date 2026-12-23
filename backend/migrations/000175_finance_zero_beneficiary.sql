-- A captured order can settle to a zero beneficiary share without creating
-- any provider payout. Keep any historical rows, but never promote a zero
-- outgoing amount to payment proof.
ALTER TABLE finance_payout_decisions DROP CONSTRAINT finance_payout_decisions_reason_code_check;
ALTER TABLE finance_payout_decisions ADD CONSTRAINT finance_payout_decisions_reason_code_check CHECK (reason_code IN (
 'PAYOUT_INSTRUCTION_READY','PAYOUT_PROVIDER_ELIGIBILITY_NOT_CONFIRMED','PAYOUT_SETTLEMENT_EVIDENCE_MISSING',
 'PAYOUT_PROVIDER_CAPABILITY_MISSING','PAYOUT_REFUND_BLOCKED','PAYOUT_ZERO_BENEFICIARY'));
ALTER TABLE finance_payout_decisions ADD CONSTRAINT finance_payout_positive_authorization
 CHECK (decision <> 'ALLOW' OR amount_minor > 0) NOT VALID;

CREATE OR REPLACE VIEW finance_verified_payout_authorizations AS
SELECT d.id,d.settlement_instruction_id,d.decided_at
FROM finance_payout_decisions d
JOIN finance_verified_settlement_evidence s ON s.id=d.settlement_evidence_id
  AND s.settlement_instruction_id=d.settlement_instruction_id
JOIN finance_verified_payout_eligibility e ON e.id=d.eligibility_evidence_id
  AND e.settlement_instruction_id=d.settlement_instruction_id
WHERE d.decision='ALLOW' AND d.amount_minor>0
  AND e.payout_eligible IS TRUE AND e.compliance_evidence_ref IS NOT NULL;
REVOKE ALL ON finance_verified_payout_authorizations FROM PUBLIC;
