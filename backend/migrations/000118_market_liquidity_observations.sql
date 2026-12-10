-- Aggregate diagnostic evidence, not a source of booking or qualification truth.
-- One immutable observation per UTC hour and scope; no client or actor identifiers.
CREATE TABLE market_liquidity_observations (
  bucket_hour timestamptz NOT NULL,
  scope text NOT NULL CHECK (scope = 'RU_ONLINE_ADULT_TOPIC'),
  observed_at timestamptz NOT NULL,
  projection_version text NOT NULL CHECK (projection_version = 'market-liquidity-v1'),
  snapshot jsonb NOT NULL CHECK (jsonb_typeof(snapshot) = 'object'
    AND snapshot->>'scope' = scope
    AND jsonb_typeof(snapshot->'items') = 'array'),
  PRIMARY KEY (scope, bucket_hour),
  CHECK (observed_at >= bucket_hour AND observed_at < bucket_hour + interval '1 hour')
);
REVOKE ALL ON market_liquidity_observations FROM PUBLIC;
