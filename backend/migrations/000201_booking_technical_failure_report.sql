-- A technical-support receipt is neither a safety allegation nor a financial
-- decision. Reuse the existing append-only report and independent review owner.
ALTER TABLE booking_service_reports DROP CONSTRAINT booking_service_reports_kind_check,
 ADD CONSTRAINT booking_service_reports_kind_check CHECK (kind IN ('COMPLAINT','SAFETY_REPORT','TECHNICAL_FAILURE'));

CREATE FUNCTION apgic_booking_technical_report_eligible(p_booking_id uuid)
RETURNS boolean LANGUAGE sql STABLE AS $$
 SELECT EXISTS(
  SELECT 1 FROM bookings b JOIN booking_slots s ON s.id=b.slot_id
  JOIN consultation_sessions cs ON cs.booking_id=b.id
  JOIN consultation_lifecycle_facts f ON f.session_id=cs.id
  WHERE b.id=p_booking_id AND s.tenant_scope='specialist/live'
    AND cs.state='TECHNICAL_FAILURE' AND f.fact_type='TECHNICAL_FAILURE'
    AND f.occurred_at<=now() AND f.occurred_at BETWEEN b.starts_at-interval '15 minutes' AND b.ends_at
 )
$$;

CREATE FUNCTION apgic_booking_technical_report_guard()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF NEW.kind='TECHNICAL_FAILURE' THEN
   PERFORM 1 FROM bookings WHERE id=NEW.booking_id FOR UPDATE;
   IF NOT apgic_booking_technical_report_eligible(NEW.booking_id) THEN
     RAISE EXCEPTION 'technical report requires canonical consultation failure';
   END IF;
 END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER booking_technical_report_guard BEFORE INSERT ON booking_service_reports
FOR EACH ROW EXECUTE FUNCTION apgic_booking_technical_report_guard();
