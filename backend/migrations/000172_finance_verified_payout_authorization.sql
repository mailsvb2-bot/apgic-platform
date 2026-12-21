-- An old ALLOW is still historical evidence, but an authorization is
-- usable only when its own pinned settlement is verified. A later receipt
-- for the same order cannot retroactively authorize that payout.
CREATE VIEW finance_verified_payout_authorizations AS
SELECT d.id,d.settlement_instruction_id,d.decided_at
FROM finance_payout_decisions d
JOIN finance_verified_settlement_evidence s ON s.id=d.settlement_evidence_id
  AND s.settlement_instruction_id=d.settlement_instruction_id
WHERE d.decision='ALLOW';
REVOKE ALL ON finance_verified_payout_authorizations FROM PUBLIC;

CREATE OR REPLACE FUNCTION apgic_finance_payout_confirmation_allowed(instruction_id uuid, gross_minor bigint)
RETURNS boolean LANGUAGE sql STABLE AS $$
  SELECT EXISTS (
    SELECT 1
      FROM finance_settlement_instructions i
      JOIN finance_verified_payout_authorizations d ON d.settlement_instruction_id=i.id
     WHERE i.id=instruction_id AND i.beneficiary_amount_minor=gross_minor
  );
$$;

CREATE OR REPLACE VIEW finance_authorized_payout_evidence AS
SELECT e.id,e.settlement_instruction_id,e.occurred_at,e.received_at
FROM finance_provider_evidence e
JOIN finance_settlement_instructions s ON s.id=e.settlement_instruction_id
JOIN payment_provider_config_versions p ON p.id=s.provider_config_id
JOIN finance_verified_payout_authorizations d ON d.settlement_instruction_id=s.id
WHERE e.evidence_kind='PAYOUT_EXECUTED'
  AND e.provider_instance_id=p.provider_instance_id AND e.currency=s.currency
  AND e.gross_amount_minor=s.beneficiary_amount_minor
  AND d.decided_at<=e.occurred_at AND e.occurred_at<=e.received_at;
REVOKE ALL ON finance_authorized_payout_evidence FROM PUBLIC;
