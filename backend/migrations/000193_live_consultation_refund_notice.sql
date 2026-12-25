-- A refund notification records no external delivery. Link the existing
-- NotificationIntent owner to the exact immutable full refund evidence.
ALTER TABLE notification_intents ADD COLUMN refund_request_id uuid REFERENCES refund_requests(id);
ALTER TABLE notification_intents ADD CONSTRAINT notification_refund_scope CHECK(
 (purpose='BOOKING_REFUND_CONFIRMED' AND refund_request_id IS NOT NULL AND booking_id IS NOT NULL)
 OR (purpose<>'BOOKING_REFUND_CONFIRMED' AND refund_request_id IS NULL));
CREATE UNIQUE INDEX notification_refund_intent_unique ON notification_intents(refund_request_id)
 WHERE refund_request_id IS NOT NULL;

CREATE FUNCTION apgic_live_refund_notice_basis(p_refund uuid)
RETURNS TABLE(booking_id uuid, recipient_identity_id uuid) LANGUAGE sql STABLE AS $$
 SELECT b.id,b.client_identity_id
 FROM refund_requests r JOIN bookings b ON b.id=r.booking_id
 JOIN booking_slots bs ON bs.id=b.slot_id AND bs.tenant_scope='specialist/live'
 JOIN orders o ON o.id=r.order_id AND o.booking_id=b.id
 JOIN payment_attempts pa ON pa.id=r.original_payment_attempt_id AND pa.order_id=o.id
 JOIN payment_routing_decisions route ON route.id=pa.routing_decision_id
 JOIN payment_provider_config_versions cfg ON cfg.id=r.original_provider_config_id AND cfg.id=route.provider_config_id
 JOIN connector_instances ci ON ci.id=cfg.provider_instance_id AND ci.provider_kind='TBANK'
 JOIN refund_effects re ON re.refund_request_id=r.id AND re.provider_evidence_ref=r.provider_evidence_ref
 JOIN payment_webhook_receipts w ON w.id=re.receipt_id AND w.signature_verified AND w.provider_instance_id=cfg.provider_instance_id
 JOIN ledger_entries reversal ON reversal.id=re.ledger_entry_id AND reversal.amount_minor=r.amount_minor
   AND reversal.currency=r.currency AND reversal.provider_evidence_ref=re.provider_evidence_ref AND reversal.economic_event_ref='refund/'||r.id::text
 JOIN payment_effects pe ON pe.attempt_id=pa.id AND pe.effect_kind='CAPTURED'
 JOIN payment_webhook_receipts captured ON captured.id=pe.receipt_id AND captured.signature_verified AND captured.provider_instance_id=cfg.provider_instance_id
 JOIN ledger_entries original ON original.id=pe.ledger_entry_id AND original.amount_minor=o.amount_minor
   AND original.currency=o.currency AND original.provider_evidence_ref=pe.provider_evidence_ref AND original.economic_event_ref=o.id::text
 WHERE r.id=p_refund AND r.state='SUCCEEDED' AND pa.state='SUCCEEDED'
 AND b.state IN ('CANCELLED','EXPIRED','NO_SHOW')
 AND r.amount_minor=o.amount_minor AND pa.amount_minor=o.amount_minor
 AND r.currency=o.currency AND pa.currency=o.currency AND o.currency='RUB'
 AND route.selected_rail_code='APGIC_PAYMENT_PROVIDER' AND route.selected_method_code='BANK_CARD'
 AND r.provider_reference=pa.provider_reference AND pa.provider_reference LIKE 'tbank/%'
 AND r.provider_evidence_ref='tbank/refunded/'||split_part(pa.provider_reference,'/',2)||'/'||split_part(pa.provider_reference,'/',3)
 AND reversal.debit_account_ref=original.credit_account_ref AND reversal.credit_account_ref=original.debit_account_ref;
$$;

CREATE FUNCTION apgic_live_refund_notice_guard() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF NEW.purpose='BOOKING_REFUND_CONFIRMED' THEN
  -- No certified refund-specific transport today. A generic booking message
  -- must never be physically dispatched for a financial notification.
  IF NEW.idempotency_key IS DISTINCT FROM 'booking-refund-confirmed:'||NEW.refund_request_id::text
   OR NEW.channel_preferences IS DISTINCT FROM '{"PUSH":false,"EMAIL":false,"SMS":false}'::jsonb
   OR NEW.transactional IS DISTINCT FROM true OR NEW.data_class IS DISTINCT FROM 'TRANSACTIONAL_BOOKING'
   OR NEW.template_version IS DISTINCT FROM 'booking-refund-confirmed-v1'
   OR NEW.channel_policy_version IS DISTINCT FROM 'booking-refund-transport-blocked-v1'
   OR NEW.consent_basis IS DISTINCT FROM 'TRANSACTIONAL_NECESSITY'
   OR NEW.sensitive_preview_policy IS DISTINCT FROM 'GENERIC_ONLY'
   OR NOT EXISTS(SELECT 1 FROM apgic_live_refund_notice_basis(NEW.refund_request_id) b
    WHERE b.booking_id=NEW.booking_id AND b.recipient_identity_id=NEW.recipient_identity_id)
  THEN RAISE EXCEPTION 'refund notification requires exact signed booking refund and blocked transport'; END IF;
 END IF;
 RETURN NEW;
END;
$$;
CREATE TRIGGER aa_live_refund_notice_guard BEFORE INSERT ON notification_intents
 FOR EACH ROW EXECUTE FUNCTION apgic_live_refund_notice_guard();

CREATE FUNCTION apgic_record_live_refund_notice(p_refund uuid) RETURNS void LANGUAGE plpgsql AS $$
BEGIN
 INSERT INTO notification_intents(id,booking_id,recipient_identity_id,refund_request_id,purpose,idempotency_key,
 transactional,data_class,channel_policy_version,template_version,channel_preferences,not_before,consent_basis,sensitive_preview_policy,created_at)
 SELECT gen_random_uuid(),b.booking_id,b.recipient_identity_id,p_refund,'BOOKING_REFUND_CONFIRMED','booking-refund-confirmed:'||p_refund::text,
 true,'TRANSACTIONAL_BOOKING','booking-refund-transport-blocked-v1','booking-refund-confirmed-v1',
 '{"PUSH":false,"EMAIL":false,"SMS":false}'::jsonb,clock_timestamp(),'TRANSACTIONAL_NECESSITY','GENERIC_ONLY',clock_timestamp()
 FROM apgic_live_refund_notice_basis(p_refund) b
 ON CONFLICT(refund_request_id) WHERE refund_request_id IS NOT NULL DO NOTHING;
END;
$$;
CREATE FUNCTION apgic_live_refund_notice_after_effect() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 PERFORM apgic_record_live_refund_notice(NEW.refund_request_id);
 RETURN NEW;
END;
$$;
CREATE TRIGGER live_refund_notice_after_effect AFTER INSERT ON refund_effects
 FOR EACH ROW EXECUTE FUNCTION apgic_live_refund_notice_after_effect();
-- Historical verified refunds get the same idempotent internal intent, not
-- historical delivery timestamps or external sends.
SELECT apgic_record_live_refund_notice(r.id)
 FROM refund_requests r WHERE r.state='SUCCEEDED' AND r.booking_id IS NOT NULL;

-- No generic delivery row may turn the internal refund fact into an external
-- notification. Future certified transport requires an explicit migration.
CREATE FUNCTION apgic_live_refund_delivery_closed() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF EXISTS(SELECT 1 FROM notification_intents i WHERE i.id=NEW.intent_id AND i.purpose='BOOKING_REFUND_CONFIRMED')
 THEN RAISE EXCEPTION 'refund notification transport is not configured'; END IF;
 RETURN NEW;
END;
$$;
CREATE TRIGGER aa_live_refund_delivery_closed BEFORE INSERT OR UPDATE OF intent_id ON notification_deliveries
 FOR EACH ROW EXECUTE FUNCTION apgic_live_refund_delivery_closed();
