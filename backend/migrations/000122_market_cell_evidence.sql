-- Exact-cell evidence is distinct from topic diagnostics. The table has no
-- public writer and no synthetic seed. Evidence is immutable and bound to the
-- exact policy revision, including its approval and threshold contents.
CREATE TABLE market_cell_evidence (
  id uuid PRIMARY KEY,
  market_cell_id text NOT NULL REFERENCES market_cell_production_policies(market_cell_id),
  policy_version text NOT NULL,
  approval_ref text NOT NULL,
  policy_thresholds jsonb NOT NULL CHECK (jsonb_typeof(policy_thresholds)='object'),
  observed_at timestamptz NOT NULL,
  recorded_at timestamptz NOT NULL DEFAULT now(),
  metrics jsonb NOT NULL CHECK (jsonb_typeof(metrics)='object'),
  metric_refs jsonb NOT NULL CHECK (jsonb_typeof(metric_refs)='object'),
  evidence_refs text[] NOT NULL CHECK (cardinality(evidence_refs)>0),
  CHECK (observed_at<=recorded_at)
);
CREATE INDEX market_cell_evidence_latest_idx
  ON market_cell_evidence(market_cell_id,policy_version,observed_at DESC,id);
CREATE TRIGGER market_cell_evidence_append_only
BEFORE UPDATE OR DELETE ON market_cell_evidence
FOR EACH ROW EXECUTE FUNCTION apgic_reject_mutation();
REVOKE ALL ON market_cell_evidence FROM PUBLIC;
