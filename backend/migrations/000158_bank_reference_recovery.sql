-- Read-only provider lookup scheduling. Never permits another bank Init.
CREATE TABLE bank_reference_recovery (
 attempt_id uuid PRIMARY KEY REFERENCES payment_attempts(id),
 retry_after timestamptz NOT NULL DEFAULT clock_timestamp()
);
CREATE INDEX bank_reference_recovery_due_idx ON bank_reference_recovery(retry_after,attempt_id);
REVOKE ALL ON bank_reference_recovery FROM PUBLIC;
