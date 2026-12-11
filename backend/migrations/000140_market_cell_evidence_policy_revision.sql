-- Existing partial observations without a recorded approval revision are
-- historical only. Never backfill approval provenance from today's policy.
ALTER TABLE market_cell_evidence ADD COLUMN source_approved_at timestamptz;
ALTER TABLE market_cell_evidence ADD COLUMN source_max_age_seconds integer;
ALTER TABLE market_cell_evidence ADD CONSTRAINT market_cell_source_revision_check
 CHECK ((source_approved_at IS NULL AND source_max_age_seconds IS NULL)
 OR (source_kind='LIVE_PARTIAL_V1' AND source_approved_at IS NOT NULL
 AND source_approved_at<=observed_at AND source_max_age_seconds IS NOT NULL
 AND source_max_age_seconds BETWEEN 1 AND 86400));

-- Approval contents cannot be silently edited in place. A new approved
-- revision must have a distinct version and approval reference.
CREATE FUNCTION apgic_market_cell_policy_revision_guard() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
 IF NEW.market_cell_id IS DISTINCT FROM OLD.market_cell_id THEN
  RAISE EXCEPTION 'market cell identity is immutable';
 END IF;
 IF ROW(NEW.source_scope,NEW.thresholds,NEW.max_age_seconds,NEW.approved_at,
        NEW.policy_version,NEW.approval_ref)
    IS DISTINCT FROM ROW(OLD.source_scope,OLD.thresholds,OLD.max_age_seconds,
        OLD.approved_at,OLD.policy_version,OLD.approval_ref)
 THEN
  IF NEW.policy_version=OLD.policy_version OR NEW.approval_ref=OLD.approval_ref
     OR NEW.approved_at<=OLD.approved_at OR NEW.revoked_at IS NOT NULL THEN
   RAISE EXCEPTION 'market cell policy revision requires a new approval';
  END IF;
 ELSIF OLD.revoked_at IS NOT NULL AND NEW.revoked_at IS DISTINCT FROM OLD.revoked_at THEN
  RAISE EXCEPTION 'market cell policy revocation is terminal for this revision';
 END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER market_cell_policy_revision_guard
 BEFORE UPDATE ON market_cell_production_policies
 FOR EACH ROW EXECUTE FUNCTION apgic_market_cell_policy_revision_guard();
