-- Production approvals are distinct from CI fixture thresholds.
-- No seed policies, automatic approvals, or public write endpoint.
CREATE TABLE market_cell_production_policies (
  market_cell_id text PRIMARY KEY CHECK (btrim(market_cell_id) <> ''),
  policy_version text NOT NULL CHECK (btrim(policy_version) <> '' AND policy_version <> 'CONFIG_REQUIRED'),
  approval_ref text NOT NULL CHECK (btrim(approval_ref) <> ''),
  approved_at timestamptz NOT NULL,
  revoked_at timestamptz CHECK (revoked_at >= approved_at),
  max_age_seconds integer NOT NULL CHECK (max_age_seconds BETWEEN 1 AND 86400),
  thresholds jsonb NOT NULL CHECK (jsonb_typeof(thresholds) = 'object')
);
REVOKE ALL ON market_cell_production_policies FROM PUBLIC;
