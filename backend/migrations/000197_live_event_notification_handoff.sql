-- Canonical NotificationIntent handoff for exact live-event lifecycle facts.
-- Existing outbox and reminder planner remain owners; no external transport
-- becomes configured, no new payment or service authority is introduced.
ALTER TABLE notification_intents ADD COLUMN live_event_id uuid REFERENCES live_events(id),
 ADD COLUMN live_event_registration_id uuid REFERENCES live_event_registrations(id),
 ADD COLUMN live_event_registration_at timestamptz,
 ADD COLUMN live_event_reminder_id uuid REFERENCES live_event_reminder_intents(id),
 ADD COLUMN live_event_refund_request_id uuid REFERENCES refund_requests(id);
ALTER TABLE notification_intents DROP CONSTRAINT notification_resource_scope;
ALTER TABLE notification_intents ADD CONSTRAINT notification_resource_scope CHECK (
 (live_event_id IS NULL AND live_event_registration_id IS NULL AND live_event_registration_at IS NULL AND live_event_reminder_id IS NULL AND live_event_refund_request_id IS NULL
  AND purpose NOT IN ('LIVE_EVENT_REGISTERED','LIVE_EVENT_REMINDER','LIVE_EVENT_CANCELLED','LIVE_EVENT_REFUND_REQUESTED','LIVE_EVENT_REFUND_CONFIRMED')
  AND ((booking_id IS NOT NULL AND waitlist_id IS NULL AND waitlist_notice_at IS NULL AND store_lifecycle_event_id IS NULL AND purpose NOT IN ('WAITLIST_AVAILABLE','STORE_SUBSCRIPTION_GRACE','STORE_SUBSCRIPTION_HOLD','STORE_SUBSCRIPTION_EXPIRED'))
  OR (booking_id IS NULL AND waitlist_id IS NOT NULL AND waitlist_notice_at IS NOT NULL AND store_lifecycle_event_id IS NULL AND purpose='WAITLIST_AVAILABLE')
  OR (booking_id IS NULL AND waitlist_id IS NULL AND waitlist_notice_at IS NULL AND store_lifecycle_event_id IS NOT NULL AND purpose IN ('STORE_SUBSCRIPTION_GRACE','STORE_SUBSCRIPTION_HOLD','STORE_SUBSCRIPTION_EXPIRED'))))
 OR (live_event_id IS NOT NULL AND booking_id IS NULL AND waitlist_id IS NULL AND waitlist_notice_at IS NULL AND store_lifecycle_event_id IS NULL AND refund_request_id IS NULL
  AND ((purpose IN ('LIVE_EVENT_REGISTERED','LIVE_EVENT_CANCELLED') AND live_event_registration_id IS NOT NULL AND live_event_registration_at IS NOT NULL AND live_event_reminder_id IS NULL AND live_event_refund_request_id IS NULL)
    OR (purpose='LIVE_EVENT_REMINDER' AND live_event_registration_id IS NOT NULL AND live_event_registration_at IS NOT NULL AND live_event_reminder_id IS NOT NULL AND live_event_refund_request_id IS NULL)
    OR (purpose IN ('LIVE_EVENT_REFUND_REQUESTED','LIVE_EVENT_REFUND_CONFIRMED') AND live_event_registration_id IS NULL AND live_event_registration_at IS NULL AND live_event_reminder_id IS NULL AND live_event_refund_request_id IS NOT NULL))));
CREATE INDEX notification_live_event_buyer_idx ON notification_intents(live_event_id,recipient_identity_id,created_at,id) WHERE live_event_id IS NOT NULL;

CREATE FUNCTION apgic_live_event_notice_key(p_purpose text,p_registration uuid,p_registration_at timestamptz,p_reminder uuid,p_refund uuid)
RETURNS text LANGUAGE sql IMMUTABLE AS $$
 SELECT CASE
  WHEN p_purpose IN ('LIVE_EVENT_REGISTERED','LIVE_EVENT_CANCELLED') THEN lower(p_purpose)||':'||p_registration::text||':'||(extract(epoch FROM p_registration_at)*1000000)::bigint::text
  WHEN p_purpose='LIVE_EVENT_REMINDER' THEN 'live-event-reminder-notice:'||p_reminder::text
  WHEN p_purpose IN ('LIVE_EVENT_REFUND_REQUESTED','LIVE_EVENT_REFUND_CONFIRMED') THEN lower(p_purpose)||':'||p_refund::text
 END;
$$;

-- Exact refund policy + signed original capture; confirmed notice additionally
-- requires the original independently verified reversal receipt and ledger.
CREATE FUNCTION apgic_live_event_notice_refund_basis(p_refund uuid,p_confirmed boolean)
RETURNS TABLE(event_id uuid,recipient_identity_id uuid,hold_id uuid) LANGUAGE sql STABLE AS $$
 SELECT h.event_id,h.buyer_identity_id,h.id
 FROM refund_requests r JOIN orders o ON o.id=r.order_id
 JOIN live_event_seat_holds h ON h.id=o.live_event_hold_id AND h.buyer_identity_id=o.direct_buyer_identity_id
 JOIN payment_attempts pa ON pa.id=r.original_payment_attempt_id AND pa.order_id=o.id AND pa.state='SUCCEEDED'
 JOIN payment_routing_decisions route ON route.id=pa.routing_decision_id AND route.provider_config_id=r.original_provider_config_id
 JOIN payment_provider_config_versions cfg ON cfg.id=route.provider_config_id
 JOIN connector_instances provider ON provider.id=cfg.provider_instance_id AND provider.provider_kind='TBANK'
 WHERE r.id=p_refund AND r.booking_id IS NULL AND r.amount_minor=pa.amount_minor AND pa.currency=r.currency
 AND ((r.policy_version='live-event-late-capture-v1' AND r.reason_code='CAPTURE_AFTER_LIVE_SEAT_CLOSED' AND h.state IN ('EXPIRED','CANCELLED')
       AND NOT EXISTS(SELECT 1 FROM live_event_registrations reg WHERE reg.payment_order_id=o.id))
  OR (r.policy_version='live-event-organizer-cancellation-v1' AND r.reason_code='ORGANIZER_CANCELLED_BEFORE_SERVICE'
       AND h.state='CONSUMED' AND EXISTS(SELECT 1 FROM live_events e JOIN live_event_registrations reg ON reg.event_id=e.id AND reg.payment_order_id=o.id
        WHERE e.id=h.event_id AND e.state='CANCELLED' AND reg.identity_id=h.buyer_identity_id)))
 AND apgic_live_event_capture_proven(o.id)
 AND ((NOT p_confirmed AND r.state IN ('REQUESTED','SENT','PENDING','AMBIGUOUS','FAILED_TERMINAL'))
   OR (p_confirmed AND r.state='SUCCEEDED' AND EXISTS(
    SELECT 1 FROM refund_effects effect JOIN payment_webhook_receipts w ON w.id=effect.receipt_id AND w.signature_verified AND w.provider_instance_id=provider.id
    JOIN ledger_entries reversal ON reversal.id=effect.ledger_entry_id AND reversal.amount_minor=r.amount_minor AND reversal.currency=r.currency
      AND reversal.provider_evidence_ref=effect.provider_evidence_ref AND reversal.economic_event_ref='refund/'||r.id::text
    JOIN payment_effects pe ON pe.attempt_id=pa.id AND pe.effect_kind='CAPTURED'
    JOIN ledger_entries original ON original.id=pe.ledger_entry_id AND original.amount_minor=o.amount_minor AND original.currency=o.currency
    WHERE effect.refund_request_id=r.id AND effect.provider_evidence_ref=r.provider_evidence_ref AND r.provider_reference=pa.provider_reference
      AND r.provider_evidence_ref='tbank/refunded/'||split_part(pa.provider_reference,'/',2)||'/'||split_part(pa.provider_reference,'/',3)
      AND reversal.debit_account_ref=original.credit_account_ref AND reversal.credit_account_ref=original.debit_account_ref)));
$$;
CREATE FUNCTION apgic_live_event_notice_basis(p_event uuid,p_registration uuid,p_registration_at timestamptz,p_reminder uuid,p_refund uuid,p_purpose text)
RETURNS TABLE(recipient_identity_id uuid,hold_id uuid) LANGUAGE sql VOLATILE AS $$
 SELECT r.identity_id,o.live_event_hold_id FROM live_event_registrations r JOIN live_events e ON e.id=r.event_id
 LEFT JOIN orders o ON o.id=r.payment_order_id
 WHERE e.id=p_event AND r.id=p_registration AND r.registered_at=p_registration_at AND p_refund IS NULL
  AND (e.price_minor=0 AND r.payment_order_id IS NULL OR e.price_minor>0 AND apgic_live_event_capture_proven(r.payment_order_id))
  AND ((p_purpose='LIVE_EVENT_REGISTERED' AND p_reminder IS NULL AND r.state='REGISTERED' AND e.state IN ('PUBLISHED','LIVE','COMPLETED') AND apgic_live_registration_has_access(r.id))
   OR (p_purpose='LIVE_EVENT_REMINDER' AND r.state='REGISTERED' AND apgic_live_registration_has_access(r.id) AND e.state IN ('PUBLISHED','LIVE') AND e.ends_at>clock_timestamp()
      AND NOT EXISTS(SELECT 1 FROM live_event_bans ban WHERE ban.event_id=e.id AND ban.identity_id=r.identity_id)
      AND EXISTS(SELECT 1 FROM live_event_reminder_intents n WHERE n.id=p_reminder AND n.event_id=e.id AND n.registration_id=r.id AND n.registration_at=r.registered_at AND n.state='QUEUED' AND n.due_at<=clock_timestamp()
        AND clock_timestamp()<CASE n.code WHEN 'AT_START' THEN e.ends_at ELSE e.starts_at END))
   OR (p_purpose='LIVE_EVENT_CANCELLED' AND p_reminder IS NULL AND e.state='CANCELLED' AND r.registered_at<=e.updated_at AND (r.cancelled_at IS NULL OR r.cancelled_at>=e.updated_at)))
  AND NOT apgic_account_restricted(r.identity_id)
  AND NOT EXISTS(SELECT 1 FROM delete_account_requests d WHERE d.identity_id=r.identity_id AND d.state<>'REQUESTED')
 UNION ALL
 SELECT b.recipient_identity_id,b.hold_id FROM apgic_live_event_notice_refund_basis(p_refund,p_purpose='LIVE_EVENT_REFUND_CONFIRMED') b
 WHERE b.event_id=p_event AND p_registration IS NULL AND p_registration_at IS NULL AND p_reminder IS NULL
  AND p_purpose IN ('LIVE_EVENT_REFUND_REQUESTED','LIVE_EVENT_REFUND_CONFIRMED')
  AND NOT apgic_account_restricted(b.recipient_identity_id)
  AND NOT EXISTS(SELECT 1 FROM delete_account_requests d WHERE d.identity_id=b.recipient_identity_id AND d.state<>'REQUESTED');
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


CREATE FUNCTION apgic_record_live_event_notice(p_event uuid,p_registration uuid,p_registration_at timestamptz,p_reminder uuid,p_refund uuid,p_purpose text)
RETURNS void LANGUAGE plpgsql AS $$
BEGIN
 INSERT INTO notification_intents(id,recipient_identity_id,live_event_id,live_event_registration_id,live_event_registration_at,live_event_reminder_id,live_event_refund_request_id,purpose,idempotency_key,
 transactional,data_class,channel_policy_version,template_version,channel_preferences,not_before,consent_basis,sensitive_preview_policy,created_at)
 SELECT gen_random_uuid(),b.recipient_identity_id,p_event,p_registration,p_registration_at,p_reminder,p_refund,p_purpose,
 apgic_live_event_notice_key(p_purpose,p_registration,p_registration_at,p_reminder,p_refund),
 true,'TRANSACTIONAL_LIVE_EVENT','live-event-transport-blocked-v1','live-event-notification-v1','{"PUSH":false,"EMAIL":false,"SMS":false}'::jsonb,
 clock_timestamp(),'TRANSACTIONAL_NECESSITY','GENERIC_ONLY',clock_timestamp()
 FROM apgic_live_event_notice_basis(p_event,p_registration,p_registration_at,p_reminder,p_refund,p_purpose) b
 ON CONFLICT(idempotency_key) DO NOTHING;
END;
$$;
CREATE FUNCTION apgic_live_event_registration_notice() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF NEW.state='REGISTERED' THEN
  PERFORM apgic_record_live_event_notice(NEW.event_id,NEW.id,NEW.registered_at,NULL,NULL,'LIVE_EVENT_REGISTERED');
 END IF;
 RETURN NEW;
END;
$$;
CREATE TRIGGER live_event_registration_notice AFTER INSERT OR UPDATE OF state,registered_at ON live_event_registrations
 FOR EACH ROW EXECUTE FUNCTION apgic_live_event_registration_notice();
CREATE FUNCTION apgic_live_event_reminder_notice() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF NEW.state='QUEUED' AND OLD.state='PENDING' THEN
  PERFORM apgic_record_live_event_notice(NEW.event_id,NEW.registration_id,NEW.registration_at,NEW.id,NULL,'LIVE_EVENT_REMINDER');
 END IF;
 RETURN NEW;
END;
$$;
CREATE TRIGGER live_event_reminder_notice AFTER UPDATE OF state ON live_event_reminder_intents
 FOR EACH ROW EXECUTE FUNCTION apgic_live_event_reminder_notice();
CREATE FUNCTION apgic_live_event_cancel_notice() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF NEW.state='CANCELLED' AND OLD.state<>'CANCELLED' THEN
  PERFORM apgic_record_live_event_notice(NEW.id,r.id,r.registered_at,NULL,NULL,'LIVE_EVENT_CANCELLED')
   FROM live_event_registrations r WHERE r.event_id=NEW.id AND r.state='REGISTERED';
 END IF;
 RETURN NEW;
END;
$$;
CREATE TRIGGER live_event_zz_cancel_notice AFTER UPDATE OF state ON live_events
 FOR EACH ROW EXECUTE FUNCTION apgic_live_event_cancel_notice();
CREATE FUNCTION apgic_live_event_refund_notice() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE refund_id uuid; purpose text;
BEGIN
 IF TG_TABLE_NAME='refund_effects' THEN refund_id:=NEW.refund_request_id; purpose:='LIVE_EVENT_REFUND_CONFIRMED';
 ELSE refund_id:=NEW.id; purpose:='LIVE_EVENT_REFUND_REQUESTED'; END IF;
 PERFORM apgic_record_live_event_notice(b.event_id,NULL,NULL,NULL,refund_id,purpose)
 FROM apgic_live_event_notice_refund_basis(refund_id,purpose='LIVE_EVENT_REFUND_CONFIRMED') b;
 RETURN NEW;
END;
$$;
CREATE TRIGGER live_event_refund_request_notice AFTER INSERT ON refund_requests
 FOR EACH ROW EXECUTE FUNCTION apgic_live_event_refund_notice();
CREATE TRIGGER live_event_refund_effect_notice AFTER INSERT ON refund_effects
 FOR EACH ROW EXECUTE FUNCTION apgic_live_event_refund_notice();

-- Recover only exact existing authoritative lifecycle evidence; never
-- manufacture historical delivery timestamps or replay external sends.
SELECT apgic_record_live_event_notice(r.event_id,r.id,r.registered_at,NULL,NULL,'LIVE_EVENT_REGISTERED')
 FROM live_event_registrations r JOIN live_events e ON e.id=r.event_id
 WHERE r.state='REGISTERED' AND e.state IN ('PUBLISHED','LIVE');
SELECT apgic_record_live_event_notice(r.event_id,r.id,r.registered_at,NULL,NULL,'LIVE_EVENT_CANCELLED')
 FROM live_event_registrations r JOIN live_events e ON e.id=r.event_id WHERE e.state='CANCELLED';
SELECT apgic_record_live_event_notice(n.event_id,n.registration_id,n.registration_at,n.id,NULL,'LIVE_EVENT_REMINDER')
 FROM live_event_reminder_intents n JOIN live_events e ON e.id=n.event_id
 WHERE n.state='QUEUED' AND e.state IN ('PUBLISHED','LIVE') AND e.ends_at>clock_timestamp();
SELECT apgic_record_live_event_notice(h.event_id,NULL,NULL,NULL,r.id,
 CASE WHEN r.state='SUCCEEDED' THEN 'LIVE_EVENT_REFUND_CONFIRMED' ELSE 'LIVE_EVENT_REFUND_REQUESTED' END)
 FROM refund_requests r JOIN orders o ON o.id=r.order_id JOIN live_event_seat_holds h ON h.id=o.live_event_hold_id;

-- Historical facts can be recovered by current owner; invalidated reminders
-- never masquerade as fresh. No delivery timestamps or provider success.
CREATE FUNCTION apgic_live_event_notices(p_event uuid,p_actor uuid,p_hold uuid)
RETURNS jsonb LANGUAGE sql VOLATILE AS $$
 SELECT coalesce(jsonb_agg(jsonb_strip_nulls(jsonb_build_object('purpose',q.purpose,'created_at',q.created_at,'state','TRANSPORT_NOT_CONFIGURED','reminder_code',q.code))
 ORDER BY q.created_at,q.id),'[]'::jsonb)
 FROM (
  SELECT i.id,i.purpose,i.created_at,n.code FROM notification_intents i
  LEFT JOIN live_event_reminder_intents n ON n.id=i.live_event_reminder_id
  JOIN LATERAL apgic_live_event_notice_basis(i.live_event_id,i.live_event_registration_id,i.live_event_registration_at,i.live_event_reminder_id,i.live_event_refund_request_id,i.purpose) b ON b.recipient_identity_id=i.recipient_identity_id
  WHERE i.live_event_id=p_event AND i.recipient_identity_id=p_actor AND b.hold_id IS NOT DISTINCT FROM p_hold
  ORDER BY i.created_at DESC,i.id LIMIT 12
 ) q;
$$;
-- Future transport must implement event-specific preference, revocation and
-- dispatch revalidation before relaxing this guard. Generic booking/SMTP push
-- cannot ever physically send these intents today, including stale reminders.
CREATE FUNCTION apgic_live_event_notice_delivery_closed() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF EXISTS(SELECT 1 FROM notification_intents i WHERE i.id=NEW.intent_id AND i.live_event_id IS NOT NULL)
 THEN RAISE EXCEPTION 'live event notification transport is not configured'; END IF;
 RETURN NEW;
END;
$$;
CREATE TRIGGER aa_live_event_notice_delivery_closed BEFORE INSERT OR UPDATE OF intent_id ON notification_deliveries
 FOR EACH ROW EXECUTE FUNCTION apgic_live_event_notice_delivery_closed();
