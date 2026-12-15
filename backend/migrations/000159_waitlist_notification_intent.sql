-- Immutable notification history must not prevent waitlist revocation.
ALTER TABLE notification_intents ALTER COLUMN booking_id DROP NOT NULL,
 ADD COLUMN waitlist_id uuid,
 ADD COLUMN waitlist_notice_at timestamptz,
 ADD CONSTRAINT notification_resource_scope CHECK (
 (booking_id IS NOT NULL AND waitlist_id IS NULL AND waitlist_notice_at IS NULL AND purpose<>'WAITLIST_AVAILABLE')
 OR (booking_id IS NULL AND waitlist_id IS NOT NULL AND waitlist_notice_at IS NOT NULL AND purpose='WAITLIST_AVAILABLE'));
CREATE UNIQUE INDEX notification_waitlist_notice_unique ON notification_intents(waitlist_id,waitlist_notice_at)
 WHERE waitlist_id IS NOT NULL;
CREATE OR REPLACE FUNCTION apgic_notification_intent_policy_guard()
RETURNS trigger
LANGUAGE plpgsql
AS $$
DECLARE
  booking_client uuid;
  booking_specialist uuid;
  preference client_waitlist%ROWTYPE;
BEGIN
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

