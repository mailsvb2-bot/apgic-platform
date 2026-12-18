-- Share payout confirmation admission across the API and direct database
-- ingestion. This migration does not rewrite append-only evidence.
CREATE FUNCTION apgic_finance_payout_confirmation_allowed(instruction_id uuid, gross_minor bigint)
RETURNS boolean LANGUAGE sql STABLE AS $$
  SELECT EXISTS (
    SELECT 1
      FROM finance_settlement_instructions i
      JOIN finance_payout_decisions d ON d.settlement_instruction_id = i.id
     WHERE i.id = instruction_id
       AND i.beneficiary_amount_minor = gross_minor
       AND d.decision = 'ALLOW'
  );
$$;

CREATE OR REPLACE FUNCTION apgic_finance_provider_evidence_guard()
RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
  instruction finance_settlement_instructions%ROWTYPE;
  instance uuid;
BEGIN
  SELECT * INTO instruction FROM finance_settlement_instructions WHERE id = NEW.settlement_instruction_id;
  SELECT provider_instance_id INTO instance
    FROM payment_provider_config_versions WHERE id = instruction.provider_config_id;
  IF instance IS DISTINCT FROM NEW.provider_instance_id THEN
    RAISE EXCEPTION 'finance evidence must come from original payment provider';
  END IF;
  IF NEW.currency <> instruction.currency THEN
    RAISE EXCEPTION 'finance evidence currency diverges from settlement';
  END IF;
  IF NEW.evidence_kind = 'PAYOUT_EXECUTED'
     AND NOT apgic_finance_payout_confirmation_allowed(NEW.settlement_instruction_id, NEW.gross_amount_minor) THEN
    RAISE check_violation USING MESSAGE = 'payout evidence requires an authorized payout of the exact beneficiary amount';
  END IF;
  RETURN NEW;
END;
$$;
