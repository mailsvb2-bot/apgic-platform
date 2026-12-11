-- Explicit, independently audited coverage of the completed booking's
-- service-report sources. New reports or decisions invalidate the review.
CREATE VIEW booking_service_report_source_sets AS
 SELECT b.id AS booking_id,
 COALESCE((SELECT jsonb_agg(jsonb_build_object('report',r.id,'decision',d.audit_id)
 ORDER BY r.id) FROM booking_service_reports r
 LEFT JOIN booking_service_report_decisions d ON d.report_id=r.id
 WHERE r.booking_id=b.id),'[]'::jsonb) AS source_set,
 NOT EXISTS(SELECT 1 FROM booking_service_reports r
 WHERE r.booking_id=b.id AND NOT EXISTS(SELECT 1 FROM booking_service_report_decisions d
 WHERE d.report_id=r.id)) AS resolved
 FROM bookings b WHERE b.state='COMPLETED';
CREATE TABLE booking_service_coverage_reviews (
 id uuid PRIMARY KEY REFERENCES audit_records(id),
 booking_id uuid NOT NULL REFERENCES bookings(id),
 source_set jsonb NOT NULL CHECK(jsonb_typeof(source_set)='array'),
 document_ref text NOT NULL CHECK(length(btrim(document_ref)) BETWEEN 10 AND 500),
 reviewed_at timestamptz NOT NULL DEFAULT clock_timestamp()
);
CREATE INDEX booking_service_coverage_latest ON booking_service_coverage_reviews(booking_id,reviewed_at DESC,id);
CREATE TRIGGER booking_service_coverage_immutable BEFORE UPDATE OR DELETE
 ON booking_service_coverage_reviews FOR EACH ROW EXECUTE FUNCTION apgic_reject_mutation();
CREATE FUNCTION apgic_booking_service_coverage_guard() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF NOT EXISTS(SELECT 1 FROM booking_service_report_source_sets s
 JOIN audit_records a ON a.id=NEW.id
 JOIN bookings b ON b.id=s.booking_id JOIN booking_slots sl ON sl.id=b.slot_id
 WHERE s.booking_id=NEW.booking_id AND s.resolved AND s.source_set=NEW.source_set
 AND a.action='platform.admin.booking.coverage.review' AND a.scope='apgic/platform-admin'
 AND a.resource_ref='booking-coverage/'||NEW.booking_id::text
 AND a.new_state->>'document_ref'=NEW.document_ref
 AND a.actor_id<>b.client_identity_id::text AND a.actor_id<>sl.specialist_identity_id::text) THEN
 RAISE EXCEPTION 'coverage requires independent current source review';
 END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER booking_service_coverage_guard BEFORE INSERT ON booking_service_coverage_reviews
 FOR EACH ROW EXECUTE FUNCTION apgic_booking_service_coverage_guard();
CREATE VIEW booking_service_current_coverage AS
 SELECT s.booking_id,r.id AS review_id
 FROM booking_service_report_source_sets s JOIN LATERAL
 (SELECT c.id,c.source_set,c.reviewed_at FROM booking_service_coverage_reviews c
 WHERE c.booking_id=s.booking_id ORDER BY c.reviewed_at DESC,c.id DESC LIMIT 1) r ON true
 WHERE s.resolved AND s.source_set=r.source_set AND r.reviewed_at<=clock_timestamp();
REVOKE ALL ON booking_service_report_source_sets,booking_service_coverage_reviews,booking_service_current_coverage FROM PUBLIC;

ALTER TABLE market_cell_evidence DROP CONSTRAINT market_cell_source_kind_check;
ALTER TABLE market_cell_evidence ADD CONSTRAINT market_cell_source_kind_check
 CHECK ((source_kind='IMPORTED' AND source_scope IS NULL) OR
 (source_kind IN ('LIVE_PARTIAL_V1','LIVE_VERIFIED_V2') AND jsonb_typeof(source_scope)='object' AND source_scope IS NOT NULL));
ALTER TABLE market_cell_evidence DROP CONSTRAINT market_cell_source_revision_check;
ALTER TABLE market_cell_evidence ADD CONSTRAINT market_cell_source_revision_check
 CHECK ((source_kind<>'LIVE_VERIFIED_V2' AND source_approved_at IS NULL AND source_max_age_seconds IS NULL)
 OR (source_kind IN ('LIVE_PARTIAL_V1','LIVE_VERIFIED_V2') AND source_approved_at IS NOT NULL
 AND source_approved_at<=observed_at AND source_max_age_seconds IS NOT NULL
 AND source_max_age_seconds BETWEEN 1 AND 86400));
CREATE UNIQUE INDEX market_cell_verified_once ON market_cell_evidence(market_cell_id,policy_version,approval_ref,observed_at)
 WHERE source_kind='LIVE_VERIFIED_V2';
