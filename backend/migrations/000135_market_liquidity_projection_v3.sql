-- New snapshots include the finance owner's attested contribution.
-- Historical observations retain their original semantics.
ALTER TABLE market_liquidity_observations DROP CONSTRAINT market_liquidity_observations_projection_version_check;
ALTER TABLE market_liquidity_observations ADD CONSTRAINT market_liquidity_observations_projection_version_check
 CHECK (projection_version IN ('market-liquidity-v1','market-liquidity-v2','market-liquidity-v3'));
