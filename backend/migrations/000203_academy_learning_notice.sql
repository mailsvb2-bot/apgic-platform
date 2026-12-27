-- Learning notifications reuse the existing NotificationIntent owner. The
-- previously accepted commercial/booking/live/store scopes are unchanged.
ALTER TABLE notification_intents ADD COLUMN academy_learning_enrollment_id uuid REFERENCES academy_enrollments(id),
 ADD COLUMN academy_learning_lesson_id uuid,
 ADD COLUMN academy_learning_attempt_id uuid REFERENCES academy_attempts(id),
 ADD COLUMN academy_learning_certificate_id uuid REFERENCES academy_certificates(id),
 ADD CONSTRAINT notification_academy_learning_progress_fk FOREIGN KEY(academy_learning_enrollment_id,academy_learning_lesson_id) REFERENCES academy_progress(enrollment_id,lesson_id);
ALTER TABLE notification_intents DROP CONSTRAINT notification_resource_scope;
ALTER TABLE notification_intents ADD CONSTRAINT notification_resource_scope CHECK (
 (academy_learning_enrollment_id IS NULL AND academy_learning_lesson_id IS NULL AND academy_learning_attempt_id IS NULL AND academy_learning_certificate_id IS NULL
 AND purpose NOT IN ('ACADEMY_LEARNER_ENROLLED','ACADEMY_LESSON_COMPLETED','ACADEMY_LEARNING_COMPLETED','ACADEMY_ASSESSMENT_REVIEWED','ACADEMY_CERTIFICATE_ISSUED','ACADEMY_CERTIFICATE_REVOKED')
 AND ((academy_order_id IS NULL AND academy_refund_request_id IS NULL
  AND purpose NOT IN ('ACADEMY_ORDER_CREATED','ACADEMY_PAYMENT_CONFIRMED','ACADEMY_ACCESS_GRANTED','ACADEMY_REFUND_CONFIRMED')
  AND ( (live_event_id IS NULL AND live_event_registration_id IS NULL AND live_event_registration_at IS NULL AND live_event_reminder_id IS NULL AND live_event_refund_request_id IS NULL
  AND purpose NOT IN ('LIVE_EVENT_REGISTERED','LIVE_EVENT_REMINDER','LIVE_EVENT_CANCELLED','LIVE_EVENT_REFUND_REQUESTED','LIVE_EVENT_REFUND_CONFIRMED')
  AND ((booking_id IS NOT NULL AND waitlist_id IS NULL AND waitlist_notice_at IS NULL AND store_lifecycle_event_id IS NULL AND purpose NOT IN ('WAITLIST_AVAILABLE','STORE_SUBSCRIPTION_GRACE','STORE_SUBSCRIPTION_HOLD','STORE_SUBSCRIPTION_EXPIRED'))
  OR (booking_id IS NULL AND waitlist_id IS NOT NULL AND waitlist_notice_at IS NOT NULL AND store_lifecycle_event_id IS NULL AND purpose='WAITLIST_AVAILABLE')
  OR (booking_id IS NULL AND waitlist_id IS NULL AND waitlist_notice_at IS NULL AND store_lifecycle_event_id IS NOT NULL AND purpose IN ('STORE_SUBSCRIPTION_GRACE','STORE_SUBSCRIPTION_HOLD','STORE_SUBSCRIPTION_EXPIRED'))))
 OR (live_event_id IS NOT NULL AND booking_id IS NULL AND waitlist_id IS NULL AND waitlist_notice_at IS NULL AND store_lifecycle_event_id IS NULL AND refund_request_id IS NULL
  AND ((purpose IN ('LIVE_EVENT_REGISTERED','LIVE_EVENT_CANCELLED') AND live_event_registration_id IS NOT NULL AND live_event_registration_at IS NOT NULL AND live_event_reminder_id IS NULL AND live_event_refund_request_id IS NULL)
    OR (purpose='LIVE_EVENT_REMINDER' AND live_event_registration_id IS NOT NULL AND live_event_registration_at IS NOT NULL AND live_event_reminder_id IS NOT NULL AND live_event_refund_request_id IS NULL)
    OR (purpose IN ('LIVE_EVENT_REFUND_REQUESTED','LIVE_EVENT_REFUND_CONFIRMED') AND live_event_registration_id IS NULL AND live_event_registration_at IS NULL AND live_event_reminder_id IS NULL AND live_event_refund_request_id IS NOT NULL)))))
 OR (academy_order_id IS NOT NULL AND booking_id IS NULL AND refund_request_id IS NULL
  AND waitlist_id IS NULL AND waitlist_notice_at IS NULL AND store_lifecycle_event_id IS NULL
  AND live_event_id IS NULL AND live_event_registration_id IS NULL AND live_event_registration_at IS NULL
  AND live_event_reminder_id IS NULL AND live_event_refund_request_id IS NULL
  AND ((purpose IN ('ACADEMY_ORDER_CREATED','ACADEMY_PAYMENT_CONFIRMED','ACADEMY_ACCESS_GRANTED') AND academy_refund_request_id IS NULL)
    OR (purpose='ACADEMY_REFUND_CONFIRMED' AND academy_refund_request_id IS NOT NULL)))))
 OR (academy_learning_enrollment_id IS NOT NULL AND academy_order_id IS NULL AND academy_refund_request_id IS NULL
 AND booking_id IS NULL AND refund_request_id IS NULL AND waitlist_id IS NULL AND waitlist_notice_at IS NULL AND store_lifecycle_event_id IS NULL
 AND live_event_id IS NULL AND live_event_registration_id IS NULL AND live_event_registration_at IS NULL AND live_event_reminder_id IS NULL AND live_event_refund_request_id IS NULL
 AND ((purpose IN ('ACADEMY_LEARNER_ENROLLED','ACADEMY_LEARNING_COMPLETED') AND academy_learning_lesson_id IS NULL AND academy_learning_attempt_id IS NULL AND academy_learning_certificate_id IS NULL)
 OR (purpose='ACADEMY_LESSON_COMPLETED' AND academy_learning_lesson_id IS NOT NULL AND academy_learning_attempt_id IS NULL AND academy_learning_certificate_id IS NULL)
 OR (purpose='ACADEMY_ASSESSMENT_REVIEWED' AND academy_learning_lesson_id IS NULL AND academy_learning_attempt_id IS NOT NULL AND academy_learning_certificate_id IS NULL)
 OR (purpose IN ('ACADEMY_CERTIFICATE_ISSUED','ACADEMY_CERTIFICATE_REVOKED') AND academy_learning_lesson_id IS NULL AND academy_learning_attempt_id IS NULL AND academy_learning_certificate_id IS NOT NULL))));
CREATE INDEX notification_academy_learning_owner_idx ON notification_intents(recipient_identity_id,created_at DESC,id DESC) WHERE academy_learning_enrollment_id IS NOT NULL;

CREATE FUNCTION apgic_academy_learning_notice_preference(p academy_notification_preferences,purpose text) RETURNS boolean LANGUAGE sql IMMUTABLE AS $$
 SELECT COALESCE((p).enabled AND CASE
 WHEN purpose IN ('ACADEMY_LEARNER_ENROLLED','ACADEMY_LESSON_COMPLETED','ACADEMY_LEARNING_COMPLETED') THEN (p).learning_updates
 WHEN purpose='ACADEMY_ASSESSMENT_REVIEWED' THEN (p).assessment_results
 WHEN purpose IN ('ACADEMY_CERTIFICATE_ISSUED','ACADEMY_CERTIFICATE_REVOKED') THEN (p).certificate_updates ELSE false END,false)
$$;
CREATE FUNCTION apgic_academy_learning_notice_key(enrollment uuid,lesson uuid,attempt uuid,certificate uuid,purpose text) RETURNS text LANGUAGE sql IMMUTABLE AS $$
 SELECT 'academy-learning-notice:'||purpose||':'||enrollment::text||':'||coalesce(lesson::text,attempt::text,certificate::text,'-')
$$;
-- Same-transaction fact proof follows existing participant reschedule
-- ownership. It prevents inventing historical notifications when a learner
-- later opts in. Existing canonical triggers establish the actual facts.
CREATE FUNCTION apgic_academy_learning_notice_basis(enrollment uuid,lesson uuid,attempt uuid,certificate uuid,purpose text)
RETURNS TABLE(recipient_identity_id uuid) LANGUAGE sql STABLE AS $$
 SELECT e.identity_id FROM academy_enrollments e JOIN academy_notification_preferences p ON p.identity_id=e.identity_id
 WHERE e.id=enrollment AND NOT apgic_account_restricted(e.identity_id)
 AND NOT EXISTS(SELECT 1 FROM delete_account_requests d WHERE d.identity_id=e.identity_id AND d.state<>'REQUESTED')
 AND apgic_academy_learning_notice_preference(p,purpose)
 AND ((purpose='ACADEMY_LEARNER_ENROLLED' AND lesson IS NULL AND attempt IS NULL AND certificate IS NULL AND e.state='ACTIVE'
  AND e.xmin=pg_current_xact_id()::text::xid AND academy_entitlement_is_active(e.entitlement_id))
 OR (purpose='ACADEMY_LEARNING_COMPLETED' AND lesson IS NULL AND attempt IS NULL AND certificate IS NULL AND e.state='COMPLETED'
  AND e.completed_at IS NOT NULL AND e.xmin=pg_current_xact_id()::text::xid AND academy_entitlement_is_active(e.entitlement_id))
 OR (purpose='ACADEMY_LESSON_COMPLETED' AND attempt IS NULL AND certificate IS NULL AND e.state='ACTIVE' AND academy_entitlement_is_active(e.entitlement_id)
  AND EXISTS(SELECT 1 FROM academy_progress progress WHERE progress.enrollment_id=e.id AND progress.lesson_id=lesson AND progress.xmin=pg_current_xact_id()::text::xid))
 OR (purpose='ACADEMY_ASSESSMENT_REVIEWED' AND lesson IS NULL AND certificate IS NULL AND e.state='ACTIVE' AND academy_entitlement_is_active(e.entitlement_id)
  AND EXISTS(SELECT 1 FROM academy_attempts a WHERE a.id=attempt AND a.enrollment_id=e.id AND a.result IN ('PASSED','FAILED') AND a.evaluated_at IS NOT NULL AND a.xmin=pg_current_xact_id()::text::xid))
 OR (purpose='ACADEMY_CERTIFICATE_ISSUED' AND lesson IS NULL AND attempt IS NULL AND e.state='COMPLETED' AND academy_entitlement_is_active(e.entitlement_id)
  AND EXISTS(SELECT 1 FROM academy_certificates c JOIN academy_evidence_candidates candidate ON candidate.certificate_id=c.id AND candidate.candidate_identity_id=e.identity_id
   WHERE c.id=certificate AND c.enrollment_id=e.id AND c.state='ACTIVE' AND candidate.xmin=pg_current_xact_id()::text::xid))
 OR (purpose='ACADEMY_CERTIFICATE_REVOKED' AND lesson IS NULL AND attempt IS NULL
  AND EXISTS(SELECT 1 FROM academy_certificates c JOIN academy_evidence_candidates candidate ON candidate.certificate_id=c.id AND candidate.candidate_identity_id=e.identity_id
   JOIN academy_cert_revocation_decisions d ON d.certificate_id=c.id AND d.decided_at=c.revoked_at AND d.reason_code=c.revocation_reason
   WHERE c.id=certificate AND c.enrollment_id=e.id AND c.state='REVOKED' AND d.xmin=pg_current_xact_id()::text::xid)));
$$;
-- Preserve the existing policy guard verbatim: the new disjoint CHECK scope
-- selects the learning-specific guard only, never bypasses legacy authority.
DROP TRIGGER notification_intents_policy_guard ON notification_intents;
CREATE TRIGGER notification_intents_policy_guard BEFORE INSERT ON notification_intents
 FOR EACH ROW WHEN(NEW.academy_learning_enrollment_id IS NULL) EXECUTE FUNCTION apgic_notification_intent_policy_guard();
CREATE FUNCTION apgic_academy_learning_notice_guard() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 -- Serialize opt-out and recording; current preferences are the authority.
 PERFORM 1 FROM academy_notification_preferences WHERE identity_id=NEW.recipient_identity_id FOR SHARE;
 IF NEW.idempotency_key IS DISTINCT FROM apgic_academy_learning_notice_key(NEW.academy_learning_enrollment_id,NEW.academy_learning_lesson_id,NEW.academy_learning_attempt_id,NEW.academy_learning_certificate_id,NEW.purpose)
 OR NEW.transactional IS DISTINCT FROM true OR NEW.data_class IS DISTINCT FROM 'TRANSACTIONAL_ACADEMY_LEARNING'
 OR NEW.channel_policy_version IS DISTINCT FROM 'academy-learning-transport-blocked-v1' OR NEW.template_version IS DISTINCT FROM 'academy-learning-notice-v1'
 OR NEW.channel_preferences IS DISTINCT FROM '{"PUSH":false,"EMAIL":false,"SMS":false}'::jsonb
 OR NEW.consent_basis IS DISTINCT FROM 'ACADEMY_LEARNER_PREFERENCE' OR NEW.sensitive_preview_policy IS DISTINCT FROM 'GENERIC_ONLY'
 OR NEW.not_before IS DISTINCT FROM NEW.created_at OR NEW.expires_at IS NOT NULL OR NEW.created_at<transaction_timestamp() OR NEW.created_at>clock_timestamp()
 OR NOT EXISTS(SELECT 1 FROM apgic_academy_learning_notice_basis(NEW.academy_learning_enrollment_id,NEW.academy_learning_lesson_id,NEW.academy_learning_attempt_id,NEW.academy_learning_certificate_id,NEW.purpose) b WHERE b.recipient_identity_id=NEW.recipient_identity_id)
 THEN RAISE EXCEPTION 'academy learning notice requires exact current fact, preference and blocked transport'; END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER notification_academy_learning_policy_guard BEFORE INSERT ON notification_intents
 FOR EACH ROW WHEN(NEW.academy_learning_enrollment_id IS NOT NULL) EXECUTE FUNCTION apgic_academy_learning_notice_guard();
CREATE FUNCTION apgic_record_academy_learning_notice(enrollment uuid,lesson uuid,attempt uuid,certificate uuid,purpose text) RETURNS void LANGUAGE plpgsql AS $$
DECLARE at_time timestamptz:=clock_timestamp();
BEGIN
 PERFORM 1 FROM academy_notification_preferences p JOIN academy_enrollments e ON e.identity_id=p.identity_id WHERE e.id=enrollment FOR SHARE OF p;
 INSERT INTO notification_intents(id,recipient_identity_id,academy_learning_enrollment_id,academy_learning_lesson_id,academy_learning_attempt_id,academy_learning_certificate_id,purpose,idempotency_key,
 transactional,data_class,channel_policy_version,template_version,channel_preferences,not_before,consent_basis,sensitive_preview_policy,created_at)
 SELECT gen_random_uuid(),b.recipient_identity_id,enrollment,lesson,attempt,certificate,purpose,apgic_academy_learning_notice_key(enrollment,lesson,attempt,certificate,purpose),true,
 'TRANSACTIONAL_ACADEMY_LEARNING','academy-learning-transport-blocked-v1','academy-learning-notice-v1','{"PUSH":false,"EMAIL":false,"SMS":false}'::jsonb,at_time,'ACADEMY_LEARNER_PREFERENCE','GENERIC_ONLY',at_time
 FROM apgic_academy_learning_notice_basis(enrollment,lesson,attempt,certificate,purpose) b ON CONFLICT(idempotency_key) DO NOTHING;
END $$;
CREATE FUNCTION apgic_academy_learning_notice_after_enrollment() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF TG_OP='INSERT' THEN PERFORM apgic_record_academy_learning_notice(NEW.id,NULL,NULL,NULL,'ACADEMY_LEARNER_ENROLLED');
 ELSIF OLD.state='ACTIVE' AND NEW.state='COMPLETED' THEN PERFORM apgic_record_academy_learning_notice(NEW.id,NULL,NULL,NULL,'ACADEMY_LEARNING_COMPLETED'); END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER academy_learning_notice_enrollment_insert AFTER INSERT ON academy_enrollments FOR EACH ROW EXECUTE FUNCTION apgic_academy_learning_notice_after_enrollment();
CREATE TRIGGER academy_learning_notice_enrollment_update AFTER UPDATE OF state ON academy_enrollments FOR EACH ROW EXECUTE FUNCTION apgic_academy_learning_notice_after_enrollment();
CREATE FUNCTION apgic_academy_learning_notice_after_progress() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN PERFORM apgic_record_academy_learning_notice(NEW.enrollment_id,NEW.lesson_id,NULL,NULL,'ACADEMY_LESSON_COMPLETED'); RETURN NEW; END $$;
CREATE TRIGGER academy_learning_notice_progress AFTER INSERT ON academy_progress FOR EACH ROW EXECUTE FUNCTION apgic_academy_learning_notice_after_progress();
CREATE FUNCTION apgic_academy_learning_notice_after_attempt() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN IF OLD.result='PENDING' AND NEW.result IN ('PASSED','FAILED') THEN PERFORM apgic_record_academy_learning_notice(NEW.enrollment_id,NULL,NEW.id,NULL,'ACADEMY_ASSESSMENT_REVIEWED'); END IF; RETURN NEW; END $$;
CREATE TRIGGER academy_learning_notice_attempt AFTER UPDATE OF result ON academy_attempts FOR EACH ROW EXECUTE FUNCTION apgic_academy_learning_notice_after_attempt();
CREATE FUNCTION apgic_academy_learning_notice_after_certificate() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE enrollment uuid;
BEGIN SELECT c.enrollment_id INTO enrollment FROM academy_certificates c WHERE c.id=NEW.certificate_id;
 PERFORM apgic_record_academy_learning_notice(enrollment,NULL,NULL,NEW.certificate_id,TG_ARGV[0]); RETURN NEW; END $$;
CREATE TRIGGER academy_learning_notice_issued AFTER INSERT ON academy_evidence_candidates FOR EACH ROW EXECUTE FUNCTION apgic_academy_learning_notice_after_certificate('ACADEMY_CERTIFICATE_ISSUED');
CREATE TRIGGER academy_learning_notice_revoked AFTER INSERT ON academy_cert_revocation_decisions FOR EACH ROW EXECUTE FUNCTION apgic_academy_learning_notice_after_certificate('ACADEMY_CERTIFICATE_REVOKED');
CREATE FUNCTION apgic_academy_learning_notice_delivery_closed() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN IF EXISTS(SELECT 1 FROM notification_intents i WHERE i.id=NEW.intent_id AND i.academy_learning_enrollment_id IS NOT NULL)
 THEN RAISE EXCEPTION 'academy learning notification transport is not configured'; END IF; RETURN NEW; END $$;
CREATE TRIGGER aa_academy_learning_notice_delivery_closed BEFORE INSERT OR UPDATE OF intent_id ON notification_deliveries FOR EACH ROW EXECUTE FUNCTION apgic_academy_learning_notice_delivery_closed();
