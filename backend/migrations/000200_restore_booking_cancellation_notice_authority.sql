-- Restore original canonical specialist cancellation recipient lost in later guard replacements.
-- Retain all latest live event, subscription, waitlist and generic booking conditions.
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
