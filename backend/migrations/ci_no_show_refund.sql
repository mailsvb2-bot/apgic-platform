-- Reuse R2's captured order before its cancellation test. Only the historical
-- booking and refund tables are local copies. Never modify live slot guards.
BEGIN;
CREATE SCHEMA ci_no_show;
SET LOCAL search_path = ci_no_show, public;
CREATE TABLE booking_slots (LIKE public.booking_slots INCLUDING ALL);
CREATE TABLE bookings (LIKE public.bookings INCLUDING ALL);
CREATE TABLE refund_requests (LIKE public.refund_requests INCLUDING ALL);
CREATE TABLE refund_effects (LIKE public.refund_effects INCLUDING ALL);
INSERT INTO booking_slots SELECT * FROM public.booking_slots WHERE id='00000000-0000-0000-0000-00000000b101';
UPDATE booking_slots SET tenant_scope='specialist/live',specialist_offer_id=gen_random_uuid(),
 starts_at=now()-interval '2 hours',ends_at=now()-interval '1 hour';
INSERT INTO bookings SELECT * FROM public.bookings WHERE id='00000000-0000-0000-0000-00000000b301';
UPDATE bookings SET starts_at=now()-interval '2 hours',ends_at=now()-interval '1 hour',
 created_at=now()-interval '3 hours',hold_expires_at=now()-interval '170 minutes',updated_at=now()-interval '175 minutes';
CREATE TRIGGER bookings_transition_guard BEFORE UPDATE ON bookings
 FOR EACH ROW EXECUTE FUNCTION apgic_booking_transition_guard();
CREATE TRIGGER booking_r3_active_media_protection BEFORE UPDATE ON bookings
 FOR EACH ROW EXECUTE FUNCTION apgic_r3_active_media_booking_guard();
\ir 000144_booking_no_show_responsibility.sql
\ir 000145_no_show_refund_execution.sql
CREATE TRIGGER refund_requests_insert_guard BEFORE INSERT ON refund_requests
 FOR EACH ROW EXECUTE FUNCTION ci_no_show.apgic_refund_request_insert_guard();
CREATE TRIGGER refund_requests_transition_guard BEFORE UPDATE ON refund_requests
 FOR EACH ROW EXECUTE FUNCTION apgic_refund_request_transition_guard();
CREATE TRIGGER refund_effects_insert_guard BEFORE INSERT ON refund_effects
 FOR EACH ROW EXECUTE FUNCTION apgic_refund_effect_guard();

DO $proof$
DECLARE
 b uuid := '00000000-0000-0000-0000-00000000b301';
 actor uuid := gen_random_uuid();
 attempt uuid := '00000000-0000-0000-0000-00000000d302';
 rid uuid := gen_random_uuid();
 aid uuid := gen_random_uuid();
 review uuid := gen_random_uuid();
 receipt uuid := gen_random_uuid();
 reversal uuid := gen_random_uuid();
 evidence jsonb;
 result text;
BEGIN
 IF NOT EXISTS(SELECT 1 FROM booking_no_show_candidates WHERE booking_id=b)
    OR EXISTS(SELECT 1 FROM booking_no_show_responsibility WHERE booking_id=b)
 THEN RAISE EXCEPTION 'elapsed booking must be reviewable without automatic blame'; END IF;
 INSERT INTO identities(id) VALUES(actor);
 INSERT INTO platform_admin_grants(id,identity_id,granted_by,approval_ref)
 VALUES(gen_random_uuid(),actor,'ci','ci/no-show');
 UPDATE bookings SET state='NO_SHOW',updated_at=now() WHERE id=b;
 SELECT source_set INTO STRICT evidence FROM booking_no_show_responsibility
 WHERE booking_id=b AND responsibility='UNKNOWN';
 INSERT INTO audit_records(id,actor_id,action,scope,resource_ref,new_state,reason,policy_version)
 VALUES(review,actor::text,'platform.admin.booking.no-show.review','apgic/platform-admin','booking-no-show/'||b,
 '{"responsibility":"SPECIALIST","revision":1,"document_ref":"ci/attendance"}','ci evidence','booking-no-show-v1'),
 (aid,actor::text,'platform.admin.booking.no-show.refund','apgic/platform-admin','booking-no-show/'||b,
 jsonb_build_object('responsibility','SPECIALIST','revision',1,'refund_id',rid,'attempt_id',attempt),
 'ci approval','booking-no-show-refund-v1');
 BEGIN
  INSERT INTO booking_no_show_refund_approvals VALUES(rid,b,attempt,aid,1,'SPECIALIST',evidence,now());
  RAISE EXCEPTION 'unreviewed refund was approved';
 EXCEPTION WHEN raise_exception THEN
  IF SQLERRM <> 'no-show refund approval lacks current independent evidence' THEN RAISE; END IF;
 END;
 INSERT INTO booking_no_show_reviews VALUES(review,b,1,'SPECIALIST',evidence,'ci/attendance',now());
 INSERT INTO booking_no_show_refund_approvals VALUES(rid,b,attempt,aid,1,'SPECIALIST',evidence,now());
 INSERT INTO refund_requests(id,booking_id,order_id,original_payment_attempt_id,original_provider_config_id,
 amount_minor,currency,policy_version,policy_decision,reason_code,idempotency_key,execution_owner,state,created_at,updated_at)
 VALUES(rid,b,'00000000-0000-0000-0000-00000000b501',attempt,'00000000-0000-0000-0000-00000000d102',
 10000,'RUB','booking-no-show-refund-v1','ALLOW','CONFIRMED_NO_SHOW_REFUND','ci-no-show','EXTERNAL_PROVIDER','REQUESTED',now(),now());
 SET CONSTRAINTS ALL IMMEDIATE;
 -- The exception rolls the correction back so we can exercise the valid claim too.
 BEGIN
  review := gen_random_uuid();
  INSERT INTO audit_records(id,actor_id,action,scope,resource_ref,new_state,reason,policy_version)
  VALUES(review,actor::text,'platform.admin.booking.no-show.review','apgic/platform-admin','booking-no-show/'||b,
  '{"responsibility":"CLIENT","revision":2,"document_ref":"ci/correction"}','ci correction','booking-no-show-v1');
  INSERT INTO booking_no_show_reviews VALUES(review,b,2,'CLIENT',evidence,'ci/correction',now());
  UPDATE refund_requests SET state='SENT',provider_reference='ci-b/attempt-2' WHERE id=rid;
  RAISE EXCEPTION 'stale approval was executed';
 EXCEPTION WHEN raise_exception THEN
  IF SQLERRM <> 'no-show refund authorization is stale' THEN RAISE; END IF;
 END;
 UPDATE refund_requests SET state='SENT',provider_reference='ci-b/attempt-2' WHERE id=rid;
 PERFORM apgic_record_payment_webhook(receipt,'00000000-0000-0000-0000-00000000d002',
  'ci-no-show-refund','sha256:ci-no-show',now());
 INSERT INTO ledger_entries(id,debit_account_ref,credit_account_ref,amount_minor,currency,
 provider_evidence_ref,economic_event_ref,correlation_id,occurred_at)
 VALUES(reversal,'identity/specialist-r2','external-provider/ci-b/payer',10000,'RUB',
 'ci/refund-proof','refund/'||rid,'ci-no-show',now());
 SELECT reason_code INTO STRICT result FROM apgic_apply_refund_success(rid,receipt,'ci/refund-proof',reversal,gen_random_uuid(),now());
 IF result IS DISTINCT FROM 'REFUND_APPLIED' THEN RAISE EXCEPTION 'refund failed: %',result; END IF;
 SELECT reason_code INTO STRICT result FROM apgic_apply_refund_success(rid,receipt,'ci/refund-proof',reversal,gen_random_uuid(),now());
 IF result IS DISTINCT FROM 'REFUND_ALREADY_APPLIED'
 OR (SELECT count(*) FROM refund_effects WHERE refund_request_id=rid)<>1
 OR (SELECT state FROM bookings WHERE id=b) IS DISTINCT FROM 'NO_SHOW'
 THEN RAISE EXCEPTION 'duplicate reversal or booking rewrite'; END IF;
END
$proof$;
ROLLBACK;
