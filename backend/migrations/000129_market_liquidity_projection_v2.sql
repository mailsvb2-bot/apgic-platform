-- Existing snapshots retain their original semantics. New measurements
-- are additive and must not be interpreted as historic zeroes.
ALTER TABLE market_liquidity_observations DROP CONSTRAINT market_liquidity_observations_projection_version_check;
ALTER TABLE market_liquidity_observations ADD CONSTRAINT market_liquidity_observations_projection_version_check
 CHECK (projection_version IN ('market-liquidity-v1','market-liquidity-v2'));
