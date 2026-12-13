-- Durable in-app availability signal; no fabricated Booking or provider receipt.
ALTER TABLE client_waitlist ADD COLUMN availability_notified_at timestamptz;
CREATE INDEX client_waitlist_notification_pending_idx ON client_waitlist(created_at,id)
 WHERE availability_notified_at IS NULL;
ALTER TABLE client_waitlist ADD COLUMN availability_checked_at timestamptz;
