-- Preserve the audited cost-provider branch introduced by 000130 while
-- retaining the 000165 payout check on the canonical evidence trigger.
-- This migration does not rewrite existing provider evidence.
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
  RETURN NEW;
END;
$$;

-- Keep the audited approval/revocation check; avoid ambiguity with
-- audit_records.action when PostgreSQL resolves the trigger query.
CREATE OR REPLACE FUNCTION finance_provider_cost_permission_guard() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE ref text; expected_action text;
BEGIN
 IF TG_OP='DELETE' THEN RAISE EXCEPTION 'cost permission history cannot be deleted'; END IF;
 IF TG_OP='UPDATE' THEN
   IF OLD.revoked_at IS NOT NULL OR NEW.revoked_at IS NULL
      OR (to_jsonb(NEW)-'revoked_at'-'revocation_ref') IS DISTINCT FROM (to_jsonb(OLD)-'revoked_at'-'revocation_ref') THEN
      RAISE EXCEPTION 'cost permission may only be revoked once';
   END IF;
   ref:=NEW.revocation_ref; expected_action:='REVOKE';
 ELSE
   IF NEW.revoked_at IS NOT NULL OR NEW.revocation_ref IS NOT NULL THEN RAISE EXCEPTION 'invalid initial cost permission'; END IF;
   ref:=NEW.approval_ref; expected_action:='APPROVE';
 END IF;
 IF NOT EXISTS(SELECT 1 FROM audit_records a WHERE 'audit:'||a.id::text=ref
   AND a.action='platform.admin.finance.provider.cost.permission' AND a.scope='apgic/platform-admin'
   AND a.resource_ref='finance-provider-cost/'||NEW.provider_instance_id::text||'/'||NEW.settlement_instruction_id::text||'/'||NEW.category
   AND a.new_state->>'action'=expected_action
   AND a.new_state->>'provider'=NEW.provider_instance_id::text
   AND a.new_state->>'settlement'=NEW.settlement_instruction_id::text
   AND a.new_state->>'category'=NEW.category) THEN
   RAISE EXCEPTION 'cost permission requires matching admin audit';
 END IF;
 RETURN NEW;
END; $$;
