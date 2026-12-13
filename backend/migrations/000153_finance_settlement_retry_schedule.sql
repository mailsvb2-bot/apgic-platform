-- Scheduling metadata only. Immutable holds, instructions and provider evidence
-- remain authoritative; retrying never bypasses their guards.
CREATE TABLE finance_settlement_retry_schedule (
 order_id uuid PRIMARY KEY REFERENCES orders(id),
 retry_after timestamptz NOT NULL
);
CREATE INDEX finance_settlement_retry_due_idx ON finance_settlement_retry_schedule(retry_after,order_id);
