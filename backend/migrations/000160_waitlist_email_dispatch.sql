-- One physical SMTP dispatch per waitlist intent. An uncertain SMTP outcome
-- remains reserved for operator reconciliation, not automatic replay.
CREATE TABLE notification_email_dispatches (
 delivery_id uuid PRIMARY KEY REFERENCES notification_deliveries(id),
 intent_id uuid NOT NULL UNIQUE REFERENCES notification_intents(id),
 reserved_at timestamptz NOT NULL DEFAULT clock_timestamp()
);
CREATE TRIGGER notification_email_dispatches_no_update BEFORE UPDATE ON notification_email_dispatches
 FOR EACH ROW EXECUTE FUNCTION apgic_reject_mutation();
CREATE TRIGGER notification_email_dispatches_no_delete BEFORE DELETE ON notification_email_dispatches
 FOR EACH ROW EXECUTE FUNCTION apgic_reject_mutation();
REVOKE ALL ON notification_email_dispatches FROM PUBLIC;
