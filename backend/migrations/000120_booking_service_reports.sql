-- Reports are allegations, not verified safety incidents.
-- No raw consultation content or free-text clinical data is collected.
CREATE TABLE booking_service_reports (
  id uuid PRIMARY KEY,
  booking_id uuid NOT NULL REFERENCES bookings(id),
  kind text NOT NULL CHECK (kind IN ('COMPLAINT','SAFETY_REPORT')),
  created_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE (booking_id,kind)
);
CREATE TRIGGER booking_service_reports_append_only
BEFORE UPDATE OR DELETE ON booking_service_reports
FOR EACH ROW EXECUTE FUNCTION apgic_reject_mutation();
REVOKE ALL ON booking_service_reports FROM PUBLIC;
