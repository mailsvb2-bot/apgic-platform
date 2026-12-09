-- One immutable reviewed outcome per report. An allegation is not a finding.
CREATE TABLE booking_service_report_decisions (
  report_id uuid PRIMARY KEY REFERENCES booking_service_reports(id),
  audit_id uuid NOT NULL UNIQUE REFERENCES audit_records(id),
  outcome text NOT NULL CHECK (outcome IN ('CONFIRMED','NOT_CONFIRMED')),
  decided_at timestamptz NOT NULL DEFAULT now()
);
CREATE TRIGGER booking_service_report_decisions_append_only
BEFORE UPDATE OR DELETE ON booking_service_report_decisions
FOR EACH ROW EXECUTE FUNCTION apgic_reject_mutation();
REVOKE ALL ON booking_service_report_decisions FROM PUBLIC;
