-- Authorize cost evidence per connector, settlement and category.
-- No default grants and no automatic authorization of payment providers.
CREATE TABLE finance_provider_cost_permissions (
  provider_instance_id uuid NOT NULL REFERENCES connector_instances(id),
  settlement_instruction_id uuid NOT NULL REFERENCES finance_settlement_instructions(id),
  category text NOT NULL CHECK (category IN ('MEDIA','MESSAGING','ACQUISITION','OTHER_DIRECT')),
  approval_ref text NOT NULL CHECK (btrim(approval_ref)<>''),
  approved_at timestamptz NOT NULL DEFAULT now(),
  revoked_at timestamptz CHECK (revoked_at>=approved_at),
  PRIMARY KEY(provider_instance_id,settlement_instruction_id,category)
);
REVOKE ALL ON finance_provider_cost_permissions FROM PUBLIC;

ALTER TABLE finance_provider_evidence ADD COLUMN cost_category text;
ALTER TABLE finance_provider_evidence DROP CONSTRAINT finance_provider_evidence_evidence_kind_check;
ALTER TABLE finance_provider_evidence ADD CONSTRAINT finance_provider_evidence_evidence_kind_check
 CHECK (evidence_kind IN ('SETTLEMENT_EXECUTED','PAYOUT_ELIGIBILITY','PAYOUT_EXECUTED','PAYOUT_FAILED',
 'STATEMENT_LINE','DISPUTE_CHARGEBACK','DISPUTE_REFUND','DISPUTE_REVERSAL','VARIABLE_COST'));
ALTER TABLE finance_provider_evidence ADD CONSTRAINT finance_provider_evidence_cost_shape
 CHECK ((evidence_kind='VARIABLE_COST' AND cost_category IS NOT NULL
 AND cost_category IN ('MEDIA','MESSAGING','ACQUISITION','OTHER_DIRECT')
 AND gross_amount_minor>0 AND provider_fee_minor=0 AND compliance_evidence_ref IS NULL
 AND occurred_at<=received_at) OR (evidence_kind<>'VARIABLE_COST' AND cost_category IS NULL));

-- A supplier cannot bill the same economic receipt twice under new event IDs.
CREATE UNIQUE INDEX finance_provider_cost_receipt_unique
 ON finance_provider_evidence(provider_instance_id,provider_reference)
 WHERE evidence_kind='VARIABLE_COST';

CREATE OR REPLACE FUNCTION apgic_finance_provider_evidence_guard()
RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
  instruction finance_settlement_instructions%ROWTYPE;
  instance uuid;
BEGIN
  SELECT * INTO instruction FROM finance_settlement_instructions WHERE id=NEW.settlement_instruction_id;
  IF NEW.currency IS DISTINCT FROM instruction.currency THEN
    RAISE EXCEPTION 'finance evidence currency diverges from settlement';
  END IF;
  IF NEW.evidence_kind='VARIABLE_COST' THEN
    PERFORM 1 FROM finance_provider_cost_permissions p
      JOIN connector_instances c ON c.id=p.provider_instance_id
      WHERE p.provider_instance_id=NEW.provider_instance_id
      AND p.settlement_instruction_id=NEW.settlement_instruction_id
      AND p.category=NEW.cost_category AND p.approved_at<=NEW.occurred_at
      AND p.approved_at<=clock_timestamp() AND p.revoked_at IS NULL
      AND c.status='ACTIVE' FOR SHARE OF p,c;
    IF NOT FOUND THEN
      RAISE EXCEPTION 'variable cost provider permission required';
    END IF;
  ELSE
    SELECT provider_instance_id INTO instance
      FROM payment_provider_config_versions WHERE id=instruction.provider_config_id;
    IF instance IS DISTINCT FROM NEW.provider_instance_id THEN
      RAISE EXCEPTION 'finance evidence must come from original payment provider';
    END IF;
  END IF;
  RETURN NEW;
END;
$$;
