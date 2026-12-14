-- Transient authenticated evidence, never authority to move money.
-- Keep it until the existing two-proof refund writer commits the reversal.
CREATE TABLE bank_refund_notification_recovery (
 refund_id uuid PRIMARY KEY REFERENCES refund_requests(id),
 signed_payload bytea NOT NULL CHECK(octet_length(signed_payload) BETWEEN 1 AND 16384),
 retry_after timestamptz NOT NULL DEFAULT clock_timestamp(),
 received_at timestamptz NOT NULL DEFAULT clock_timestamp()
);
CREATE INDEX bank_refund_notification_recovery_due_idx ON bank_refund_notification_recovery(retry_after,refund_id);
REVOKE ALL ON bank_refund_notification_recovery FROM PUBLIC;
