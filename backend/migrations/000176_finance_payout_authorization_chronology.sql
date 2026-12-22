-- A decision cannot authorize a payment before both pinned provider receipts arrived.
-- Keep legacy rows append-only; do not make a backdated ALLOW executable or visible as ready.
CREATE OR REPLACE FUNCTION apgic_finance_payout_decision_guard()
RETURNS trigger
LANGUAGE plpgsql
AS $$
DECLARE
  instruction finance_settlement_instructions%ROWTYPE;
  eligibility finance_provider_evidence%ROWTYPE;
  settled finance_provider_evidence%ROWTYPE;
BEGIN
  SELECT * INTO instruction FROM finance_settlement_instructions WHERE id = NEW.settlement_instruction_id;
  SELECT * INTO eligibility FROM finance_provider_evidence WHERE id = NEW.eligibility_evidence_id;
  IF eligibility.evidence_kind <> 'PAYOUT_ELIGIBILITY' OR
     eligibility.settlement_instruction_id <> NEW.settlement_instruction_id THEN
    RAISE EXCEPTION 'payout decision requires provider eligibility evidence of the same settlement';
  END IF;
  IF NEW.beneficiary_ref <> instruction.beneficiary_ref OR
     NEW.amount_minor <> instruction.beneficiary_amount_minor OR
     NEW.currency <> instruction.currency THEN
    RAISE EXCEPTION 'payout decision diverges from settlement allocation';
  END IF;
  IF NEW.decision = 'ALLOW' THEN
    SELECT * INTO settled FROM finance_provider_evidence WHERE id = NEW.settlement_evidence_id;
    IF settled.evidence_kind <> 'SETTLEMENT_EXECUTED' OR
       settled.settlement_instruction_id <> NEW.settlement_instruction_id THEN
      RAISE EXCEPTION 'payout requires provider settlement evidence';
    END IF;
    IF NEW.amount_minor > 0 AND (NEW.decided_at < eligibility.received_at OR
       NEW.decided_at < settled.received_at OR NEW.decided_at > clock_timestamp()) THEN
      RAISE check_violation USING CONSTRAINT = 'finance_payout_authorization_chronology',
        MESSAGE = 'payout authorization must follow both pinned receipts';
    END IF;
    IF eligibility.payout_eligible IS NOT TRUE OR eligibility.compliance_evidence_ref IS NULL THEN
      RAISE EXCEPTION 'payout requires provider-reported eligibility and compliance evidence';
    END IF;
    IF NOT EXISTS (
      SELECT 1 FROM finance_provider_execution_profiles
       WHERE id = instruction.provider_profile_id
         AND capabilities @> ARRAY['PAYOUT_EXECUTION']::text[]
    ) THEN
      RAISE EXCEPTION 'payout provider lacks payout execution capability';
    END IF;
  END IF;
  RETURN NEW;
END;
$$;

CREATE OR REPLACE VIEW finance_verified_payout_authorizations AS
SELECT d.id,d.settlement_instruction_id,d.decided_at
FROM finance_payout_decisions d
JOIN finance_verified_settlement_evidence s ON s.id=d.settlement_evidence_id
  AND s.settlement_instruction_id=d.settlement_instruction_id
JOIN finance_verified_payout_eligibility e ON e.id=d.eligibility_evidence_id
  AND e.settlement_instruction_id=d.settlement_instruction_id
WHERE d.decision='ALLOW' AND d.amount_minor>0
  AND e.payout_eligible IS TRUE AND e.compliance_evidence_ref IS NOT NULL
  AND s.received_at<=d.decided_at AND e.received_at<=d.decided_at
  AND d.decided_at<=clock_timestamp();
REVOKE ALL ON finance_verified_payout_authorizations FROM PUBLIC;
