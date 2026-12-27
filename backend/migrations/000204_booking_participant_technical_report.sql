-- Existing immutable service report owner. Historical reports are all client
-- reports; adding the role preserves every receipt and administrative decision.
ALTER TABLE booking_service_reports
 ADD COLUMN reporter_role text NOT NULL DEFAULT 'CLIENT',
 ADD CONSTRAINT booking_service_report_participant_check CHECK (
  reporter_role='CLIENT' OR (reporter_role='SPECIALIST' AND kind='TECHNICAL_FAILURE')),
 DROP CONSTRAINT booking_service_reports_booking_id_kind_key,
 ADD CONSTRAINT booking_service_reports_participant_kind_key UNIQUE(booking_id,reporter_role,kind);
