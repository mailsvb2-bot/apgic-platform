-- New grants and revocations require the canonical admin audit record.
-- Revocation is terminal; historical provider evidence remains valid.
ALTER TABLE finance_provider_cost_permissions ADD COLUMN revocation_ref text;
CREATE FUNCTION finance_provider_cost_permission_guard() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE ref text; action text;
BEGIN
 IF TG_OP='DELETE' THEN RAISE EXCEPTION 'cost permission history cannot be deleted'; END IF;
 IF TG_OP='UPDATE' THEN
   IF OLD.revoked_at IS NOT NULL OR NEW.revoked_at IS NULL
      OR (to_jsonb(NEW)-'revoked_at'-'revocation_ref') IS DISTINCT FROM (to_jsonb(OLD)-'revoked_at'-'revocation_ref') THEN
      RAISE EXCEPTION 'cost permission may only be revoked once';
   END IF;
   ref:=NEW.revocation_ref; action:='REVOKE';
 ELSE
   IF NEW.revoked_at IS NOT NULL OR NEW.revocation_ref IS NOT NULL THEN RAISE EXCEPTION 'invalid initial cost permission'; END IF;
   ref:=NEW.approval_ref; action:='APPROVE';
 END IF;
 IF NOT EXISTS(SELECT 1 FROM audit_records a WHERE 'audit:'||a.id::text=ref
   AND a.action='platform.admin.finance.provider.cost.permission' AND a.scope='apgic/platform-admin'
   AND a.resource_ref='finance-provider-cost/'||NEW.provider_instance_id::text||'/'||NEW.settlement_instruction_id::text||'/'||NEW.category
   AND a.new_state->>'action'=action
   AND a.new_state->>'provider'=NEW.provider_instance_id::text
   AND a.new_state->>'settlement'=NEW.settlement_instruction_id::text
   AND a.new_state->>'category'=NEW.category) THEN
   RAISE EXCEPTION 'cost permission requires matching admin audit';
 END IF;
 RETURN NEW;
END; $$;
CREATE TRIGGER finance_provider_cost_permission_guard BEFORE INSERT OR UPDATE OR DELETE
 ON finance_provider_cost_permissions FOR EACH ROW EXECUTE FUNCTION finance_provider_cost_permission_guard();
