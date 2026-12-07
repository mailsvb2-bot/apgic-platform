BEGIN;
CREATE TABLE platform_worker_observations (
 component text PRIMARY KEY CHECK (component IN ('outbox','calendar','finance-settlement','finance-refunds','finance-reconciliation','live-reminders')),
 observed_at timestamptz NOT NULL,
 status text NOT NULL CHECK (status IN ('OK','ERROR','DISABLED')),
 processed integer NOT NULL CHECK (processed>=0)
);
ALTER TABLE outbox_events ADD COLUMN operator_retry_requested_at timestamptz;
ALTER TABLE calendar_sync_jobs ADD COLUMN operator_retry_requested_at timestamptz;
CREATE INDEX outbox_operator_retry_idx ON outbox_events(operator_retry_requested_at) WHERE delivery_status='PENDING' AND operator_retry_requested_at IS NOT NULL;
CREATE INDEX calendar_operator_retry_idx ON calendar_sync_jobs(operator_retry_requested_at) WHERE state='FAILED_RETRYABLE' AND operator_retry_requested_at IS NOT NULL;
COMMIT;
