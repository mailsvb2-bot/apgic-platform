-- Responsibility is evidence, not a financial authorization. No absence of a
-- JOINED event alone establishes fault. Only affirmative technical failure
-- can be classified automatically; participant fault requires independent review.
CREATE TABLE booking_no_show_reviews (
 id uuid PRIMARY KEY REFERENCES audit_records(id),
 booking_id uuid NOT NULL REFERENCES bookings(id),
 revision bigint NOT NULL CHECK(revision>0),
 responsibility text NOT NULL CHECK(responsibility IN ('CLIENT','SPECIALIST','BOTH','PLATFORM','UNKNOWN')),
 source_set jsonb NOT NULL CHECK(jsonb_typeof(source_set)='object'),
 document_ref text NOT NULL CHECK(length(btrim(document_ref)) BETWEEN 10 AND 500),
 reviewed_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 UNIQUE(booking_id,revision)
);
CREATE VIEW booking_no_show_candidates AS
 SELECT b.id AS booking_id,s.specialist_identity_id,b.client_identity_id,b.ends_at,b.state AS booking_state,
 jsonb_build_object(
 'readiness',coalesce((SELECT jsonb_agg(jsonb_build_object('role',r.role,'at',r.ready_at) ORDER BY r.role)
 FROM consultation_participant_readiness r WHERE r.booking_id=b.id),'[]'::jsonb),
 'facts',coalesce((SELECT jsonb_agg(jsonb_build_object('id',f.id,'type',f.fact_type,'role',f.role,'at',f.occurred_at) ORDER BY f.occurred_at,f.id)
 FROM consultation_lifecycle_facts f JOIN consultation_sessions cs ON cs.id=f.session_id WHERE cs.booking_id=b.id),'[]'::jsonb),
 'authorizations',coalesce((SELECT jsonb_agg(jsonb_build_object('id',a.id,'role',a.role,'decision',a.decision,'reason',a.reason_code,'at',a.decided_at) ORDER BY a.decided_at,a.id)
 FROM communication_join_authorizations a WHERE a.booking_id=b.id),'[]'::jsonb)
 ) AS source_set,
 EXISTS(SELECT 1 FROM consultation_sessions cs JOIN consultation_lifecycle_facts f ON f.session_id=cs.id
 WHERE cs.booking_id=b.id AND cs.state='TECHNICAL_FAILURE' AND f.fact_type='TECHNICAL_FAILURE'
 AND f.occurred_at<=now() AND f.occurred_at BETWEEN b.starts_at-interval '15 minutes' AND b.ends_at) AS technical_failure
 FROM bookings b JOIN booking_slots s ON s.id=b.slot_id
 WHERE (b.state='NO_SHOW' OR (b.state='CONFIRMED' AND NOT EXISTS(
   SELECT 1 FROM consultation_sessions cs WHERE cs.booking_id=b.id
   AND (cs.state<>'SCHEDULED' OR EXISTS(SELECT 1 FROM consultation_lifecycle_facts f WHERE f.session_id=cs.id))
  ))) AND s.tenant_scope='specialist/live'
 AND b.ends_at<=now() AND b.updated_at<=now();

-- Only an explicit reviewed transition can enter financial and trust projections.
CREATE VIEW booking_no_show_sources AS
 SELECT * FROM booking_no_show_candidates WHERE booking_state='NO_SHOW';

CREATE FUNCTION apgic_no_show_review_guard() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE expected_revision bigint;
BEGIN
 PERFORM 1 FROM bookings WHERE id=NEW.booking_id FOR UPDATE;
 SELECT coalesce(max(revision),0)+1 INTO expected_revision FROM booking_no_show_reviews WHERE booking_id=NEW.booking_id;
 IF NEW.revision<>expected_revision OR NEW.reviewed_at>clock_timestamp() OR NOT EXISTS(
 SELECT 1 FROM booking_no_show_sources s JOIN audit_records a ON a.id=NEW.id
 JOIN platform_admin_grants g ON g.identity_id::text=a.actor_id
 WHERE s.booking_id=NEW.booking_id AND s.source_set=NEW.source_set
 AND a.action='platform.admin.booking.no-show.review' AND a.scope='apgic/platform-admin'
 AND a.resource_ref='booking-no-show/'||NEW.booking_id::text
 AND a.new_state->>'responsibility'=NEW.responsibility AND a.new_state->>'document_ref'=NEW.document_ref
 AND a.new_state->>'revision'=NEW.revision::text
 AND a.actor_id<>s.client_identity_id::text AND a.actor_id<>s.specialist_identity_id::text
 AND g.revoked_at IS NULL AND g.granted_at<=now()
 AND (NOT s.technical_failure OR NEW.responsibility IN ('PLATFORM','UNKNOWN'))
 AND NOT apgic_account_restricted(g.identity_id)
 ) THEN RAISE EXCEPTION 'no-show review requires independent current evidence and next revision'; END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER booking_no_show_review_guard BEFORE INSERT ON booking_no_show_reviews
 FOR EACH ROW EXECUTE FUNCTION apgic_no_show_review_guard();
CREATE TRIGGER booking_no_show_review_immutable BEFORE UPDATE OR DELETE ON booking_no_show_reviews
 FOR EACH ROW EXECUTE FUNCTION apgic_reject_mutation();

CREATE VIEW booking_no_show_responsibility AS
 SELECT s.booking_id,s.specialist_identity_id,s.ends_at,s.source_set,
 CASE WHEN s.technical_failure THEN 'PLATFORM'
 WHEN r.source_set=s.source_set THEN r.responsibility ELSE 'UNKNOWN' END AS responsibility,
 CASE WHEN s.technical_failure THEN 'TECHNICAL_FAILURE_EVIDENCE'
 WHEN r.source_set=s.source_set THEN 'INDEPENDENT_REVIEW' ELSE 'REVIEW_REQUIRED' END AS basis,
 r.id AS review_id,coalesce(r.revision,0) AS revision
 FROM booking_no_show_sources s LEFT JOIN LATERAL
 (SELECT * FROM booking_no_show_reviews r WHERE r.booking_id=s.booking_id AND r.reviewed_at<=now()
 ORDER BY r.revision DESC LIMIT 1) r ON true;

CREATE VIEW specialist_service_reliability AS
 SELECT s.specialist_identity_id,
 count(*) FILTER(WHERE b.state='COMPLETED' AND EXISTS(
 SELECT 1 FROM consultation_sessions cs WHERE cs.booking_id=b.id AND cs.state='COMPLETED' AND cs.updated_at<=now())) AS completed,
 count(*) FILTER(WHERE r.responsibility IN ('SPECIALIST','BOTH')) AS specialist_no_show,
 count(*) FILTER(WHERE r.responsibility='CLIENT') AS client_no_show,
 count(*) FILTER(WHERE r.responsibility='PLATFORM') AS platform_no_show,
 count(*) FILTER(WHERE r.responsibility='UNKNOWN') AS unresolved_no_show
 FROM bookings b JOIN booking_slots s ON s.id=b.slot_id
 LEFT JOIN booking_no_show_responsibility r ON r.booking_id=b.id
 WHERE s.tenant_scope='specialist/live' AND b.state IN ('COMPLETED','NO_SHOW')
 AND b.ends_at<=now() AND b.updated_at<=now()
 GROUP BY s.specialist_identity_id;
REVOKE ALL ON booking_no_show_candidates,booking_no_show_reviews,booking_no_show_sources,booking_no_show_responsibility,specialist_service_reliability FROM PUBLIC;
