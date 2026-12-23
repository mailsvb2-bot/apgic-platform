-- Only evidence for the original captured allocation may prove settlement.
-- Keep earlier invalid records for audit; never elevate them to proof.
CREATE VIEW finance_verified_settlement_evidence AS
SELECT e.id,e.settlement_instruction_id,e.occurred_at,e.received_at
FROM finance_provider_evidence e
JOIN finance_settlement_instructions s ON s.id=e.settlement_instruction_id
JOIN payment_provider_config_versions p ON p.id=s.provider_config_id
WHERE e.evidence_kind='SETTLEMENT_EXECUTED'
  AND e.provider_instance_id=p.provider_instance_id AND e.currency=s.currency
  AND e.gross_amount_minor=s.total_amount_minor AND e.occurred_at<=e.received_at;
REVOKE ALL ON finance_verified_settlement_evidence FROM PUBLIC;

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
  IF NEW.evidence_kind = 'PAYOUT_EXECUTED'
     AND NOT apgic_finance_payout_confirmation_allowed(NEW.settlement_instruction_id, NEW.gross_amount_minor) THEN
    RAISE check_violation USING MESSAGE = 'payout evidence requires an authorized payout of the exact beneficiary amount';
  END IF;
  IF NEW.evidence_kind='SETTLEMENT_EXECUTED'
     AND (NEW.gross_amount_minor IS DISTINCT FROM instruction.total_amount_minor OR NEW.occurred_at>NEW.received_at) THEN
    RAISE check_violation USING MESSAGE = 'settlement evidence requires the exact gross amount and a valid receipt chronology';
  END IF;
  RETURN NEW;
END;
$$;

CREATE OR REPLACE VIEW finance_current_settlement_reconciliation AS
SELECT s.id AS settlement_id,s.order_id,s.currency,s.created_at,
       s.platform_fee_minor,s.total_amount_minor,
       r.id AS reconciliation_id,r.outcome,r.provider_fee_minor,r.decided_at
FROM finance_settlement_instructions s
LEFT JOIN LATERAL (
  SELECT x.id,x.outcome,x.provider_fee_minor,x.decided_at,
         x.settlement_evidence_id,x.payout_evidence_id,x.statement_evidence_id
  FROM finance_reconciliation_results x
  JOIN finance_authorized_payout_evidence e
    ON e.id=x.payout_evidence_id AND e.settlement_instruction_id=s.id
  WHERE x.settlement_instruction_id=s.id AND x.currency=s.currency
  ORDER BY x.decided_at DESC,x.id DESC LIMIT 1
  -- Check freshness after selecting the current result. An older match
  -- must not reappear when a newer result no longer covers the input set.
) r ON r.statement_evidence_id=(
  SELECT e.id FROM finance_provider_evidence e
  WHERE e.settlement_instruction_id=s.id AND e.evidence_kind='STATEMENT_LINE'
  ORDER BY e.occurred_at DESC,e.received_at DESC,e.id DESC LIMIT 1
) AND r.settlement_evidence_id=(
  SELECT e.id FROM finance_verified_settlement_evidence e
  WHERE e.settlement_instruction_id=s.id
  ORDER BY e.occurred_at DESC,e.received_at DESC,e.id DESC LIMIT 1
) AND r.payout_evidence_id=(
  SELECT e.id FROM finance_authorized_payout_evidence e
  WHERE e.settlement_instruction_id=s.id
  ORDER BY e.occurred_at DESC,e.received_at DESC,e.id DESC LIMIT 1
);
REVOKE ALL ON finance_current_settlement_reconciliation FROM PUBLIC;

