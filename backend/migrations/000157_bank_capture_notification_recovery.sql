-- Authenticated transient evidence only; never grants paid access.
CREATE TABLE bank_capture_notification_recovery (
 attempt_id uuid PRIMARY KEY REFERENCES payment_attempts(id),
 signed_payload bytea NOT NULL CHECK(octet_length(signed_payload) BETWEEN 1 AND 16384),
 retry_after timestamptz NOT NULL DEFAULT clock_timestamp(),
 received_at timestamptz NOT NULL DEFAULT clock_timestamp()
);
CREATE INDEX bank_capture_notification_recovery_due_idx ON bank_capture_notification_recovery(retry_after,attempt_id);
REVOKE ALL ON bank_capture_notification_recovery FROM PUBLIC;
