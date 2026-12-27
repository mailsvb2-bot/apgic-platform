-- Finance remains the execution/evidence authority. Reuse NotificationIntent
-- for seller-facing internal notices. No external financial template is certified.
ALTER TABLE notification_intents ADD COLUMN finance_evidence_id uuid REFERENCES finance_provider_evidence(id);
ALTER TABLE notification_intents ADD CONSTRAINT notification_finance_scope CHECK (
 (finance_evidence_id IS NOT NULL AND booking_id IS NOT NULL AND purpose IN
  ('FINANCE_SETTLEMENT_CONFIRMED_SPECIALIST','FINANCE_PAYOUT_CONFIRMED_SPECIALIST','FINANCE_PAYOUT_REVIEW_SPECIALIST'))
 OR (finance_evidence_id IS NULL AND purpose NOT IN
  ('FINANCE_SETTLEMENT_CONFIRMED_SPECIALIST','FINANCE_PAYOUT_CONFIRMED_SPECIALIST','FINANCE_PAYOUT_REVIEW_SPECIALIST')));
CREATE INDEX notification_finance_recipient_idx ON notification_intents(recipient_identity_id,booking_id,created_at)
 WHERE finance_evidence_id IS NOT NULL;

-- This uses the very same verified evidence views as specialist history.
-- A conflicting final bank observation invalidates a prior payout assertion.
CREATE FUNCTION apgic_specialist_finance_notice_basis(p_evidence uuid,p_purpose text)
RETURNS TABLE(booking_id uuid,recipient_identity_id uuid,instruction_id uuid) LANGUAGE sql STABLE AS $$
 SELECT b.id,s.specialist_identity_id,i.id FROM finance_provider_evidence e
 JOIN finance_settlement_instructions i ON i.id=e.settlement_instruction_id
 JOIN orders o ON o.id=i.order_id AND o.booking_id IS NOT NULL
 JOIN bookings b ON b.id=o.booking_id JOIN booking_slots s ON s.id=b.slot_id
 WHERE e.id=p_evidence
 AND NOT EXISTS(SELECT 1 FROM academy_courses c WHERE c.product_id=o.product_id)
 AND NOT apgic_account_restricted(s.specialist_identity_id)
 AND NOT EXISTS(SELECT 1 FROM delete_account_requests d WHERE d.identity_id=s.specialist_identity_id AND d.state<>'REQUESTED')
 AND (
   (p_purpose='FINANCE_SETTLEMENT_CONFIRMED_SPECIALIST' AND EXISTS(SELECT 1 FROM finance_verified_settlement_evidence v WHERE v.id=e.id))
 OR (p_purpose='FINANCE_PAYOUT_CONFIRMED_SPECIALIST'
     AND EXISTS(SELECT 1 FROM finance_authorized_payout_evidence v WHERE v.id=e.id)
     AND NOT EXISTS(SELECT 1 FROM finance_conflicted_bank_payout_observations c WHERE c.settlement_instruction_id=i.id))
 OR (p_purpose='FINANCE_PAYOUT_REVIEW_SPECIALIST' AND e.bank_observation_source='GET_STATE'
     AND e.evidence_kind IN ('PAYOUT_EXECUTED','PAYOUT_FAILED')
     AND EXISTS(SELECT 1 FROM finance_conflicted_bank_payout_observations c WHERE c.settlement_instruction_id=i.id))
 );
$$;
CREATE FUNCTION apgic_specialist_finance_notice_guard() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF NEW.transactional IS DISTINCT FROM true OR NEW.data_class IS DISTINCT FROM 'TRANSACTIONAL_FINANCE'
 OR NEW.channel_policy_version IS DISTINCT FROM 'specialist-finance-transport-blocked-v1'
 OR NEW.template_version IS DISTINCT FROM 'specialist-finance-notice-v1'
 OR NEW.channel_preferences IS DISTINCT FROM '{"PUSH":false,"EMAIL":false,"SMS":false}'::jsonb
 OR NEW.consent_basis IS DISTINCT FROM 'TRANSACTIONAL_NECESSITY'
 OR NEW.sensitive_preview_policy IS DISTINCT FROM 'GENERIC_ONLY'
 OR NOT EXISTS(SELECT 1 FROM apgic_specialist_finance_notice_basis(NEW.finance_evidence_id,NEW.purpose) b
   WHERE b.booking_id=NEW.booking_id AND b.recipient_identity_id=NEW.recipient_identity_id
   AND NEW.idempotency_key='specialist-finance-notice:'||b.instruction_id::text||':'||NEW.purpose)
 THEN RAISE EXCEPTION 'specialist finance notice requires canonical evidence and closed transport'; END IF;
 RETURN NEW;
END;
$$;
-- Preserve the existing generic and Academy guards without altering their logic.
DROP TRIGGER notification_intents_policy_guard ON notification_intents;
CREATE TRIGGER notification_intents_policy_guard BEFORE INSERT ON notification_intents
 FOR EACH ROW WHEN(NEW.academy_learning_enrollment_id IS NULL AND NEW.finance_evidence_id IS NULL)
 EXECUTE FUNCTION apgic_notification_intent_policy_guard();
CREATE TRIGGER specialist_finance_notice_guard BEFORE INSERT ON notification_intents
 FOR EACH ROW WHEN(NEW.finance_evidence_id IS NOT NULL) EXECUTE FUNCTION apgic_specialist_finance_notice_guard();

CREATE FUNCTION apgic_record_specialist_finance_notice(p_evidence uuid,p_purpose text) RETURNS void LANGUAGE plpgsql AS $$
BEGIN
 INSERT INTO notification_intents(id,booking_id,recipient_identity_id,finance_evidence_id,purpose,idempotency_key,
 transactional,data_class,channel_policy_version,template_version,channel_preferences,not_before,consent_basis,sensitive_preview_policy,created_at)
 SELECT gen_random_uuid(),b.booking_id,b.recipient_identity_id,p_evidence,p_purpose,
 'specialist-finance-notice:'||b.instruction_id::text||':'||p_purpose,true,'TRANSACTIONAL_FINANCE',
 'specialist-finance-transport-blocked-v1','specialist-finance-notice-v1',
 '{"PUSH":false,"EMAIL":false,"SMS":false}'::jsonb,clock_timestamp(),'TRANSACTIONAL_NECESSITY','GENERIC_ONLY',clock_timestamp()
 FROM apgic_specialist_finance_notice_basis(p_evidence,p_purpose) b
 ON CONFLICT(idempotency_key) DO NOTHING;
END;
$$;
CREATE FUNCTION apgic_specialist_finance_notice_after_evidence() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF NEW.evidence_kind='SETTLEMENT_EXECUTED' THEN
  PERFORM apgic_record_specialist_finance_notice(NEW.id,'FINANCE_SETTLEMENT_CONFIRMED_SPECIALIST');
 ELSIF NEW.evidence_kind IN ('PAYOUT_EXECUTED','PAYOUT_FAILED') THEN
  PERFORM apgic_record_specialist_finance_notice(NEW.id,'FINANCE_PAYOUT_CONFIRMED_SPECIALIST');
  PERFORM apgic_record_specialist_finance_notice(NEW.id,'FINANCE_PAYOUT_REVIEW_SPECIALIST');
 END IF;
 RETURN NEW;
END;
$$;
CREATE TRIGGER specialist_finance_notice_after_evidence AFTER INSERT ON finance_provider_evidence
 FOR EACH ROW EXECUTE FUNCTION apgic_specialist_finance_notice_after_evidence();

-- Existing verified financial facts are recovered once; no retroactive
-- delivery time is manufactured, and already-conflicting payouts aren't paid.
SELECT apgic_record_specialist_finance_notice(e.id,'FINANCE_SETTLEMENT_CONFIRMED_SPECIALIST')
 FROM finance_verified_settlement_evidence e ORDER BY e.received_at,e.id;
SELECT apgic_record_specialist_finance_notice(e.id,'FINANCE_PAYOUT_CONFIRMED_SPECIALIST')
 FROM finance_authorized_payout_evidence e ORDER BY e.received_at,e.id;
SELECT apgic_record_specialist_finance_notice(e.id,'FINANCE_PAYOUT_REVIEW_SPECIALIST')
 FROM finance_provider_evidence e JOIN finance_conflicted_bank_payout_observations c
 ON c.settlement_instruction_id=e.settlement_instruction_id
 WHERE e.evidence_kind IN ('PAYOUT_EXECUTED','PAYOUT_FAILED') ORDER BY e.received_at,e.id;

CREATE FUNCTION apgic_specialist_finance_delivery_closed() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF EXISTS(SELECT 1 FROM notification_intents i WHERE i.id=NEW.intent_id AND i.finance_evidence_id IS NOT NULL)
 THEN RAISE EXCEPTION 'specialist finance notification transport is not configured'; END IF;
 RETURN NEW;
END;
$$;
CREATE TRIGGER aa_specialist_finance_delivery_closed BEFORE INSERT OR UPDATE OF intent_id ON notification_deliveries
 FOR EACH ROW EXECUTE FUNCTION apgic_specialist_finance_delivery_closed();
