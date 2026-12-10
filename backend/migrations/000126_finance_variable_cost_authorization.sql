-- Extend the existing grant owner, never inherit cost permission from the
-- discrepancy-resolution grant. Both are required by the operator workflow.
ALTER TABLE finance_operator_grants DROP CONSTRAINT finance_operator_grants_capability_check;
ALTER TABLE finance_operator_grants ADD CONSTRAINT finance_operator_grants_capability_check
  CHECK (capability IN ('FINANCE_DISCREPANCY_RESOLVE','FINANCE_VARIABLE_COST_ATTRIBUTE'));

CREATE OR REPLACE FUNCTION finance_variable_cost_attribution_guard() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
 IF NOT EXISTS (
   SELECT 1 FROM ledger_entries l JOIN orders o ON o.id=NEW.order_id
   JOIN audit_records a ON a.id=NEW.audit_id
   JOIN finance_operator_grants g ON g.id::text=a.new_state->>'grant_id'
   JOIN audit_records auth ON auth.id::text=a.new_state->>'authorization_audit'
   WHERE l.id=NEW.ledger_entry_id AND l.currency=o.currency
     AND l.debit_account_ref='platform/variable-cost/'||lower(NEW.category)
     AND starts_with(l.economic_event_ref,'order/'||o.id::text||'/variable-cost/')
     AND length(l.economic_event_ref)>length('order/'||o.id::text||'/variable-cost/')
     AND btrim(l.provider_evidence_ref)<>''
     AND l.occurred_at<=NEW.recorded_at
     AND a.action='finance.variable_cost.attribute'
     AND a.scope='apgic/finance-operations'
     AND a.resource_ref='ledger/'||l.id::text
     AND a.new_state->>'order_id'=o.id::text
     AND a.new_state->>'category'=NEW.category
     AND g.identity_id::text=a.actor_id
     AND g.capability='FINANCE_VARIABLE_COST_ATTRIBUTE'
     AND g.granted_at<=NEW.recorded_at
     AND NOT EXISTS(SELECT 1 FROM finance_operator_grant_revocations rev WHERE rev.grant_id=g.id AND rev.revoked_at<=NEW.recorded_at)
     AND EXISTS(SELECT 1 FROM finance_operator_grants base WHERE base.identity_id=g.identity_id
       AND base.capability='FINANCE_DISCREPANCY_RESOLVE' AND base.granted_at<=NEW.recorded_at
       AND NOT EXISTS(SELECT 1 FROM finance_operator_grant_revocations rev WHERE rev.grant_id=base.id AND rev.revoked_at<=NEW.recorded_at))
     AND auth.actor_id=a.actor_id AND auth.action='authorization.decision'
     AND auth.scope=a.scope AND auth.resource_ref='tenant/apgic/finance-operations/resource/ledger/'||l.id::text
     AND auth.new_state->>'decision'='ALLOW' AND auth.new_state->>'action'=a.action
     AND auth.new_state->>'risk'='HIGH_RISK'
     AND auth.occurred_at<=NEW.recorded_at AND auth.occurred_at>=NEW.recorded_at-interval '1 minute'
 ) THEN
   RAISE EXCEPTION 'variable cost requires matching expense ledger and explicit finance authorization';
 END IF;
 RETURN NEW;
END;
$$;
