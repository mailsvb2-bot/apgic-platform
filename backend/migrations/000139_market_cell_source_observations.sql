-- Partial source evidence is not a complete scale-admission snapshot.
-- Store it in the existing evidence owner, with exact policy and scope.
ALTER TABLE market_cell_evidence ADD COLUMN source_scope jsonb;
ALTER TABLE market_cell_evidence ADD COLUMN source_kind text NOT NULL DEFAULT 'IMPORTED';
ALTER TABLE market_cell_evidence ADD CONSTRAINT market_cell_source_kind_check
 CHECK ((source_kind='IMPORTED' AND source_scope IS NULL) OR
        (source_kind='LIVE_PARTIAL_V1' AND source_scope IS NOT NULL AND jsonb_typeof(source_scope)='object'));
CREATE UNIQUE INDEX market_cell_live_partial_once
 ON market_cell_evidence(market_cell_id,policy_version,approval_ref,observed_at)
 WHERE source_kind='LIVE_PARTIAL_V1';
