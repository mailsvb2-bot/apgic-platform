CREATE OR REPLACE FUNCTION apgic_notification_intent_policy_guard()
RETURNS trigger
LANGUAGE plpgsql
AS $$
DECLARE
  booking_client uuid;
  booking_specialist uuid;
BEGIN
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


-- Cancellation is projected by the existing calendar job owner, with immutable prior acknowledgement.
CREATE FUNCTION apgic_enqueue_cancelled_calendar(p_booking uuid)
RETURNS integer LANGUAGE plpgsql AS $$
DECLARE n integer;
BEGIN
 PERFORM 1 FROM bookings WHERE id=p_booking AND state IN ('CANCELLED','EXPIRED') FOR UPDATE;
 IF NOT FOUND THEN RAISE EXCEPTION 'calendar cancellation requires terminal booking'; END IF;
 IF EXISTS(SELECT 1 FROM calendar_sync_jobs WHERE booking_id=p_booking AND idempotency_key LIKE 'calendar-cancel:%') THEN RETURN 0; END IF;
 IF NOT apgic_reschedule_calendar_ready(p_booking) THEN RAISE EXCEPTION 'calendar projection is not settled'; END IF;
 INSERT INTO calendar_sync_jobs
   (id,booking_id,booking_version,provider_instance_id,target_ref,idempotency_key,state,provider_event_ref,created_at,updated_at)
 SELECT gen_random_uuid(),j.booking_id,j.booking_version+1,j.provider_instance_id,j.target_ref,
   'calendar-cancel:'||p_booking::text||':'||j.id::text,'PENDING',j.provider_event_ref,clock_timestamp(),clock_timestamp()
 FROM calendar_sync_jobs j WHERE j.booking_id=p_booking
 AND NOT EXISTS(SELECT 1 FROM calendar_sync_jobs newer WHERE newer.booking_id=j.booking_id
   AND newer.provider_instance_id=j.provider_instance_id AND newer.target_ref=j.target_ref
   AND newer.booking_version>j.booking_version);
 GET DIAGNOSTICS n=ROW_COUNT;
 RETURN n;
END;
$$;
