-- Existing NotificationIntent owner, exact signed, applied subscription
-- lifecycle evidence. No transport is certified for this notice yet.
ALTER TABLE notification_intents ADD COLUMN store_lifecycle_event_id uuid REFERENCES store_subscription_lifecycle_events(id);
ALTER TABLE notification_intents DROP CONSTRAINT notification_resource_scope;
ALTER TABLE notification_intents ADD CONSTRAINT notification_resource_scope CHECK (
 (booking_id IS NOT NULL AND waitlist_id IS NULL AND waitlist_notice_at IS NULL AND store_lifecycle_event_id IS NULL AND purpose NOT IN ('WAITLIST_AVAILABLE','STORE_SUBSCRIPTION_GRACE','STORE_SUBSCRIPTION_HOLD','STORE_SUBSCRIPTION_EXPIRED'))
 OR (booking_id IS NULL AND waitlist_id IS NOT NULL AND waitlist_notice_at IS NOT NULL AND store_lifecycle_event_id IS NULL AND purpose='WAITLIST_AVAILABLE')
 OR (booking_id IS NULL AND waitlist_id IS NULL AND waitlist_notice_at IS NULL AND store_lifecycle_event_id IS NOT NULL AND purpose IN ('STORE_SUBSCRIPTION_GRACE','STORE_SUBSCRIPTION_HOLD','STORE_SUBSCRIPTION_EXPIRED')));
CREATE UNIQUE INDEX notification_store_lifecycle_notice_unique ON notification_intents(store_lifecycle_event_id)
 WHERE store_lifecycle_event_id IS NOT NULL;

CREATE FUNCTION apgic_store_subscription_notice_basis(p_event uuid)
RETURNS TABLE(recipient_identity_id uuid, purpose text) LANGUAGE sql STABLE AS $$
 SELECT e.identity_id,CASE e.event_type WHEN 'GRACE_STARTED' THEN 'STORE_SUBSCRIPTION_GRACE' WHEN 'HOLD_STARTED' THEN 'STORE_SUBSCRIPTION_HOLD' ELSE 'STORE_SUBSCRIPTION_EXPIRED' END
 FROM store_subscription_lifecycle_events e
 JOIN store_entitlements t ON t.id=e.entitlement_id AND t.identity_id=e.identity_id AND t.kind='SUBSCRIPTION'
 JOIN store_transaction_verifications v ON v.id=t.verification_id AND v.identity_id=t.identity_id AND v.provider_instance_id=e.provider_instance_id
 JOIN store_lifecycle_effects f ON f.lifecycle_event_id=e.id AND f.applied_at=e.occurred_at AND f.ledger_effect='NONE' AND f.ledger_entry_id IS NULL
 JOIN store_subscription_projections p ON p.last_event_id=e.id AND p.entitlement_id=e.entitlement_id AND p.identity_id=e.identity_id
  AND p.provider_instance_id=e.provider_instance_id AND p.subscription_ref=e.subscription_ref AND p.last_provider_sequence=e.provider_sequence
 JOIN connector_delivery_receipts r ON r.connector_instance_id=e.provider_instance_id AND r.external_event_id=e.provider_event_id
   AND r.stream_id='store-subscription/'||t.id::text AND r.state IN ('READY','APPLIED')
   AND r.payload->>'entitlement_id'=t.id::text AND r.payload->>'original_transaction_id'=v.external_transaction_id
   AND r.payload->>'external_transaction_id'=e.external_transaction_id AND r.payload->>'subscription_ref'=e.subscription_ref
   AND r.payload->>'provider_sequence'=e.provider_sequence::text AND r.payload->>'event_type'=e.event_type
   AND r.payload->>'provider_evidence_ref'=e.provider_evidence_ref
   AND (r.payload->>'occurred_at')::timestamptz=e.occurred_at
 WHERE e.id=p_event AND e.event_type IN ('GRACE_STARTED','HOLD_STARTED','EXPIRED')
   AND e.amount_minor IS NULL AND e.currency IS NULL AND e.ledger_entry_id IS NULL
   AND f.entitlement_effect=CASE e.event_type WHEN 'EXPIRED' THEN 'EXPIRE' ELSE 'KEEP' END
   AND apgic_store_subscription_access_status(t.id)=CASE e.event_type WHEN 'GRACE_STARTED' THEN 'GRACE' WHEN 'HOLD_STARTED' THEN 'HOLD' ELSE 'EXPIRED' END
   AND NOT apgic_account_restricted(e.identity_id)
   AND NOT EXISTS(SELECT 1 FROM delete_account_requests d WHERE d.identity_id=e.identity_id AND d.state<>'REQUESTED');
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


-- Trigger only after the canonical projection and effect exist. Unsigned
-- historical/database-only observations do not create a notice. No backfill
-- is performed for old provider evidence without a signed connector receipt.
CREATE FUNCTION apgic_store_subscription_notice_after_projection() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 INSERT INTO notification_intents(id,recipient_identity_id,store_lifecycle_event_id,purpose,idempotency_key,
 transactional,data_class,channel_policy_version,template_version,channel_preferences,not_before,consent_basis,sensitive_preview_policy,created_at)
 SELECT gen_random_uuid(),b.recipient_identity_id,NEW.last_event_id,b.purpose,'store-subscription-notice:'||NEW.last_event_id::text,
 true,'TRANSACTIONAL_SUBSCRIPTION','store-subscription-transport-blocked-v1','store-subscription-lifecycle-v1',
 '{"PUSH":false,"EMAIL":false,"SMS":false}'::jsonb,clock_timestamp(),'TRANSACTIONAL_NECESSITY','GENERIC_ONLY',clock_timestamp()
 FROM apgic_store_subscription_notice_basis(NEW.last_event_id) b
 ON CONFLICT(store_lifecycle_event_id) WHERE store_lifecycle_event_id IS NOT NULL DO NOTHING;
 RETURN NEW;
END;
$$;
CREATE TRIGGER store_subscription_notice_after_projection AFTER INSERT OR UPDATE ON store_subscription_projections
 FOR EACH ROW EXECUTE FUNCTION apgic_store_subscription_notice_after_projection();

CREATE FUNCTION apgic_store_subscription_notice_delivery_closed() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF EXISTS(SELECT 1 FROM notification_intents i WHERE i.id=NEW.intent_id AND i.store_lifecycle_event_id IS NOT NULL)
 THEN RAISE EXCEPTION 'subscription notification transport is not configured'; END IF;
 RETURN NEW;
END;
$$;
CREATE TRIGGER aa_store_subscription_notice_delivery_closed BEFORE INSERT OR UPDATE OF intent_id ON notification_deliveries
 FOR EACH ROW EXECUTE FUNCTION apgic_store_subscription_notice_delivery_closed();
