-- Preserve immutable calendar job identity and the exact PENDING creation
-- invariant. One cancellation is one projection time, even across many
-- provider destinations. clock_timestamp() is volatile, so two calls in the
-- same row can differ by a microsecond and roll back the entire withdrawal.
CREATE OR REPLACE FUNCTION apgic_enqueue_cancelled_calendar(p_booking uuid)
RETURNS integer LANGUAGE plpgsql AS $$
DECLARE n integer; projected_at timestamptz;
BEGIN
 PERFORM 1 FROM bookings WHERE id=p_booking AND state IN ('CANCELLED','EXPIRED') FOR UPDATE;
 IF NOT FOUND THEN RAISE EXCEPTION 'calendar cancellation requires terminal booking'; END IF;
 IF EXISTS(SELECT 1 FROM calendar_sync_jobs WHERE booking_id=p_booking AND idempotency_key LIKE 'calendar-cancel:%') THEN RETURN 0; END IF;
 IF NOT apgic_reschedule_calendar_ready(p_booking) THEN RAISE EXCEPTION 'calendar projection is not settled'; END IF;
 projected_at := clock_timestamp();
 INSERT INTO calendar_sync_jobs
   (id,booking_id,booking_version,provider_instance_id,target_ref,idempotency_key,state,provider_event_ref,created_at,updated_at)
 SELECT gen_random_uuid(),j.booking_id,j.booking_version+1,j.provider_instance_id,j.target_ref,
   'calendar-cancel:'||p_booking::text||':'||j.id::text,'PENDING',j.provider_event_ref,projected_at,projected_at
 FROM calendar_sync_jobs j WHERE j.booking_id=p_booking
 AND NOT EXISTS(SELECT 1 FROM calendar_sync_jobs newer WHERE newer.booking_id=j.booking_id
   AND newer.provider_instance_id=j.provider_instance_id AND newer.target_ref=j.target_ref
   AND newer.booking_version>j.booking_version);
 GET DIAGNOSTICS n=ROW_COUNT;
 RETURN n;
END;
$$;
