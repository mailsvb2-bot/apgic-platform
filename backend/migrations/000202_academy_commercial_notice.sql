-- Academy lifecycle handoff to the EXISTING NotificationIntent owner.
-- This records in-app auditable notices, not external delivery or entitlement authority.
ALTER TABLE notification_intents ADD COLUMN academy_order_id uuid REFERENCES orders(id),
 ADD COLUMN academy_refund_request_id uuid REFERENCES refund_requests(id);
ALTER TABLE notification_intents DROP CONSTRAINT notification_resource_scope;
ALTER TABLE notification_intents ADD CONSTRAINT notification_resource_scope CHECK (
 (academy_order_id IS NULL AND academy_refund_request_id IS NULL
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
    OR (purpose='ACADEMY_REFUND_CONFIRMED' AND academy_refund_request_id IS NOT NULL))));
CREATE UNIQUE INDEX notification_academy_order_purpose_unique ON notification_intents(academy_order_id,purpose)
 WHERE academy_order_id IS NOT NULL;
CREATE INDEX notification_academy_buyer_order_idx ON notification_intents(recipient_identity_id,academy_order_id,created_at,id)
 WHERE academy_order_id IS NOT NULL;

-- Only the immutable course/order, original routed attempt and signed bank
-- receipt/effect/ledger graph can establish a commercial notice.
CREATE FUNCTION apgic_academy_order_notice_basis(p_order uuid,p_refund uuid,p_purpose text)
RETURNS TABLE(recipient_identity_id uuid) LANGUAGE sql STABLE AS $$
 SELECT DISTINCT o.direct_buyer_identity_id FROM orders o
 JOIN academy_courses course ON o.offer_ref='academy/course/'||course.id::text AND course.product_id=o.product_id
 JOIN payment_attempts pa ON pa.order_id=o.id AND pa.amount_minor=o.amount_minor AND pa.currency=o.currency
 JOIN payment_routing_decisions route ON route.id=pa.routing_decision_id AND route.order_id=o.id
 JOIN payment_provider_config_versions cfg ON cfg.id=route.provider_config_id
 JOIN connector_instances provider ON provider.id=cfg.provider_instance_id AND provider.provider_kind='TBANK'
 WHERE o.id=p_order AND o.booking_id IS NULL AND o.live_event_hold_id IS NULL AND o.direct_buyer_identity_id IS NOT NULL
   AND o.currency='RUB' AND route.selected_rail_code='APGIC_PAYMENT_PROVIDER' AND route.selected_method_code='BANK_CARD'
   AND NOT apgic_account_restricted(o.direct_buyer_identity_id)
   AND NOT EXISTS(SELECT 1 FROM delete_account_requests d WHERE d.identity_id=o.direct_buyer_identity_id AND d.state<>'REQUESTED')
   AND ((p_purpose='ACADEMY_ORDER_CREATED' AND p_refund IS NULL)
    OR (p_purpose IN ('ACADEMY_PAYMENT_CONFIRMED','ACADEMY_ACCESS_GRANTED','ACADEMY_REFUND_CONFIRMED')
     AND pa.state='SUCCEEDED' AND pa.provider_reference ~ '^tbank/[^/]+/[^/]+$'
     AND EXISTS(SELECT 1 FROM store_transaction_verifications sv
      JOIN payment_effects pe ON pe.id=sv.payment_effect_id AND pe.attempt_id=pa.id AND pe.effect_kind='CAPTURED'
      JOIN payment_webhook_receipts w ON w.id=pe.receipt_id AND w.signature_verified AND w.provider_instance_id=provider.id
      JOIN ledger_entries original ON original.id=pe.ledger_entry_id AND original.id=sv.ledger_entry_id
       AND original.amount_minor=o.amount_minor AND original.currency=o.currency
      WHERE sv.order_id=o.id AND sv.payment_attempt_id=pa.id AND sv.identity_id=o.direct_buyer_identity_id
        AND sv.product_ref=o.product_id::text AND sv.entitlement_kind='ONE_TIME' AND sv.provider_instance_id=provider.id
        AND sv.external_transaction_id=pa.provider_reference AND sv.policy_snapshot_id IS NULL
        AND sv.provider_evidence_ref=pe.provider_evidence_ref AND original.provider_evidence_ref=pe.provider_evidence_ref
        AND pa.provider_evidence_ref=pe.provider_evidence_ref
        AND w.provider_event_id='tbank/captured/'||split_part(pa.provider_reference,'/',2)||'/'||split_part(pa.provider_reference,'/',3)
        AND pe.provider_evidence_ref='tbank/confirmed/'||split_part(pa.provider_reference,'/',2)||'/'||split_part(pa.provider_reference,'/',3)
        AND original.economic_event_ref='payment/'||pa.id::text AND original.correlation_id='order/'||o.id::text
        AND original.debit_account_ref='external-psp/tbank/'||split_part(pa.provider_reference,'/',2)
        AND original.credit_account_ref=o.payment_recipient_ref
        AND ((p_purpose='ACADEMY_PAYMENT_CONFIRMED' AND p_refund IS NULL)
          OR (p_purpose='ACADEMY_ACCESS_GRANTED' AND p_refund IS NULL AND EXISTS(
             SELECT 1 FROM store_entitlements t WHERE t.verification_id=sv.id AND t.identity_id=sv.identity_id
               AND t.product_ref=sv.product_ref AND t.kind='ONE_TIME' AND academy_entitlement_is_active(t.id)))
          OR (p_purpose='ACADEMY_REFUND_CONFIRMED' AND EXISTS(
             SELECT 1 FROM refund_requests r JOIN refund_effects effect ON effect.refund_request_id=r.id
             JOIN payment_webhook_receipts rw ON rw.id=effect.receipt_id AND rw.signature_verified AND rw.provider_instance_id=provider.id
             JOIN ledger_entries reversal ON reversal.id=effect.ledger_entry_id AND reversal.amount_minor=r.amount_minor AND reversal.currency=r.currency
             WHERE r.id=p_refund AND r.order_id=o.id AND r.booking_id IS NULL AND r.original_payment_attempt_id=pa.id
               AND r.original_provider_config_id=cfg.id AND r.state='SUCCEEDED' AND r.amount_minor=o.amount_minor AND r.currency=o.currency
               AND r.provider_reference=pa.provider_reference
               AND r.provider_evidence_ref='tbank/refunded/'||split_part(pa.provider_reference,'/',2)||'/'||split_part(pa.provider_reference,'/',3)
               AND effect.provider_evidence_ref=r.provider_evidence_ref AND rw.provider_event_id=r.provider_evidence_ref
               AND reversal.provider_evidence_ref=r.provider_evidence_ref AND reversal.economic_event_ref='refund/'||r.id::text
               AND reversal.correlation_id='order/'||o.id::text
               AND reversal.debit_account_ref=original.credit_account_ref AND reversal.credit_account_ref=original.debit_account_ref))))));
$$;
CREATE OR REPLACE FUNCTION apgic_notification_intent_policy_guard()
RETURNS trigger
LANGUAGE plpgsql
AS $$
DECLARE
  booking_client uuid;
  booking_specialist uuid;
  preference client_waitlist%ROWTYPE;
BEGIN
  IF NEW.academy_order_id IS NOT NULL THEN
    IF NEW.booking_id IS NOT NULL OR NEW.waitlist_id IS NOT NULL OR NEW.waitlist_notice_at IS NOT NULL
       OR NEW.refund_request_id IS NOT NULL OR NEW.store_lifecycle_event_id IS NOT NULL
       OR NEW.live_event_id IS NOT NULL OR NEW.live_event_registration_id IS NOT NULL
       OR NEW.live_event_registration_at IS NOT NULL OR NEW.live_event_reminder_id IS NOT NULL
       OR NEW.live_event_refund_request_id IS NOT NULL
       OR NEW.idempotency_key IS DISTINCT FROM 'academy-order-notice:'||NEW.academy_order_id::text||':'||NEW.purpose
       OR NEW.transactional IS DISTINCT FROM true OR NEW.data_class IS DISTINCT FROM 'TRANSACTIONAL_ACADEMY'
       OR NEW.channel_policy_version IS DISTINCT FROM 'academy-order-transport-blocked-v1'
       OR NEW.template_version IS DISTINCT FROM 'academy-order-notice-v1'
       OR NEW.channel_preferences IS DISTINCT FROM '{"PUSH":false,"EMAIL":false,"SMS":false}'::jsonb
       OR NEW.consent_basis IS DISTINCT FROM 'TRANSACTIONAL_NECESSITY'
       OR NEW.sensitive_preview_policy IS DISTINCT FROM 'GENERIC_ONLY'
       OR NOT EXISTS(SELECT 1 FROM apgic_academy_order_notice_basis(NEW.academy_order_id,NEW.academy_refund_request_id,NEW.purpose) b
          WHERE b.recipient_identity_id=NEW.recipient_identity_id)
    THEN RAISE EXCEPTION 'academy notice requires exact commercial evidence and blocked transport'; END IF;
    RETURN NEW;
  END IF;
  IF NEW.live_event_id IS NOT NULL THEN
    IF NEW.booking_id IS NOT NULL OR NEW.waitlist_id IS NOT NULL OR NEW.waitlist_notice_at IS NOT NULL
       OR NEW.refund_request_id IS NOT NULL OR NEW.store_lifecycle_event_id IS NOT NULL
       OR NEW.idempotency_key IS DISTINCT FROM apgic_live_event_notice_key(NEW.purpose,NEW.live_event_registration_id,NEW.live_event_registration_at,NEW.live_event_reminder_id,NEW.live_event_refund_request_id)
       OR NEW.transactional IS DISTINCT FROM true OR NEW.data_class IS DISTINCT FROM 'TRANSACTIONAL_LIVE_EVENT'
       OR NEW.channel_policy_version IS DISTINCT FROM 'live-event-transport-blocked-v1'
       OR NEW.template_version IS DISTINCT FROM 'live-event-notification-v1'
       OR NEW.channel_preferences IS DISTINCT FROM '{"PUSH":false,"EMAIL":false,"SMS":false}'::jsonb
       OR NEW.consent_basis IS DISTINCT FROM 'TRANSACTIONAL_NECESSITY'
       OR NEW.sensitive_preview_policy IS DISTINCT FROM 'GENERIC_ONLY'
       OR NOT EXISTS(SELECT 1 FROM apgic_live_event_notice_basis(NEW.live_event_id,NEW.live_event_registration_id,NEW.live_event_registration_at,NEW.live_event_reminder_id,NEW.live_event_refund_request_id,NEW.purpose) b
          WHERE b.recipient_identity_id=NEW.recipient_identity_id)
    THEN RAISE EXCEPTION 'event notice requires exact current/historical lifecycle authority and blocked transport'; END IF;
    RETURN NEW;
  END IF;
  IF NEW.store_lifecycle_event_id IS NOT NULL THEN
    IF NEW.booking_id IS NOT NULL OR NEW.waitlist_id IS NOT NULL OR NEW.waitlist_notice_at IS NOT NULL
       OR NEW.refund_request_id IS NOT NULL
       OR NEW.idempotency_key IS DISTINCT FROM 'store-subscription-notice:'||NEW.store_lifecycle_event_id::text
       OR NEW.transactional IS DISTINCT FROM true OR NEW.data_class IS DISTINCT FROM 'TRANSACTIONAL_SUBSCRIPTION'
       OR NEW.channel_policy_version IS DISTINCT FROM 'store-subscription-transport-blocked-v1'
       OR NEW.template_version IS DISTINCT FROM 'store-subscription-lifecycle-v1'
       OR NEW.channel_preferences IS DISTINCT FROM '{"PUSH":false,"EMAIL":false,"SMS":false}'::jsonb
       OR NEW.consent_basis IS DISTINCT FROM 'TRANSACTIONAL_NECESSITY'
       OR NEW.sensitive_preview_policy IS DISTINCT FROM 'GENERIC_ONLY'
       OR NOT EXISTS(SELECT 1 FROM apgic_store_subscription_notice_basis(NEW.store_lifecycle_event_id) b
          WHERE b.recipient_identity_id=NEW.recipient_identity_id AND b.purpose=NEW.purpose)
    THEN RAISE EXCEPTION 'subscription notice requires exact signed lifecycle and blocked transport'; END IF;
    RETURN NEW;
  END IF;
  IF NEW.waitlist_id IS NOT NULL THEN
    SELECT * INTO preference FROM client_waitlist WHERE id=NEW.waitlist_id FOR SHARE;
    IF NOT FOUND OR NEW.booking_id IS NOT NULL OR NEW.purpose<>'WAITLIST_AVAILABLE'
      OR NEW.recipient_identity_id IS DISTINCT FROM preference.identity_id
      OR NEW.waitlist_notice_at IS DISTINCT FROM preference.availability_notified_at
      OR NEW.waitlist_notice_at IS NULL
      OR NEW.expires_at IS NULL OR NEW.expires_at>preference.before_at
      OR NEW.expires_at<=clock_timestamp()
      OR NEW.channel_preferences IS DISTINCT FROM '{"PUSH":false,"EMAIL":true,"SMS":false}'::jsonb
      OR NEW.consent_basis IS DISTINCT FROM 'REQUESTED_WAITLIST'
      OR NEW.sensitive_preview_policy IS DISTINCT FROM 'GENERIC_ONLY'
      OR apgic_account_restricted(preference.identity_id)
      OR EXISTS(SELECT 1 FROM booking_reschedules WHERE id=preference.id)
    THEN RAISE EXCEPTION 'invalid waitlist notification scope'; END IF;
    RETURN NEW;
  END IF;
  SELECT b.client_identity_id, s.specialist_identity_id
  INTO booking_client, booking_specialist
  FROM bookings b JOIN booking_slots s ON s.id=b.slot_id
  WHERE b.id = NEW.booking_id;

  IF NOT FOUND THEN
    RAISE EXCEPTION 'NotificationIntent requires canonical Booking';
  END IF;

  IF NEW.recipient_identity_id IS NULL THEN
    NEW.recipient_identity_id := booking_client;
  ELSIF NEW.recipient_identity_id <> booking_client AND NOT (
    NEW.purpose='BOOKING_RESCHEDULED_SPECIALIST' AND NEW.recipient_identity_id=booking_specialist
    AND EXISTS (SELECT 1 FROM booking_reschedules revision
      WHERE revision.booking_id=NEW.booking_id
        AND NEW.idempotency_key='booking-rescheduled-specialist:'||revision.id::text)
  ) AND NOT (
    NEW.purpose='BOOKING_CANCELLED_SPECIALIST' AND NEW.recipient_identity_id=booking_specialist
    AND NEW.idempotency_key='admin-booking-cancelled-specialist:'||NEW.booking_id::text
    AND EXISTS(SELECT 1 FROM bookings WHERE id=NEW.booking_id AND state IN ('CANCELLED','EXPIRED'))
  ) THEN
    RAISE EXCEPTION 'NotificationIntent recipient must match canonical Booking client';
  END IF;

  NEW.template_version := COALESCE(NULLIF(btrim(NEW.template_version), ''), 'transactional-v1');
  NEW.channel_preferences := COALESCE(
    NEW.channel_preferences,
    '{"PUSH":true,"EMAIL":true,"SMS":false}'::jsonb
  );
  NEW.not_before := COALESCE(NEW.not_before, NEW.created_at);
  NEW.consent_basis := COALESCE(NULLIF(btrim(NEW.consent_basis), ''), 'TRANSACTIONAL_NECESSITY');
  NEW.sensitive_preview_policy := COALESCE(
    NULLIF(btrim(NEW.sensitive_preview_policy), ''),
    'GENERIC_ONLY'
  );

  IF NEW.transactional AND upper(NEW.consent_basis) = 'MARKETING' THEN
    RAISE EXCEPTION 'transactional NotificationIntent cannot inherit marketing consent';
  END IF;

  RETURN NEW;
END;
$$;

CREATE FUNCTION apgic_record_academy_order_notice(p_order uuid,p_refund uuid,p_purpose text) RETURNS void LANGUAGE plpgsql AS $$
BEGIN
 INSERT INTO notification_intents(id,recipient_identity_id,academy_order_id,academy_refund_request_id,purpose,idempotency_key,
 transactional,data_class,channel_policy_version,template_version,channel_preferences,not_before,consent_basis,sensitive_preview_policy,created_at)
 SELECT gen_random_uuid(),b.recipient_identity_id,p_order,p_refund,p_purpose,'academy-order-notice:'||p_order::text||':'||p_purpose,
 true,'TRANSACTIONAL_ACADEMY','academy-order-transport-blocked-v1','academy-order-notice-v1',
 '{"PUSH":false,"EMAIL":false,"SMS":false}'::jsonb,clock_timestamp(),'TRANSACTIONAL_NECESSITY','GENERIC_ONLY',clock_timestamp()
 FROM apgic_academy_order_notice_basis(p_order,p_refund,p_purpose) b
 ON CONFLICT(academy_order_id,purpose) WHERE academy_order_id IS NOT NULL DO NOTHING;
END;
$$;

CREATE FUNCTION apgic_academy_order_notice_after_attempt() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 PERFORM apgic_record_academy_order_notice(NEW.order_id,NULL,'ACADEMY_ORDER_CREATED');
 RETURN NEW;
END $$;
CREATE TRIGGER academy_order_notice_after_attempt AFTER INSERT ON payment_attempts
 FOR EACH ROW EXECUTE FUNCTION apgic_academy_order_notice_after_attempt();
CREATE FUNCTION apgic_academy_order_notice_after_verification() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 PERFORM apgic_record_academy_order_notice(NEW.order_id,NULL,'ACADEMY_PAYMENT_CONFIRMED');
 RETURN NEW;
END $$;
CREATE TRIGGER academy_order_notice_after_verification AFTER INSERT ON store_transaction_verifications
 FOR EACH ROW EXECUTE FUNCTION apgic_academy_order_notice_after_verification();
CREATE FUNCTION apgic_academy_order_notice_after_entitlement() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE order_id uuid;
BEGIN
 SELECT v.order_id INTO order_id FROM store_transaction_verifications v WHERE v.id=NEW.verification_id;
 IF NEW.kind='ONE_TIME' AND NEW.state='ACTIVE' AND order_id IS NOT NULL THEN
  PERFORM apgic_record_academy_order_notice(order_id,NULL,'ACADEMY_ACCESS_GRANTED');
 END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER academy_order_notice_after_entitlement AFTER INSERT ON store_entitlements
 FOR EACH ROW EXECUTE FUNCTION apgic_academy_order_notice_after_entitlement();
CREATE FUNCTION apgic_academy_order_notice_after_refund() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE order_id uuid;
BEGIN
 SELECT r.order_id INTO order_id FROM refund_requests r WHERE r.id=NEW.refund_request_id;
 IF order_id IS NOT NULL THEN
  PERFORM apgic_record_academy_order_notice(order_id,NEW.refund_request_id,'ACADEMY_REFUND_CONFIRMED');
 END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER academy_order_notice_after_refund AFTER INSERT ON refund_effects
 FOR EACH ROW EXECUTE FUNCTION apgic_academy_order_notice_after_refund();
CREATE FUNCTION apgic_academy_order_notice_delivery_closed() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF EXISTS(SELECT 1 FROM notification_intents i WHERE i.id=NEW.intent_id AND i.academy_order_id IS NOT NULL)
 THEN RAISE EXCEPTION 'academy commercial notification transport is not configured'; END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER aa_academy_order_notice_delivery_closed BEFORE INSERT OR UPDATE OF intent_id ON notification_deliveries
 FOR EACH ROW EXECUTE FUNCTION apgic_academy_order_notice_delivery_closed();
