-- Duty windows extend the optional schedule, without replacing Duty owners.
ALTER TABLE specialist_schedule_policies
 ADD COLUMN duty_start integer NOT NULL DEFAULT 0,
 ADD COLUMN duty_end integer NOT NULL DEFAULT 0,
 ADD CHECK ((duty_start=0 AND duty_end=0) OR (start_minute<=duty_start AND duty_start<duty_end AND duty_end<=end_minute));

CREATE FUNCTION apgic_duty_schedule_allows(p_owner uuid,p_now timestamptz)
RETURNS boolean LANGUAGE plpgsql VOLATILE AS $$
DECLARE p specialist_schedule_policies%ROWTYPE; local_start timestamp; local_end timestamp; first_min numeric; last_min numeric;
BEGIN
 IF NOT apgic_schedule_allows(p_owner,p_now,p_now+interval '70 minutes',NULL) THEN RETURN false; END IF;
 SELECT * INTO p FROM specialist_schedule_policies WHERE specialist_identity_id=p_owner;
 IF NOT FOUND OR p.duty_end=0 THEN RETURN true; END IF;
 local_start:=p_now AT TIME ZONE p.timezone;
 local_end:=(p_now+interval '70 minutes') AT TIME ZONE p.timezone;
 first_min:=extract(epoch FROM local_start-local_start::date::timestamp)/60;
 last_min:=extract(epoch FROM local_end-local_start::date::timestamp)/60;
 RETURN first_min>=p.duty_start AND last_min<=p.duty_end AND last_min>first_min;
END $$;

CREATE OR REPLACE FUNCTION apgic_instant_enable(p_identity uuid,p_offer uuid,p_available boolean,p_now timestamptz)
RETURNS text LANGUAGE plpgsql AS $$
DECLARE existing instant_presence%ROWTYPE;
BEGIN
  PERFORM apgic_instant_expire(p_now);
  SELECT * INTO existing FROM instant_presence WHERE specialist_identity_id=p_identity FOR UPDATE;
  IF FOUND AND existing.state IN ('OFFERED','RESERVED','IN_CONSULTATION') THEN
    RETURN 'DUTY_BUSY';
  END IF;
  IF NOT p_available THEN
    UPDATE instant_presence SET state='OFFLINE',available_until=NULL,updated_at=p_now,version=version+1
      WHERE specialist_identity_id=p_identity;
    RETURN 'DUTY_OFFLINE';
  END IF;
  IF NOT EXISTS (SELECT 1 FROM specialist_bookable_offers o
       WHERE o.id=p_offer AND o.specialist_identity_id=p_identity AND apgic_instant_supply_eligible(o.id)) THEN
    RETURN 'DUTY_NOT_ELIGIBLE';
  END IF;
  -- Do not offer a specialist who has an overlapping scheduled booking:
  -- one owner of time, irrespective of the scheduled or instant sales route.
  IF EXISTS (
    SELECT 1 FROM bookings b
    JOIN booking_slots slot ON slot.id=b.slot_id
    WHERE slot.specialist_identity_id=p_identity
      AND b.state IN ('HELD','PENDING_PAYMENT','CONFIRMED')
      AND b.starts_at < p_now + interval '70 minutes'
      AND b.ends_at > p_now
  ) THEN
    RETURN 'DUTY_SCHEDULE_CONFLICT';
  END IF;
  -- An active R2 hold has not necessarily produced its booking row yet.
  IF EXISTS (
    SELECT 1 FROM booking_holds h JOIN booking_slots slot ON slot.id=h.slot_id
    WHERE slot.specialist_identity_id=p_identity AND h.state='ACTIVE'
      AND h.expires_at>p_now
      AND slot.starts_at < p_now + interval '70 minutes'
      AND slot.ends_at>p_now
  ) THEN
    RETURN 'DUTY_SCHEDULE_CONFLICT';
  END IF;
  PERFORM pg_advisory_xact_lock(hashtextextended('apgic:schedule:'||p_identity::text,0));
  IF NOT apgic_duty_schedule_allows(p_identity,p_now) THEN RETURN 'DUTY_SCHEDULE_CONFLICT'; END IF;
  -- A specialist chooses one priced offer for the current duty window.
  INSERT INTO instant_presence(specialist_identity_id,offer_id,state,available_until,updated_at)
  VALUES(p_identity,p_offer,'AVAILABLE_NOW',p_now + interval '10 minutes',p_now)
  ON CONFLICT (specialist_identity_id) DO UPDATE
    SET offer_id=EXCLUDED.offer_id,state='AVAILABLE_NOW',
        available_until=EXCLUDED.available_until,updated_at=p_now,
        version=instant_presence.version+1;
  RETURN 'DUTY_AVAILABLE_NOW';
END;
$$;
CREATE OR REPLACE FUNCTION apgic_instant_request(p_id uuid,p_key uuid,p_identity uuid,p_intent uuid,p_now timestamptz)
RETURNS text LANGUAGE plpgsql AS $$
DECLARE selected record; active_id uuid; old_id uuid;
BEGIN
  PERFORM pg_advisory_xact_lock(hashtextextended('apgic:duty:client:' || p_identity::text,0));
  PERFORM apgic_instant_expire(p_now);
  SELECT id INTO old_id FROM instant_dispatches
    WHERE client_identity_id=p_identity AND request_key=p_key;
  IF FOUND THEN
    IF NOT EXISTS (SELECT 1 FROM instant_dispatches
      WHERE id=old_id AND help_intent_id=p_intent) THEN
      RETURN 'DUTY_IDEMPOTENCY_CONFLICT';
    END IF;
    RETURN 'DUTY_IDEMPOTENT_REPLAY';
  END IF;
  IF NOT EXISTS (SELECT 1 FROM help_intents h WHERE h.id=p_intent
    AND h.identity_id=p_identity AND h.state='CONFIRMED'
    AND cardinality(h.topics)>0
    AND h.context->>'format'='ONLINE'
    AND h.context->>'jurisdiction'='RU'
    AND h.context->>'age_group'='ADULT'
    AND h.context->>'language'='ru') THEN
    RETURN 'DUTY_INTENT_NOT_ELIGIBLE';
  END IF;
  SELECT id INTO active_id FROM instant_dispatches
    WHERE client_identity_id=p_identity AND state IN ('OFFERED','ACCEPTED');
  IF active_id IS NOT NULL THEN RETURN 'DUTY_ALREADY_ACTIVE'; END IF;

  SELECT p.specialist_identity_id,p.offer_id,o.topic_id,o.price_minor,o.currency
    INTO selected
    FROM instant_presence p
    JOIN specialist_bookable_offers o ON o.id=p.offer_id
    JOIN help_intents h ON h.id=p_intent
    JOIN specialist_profiles sp ON sp.id=o.specialist_id
    JOIN LATERAL (
      SELECT q.decision FROM qualification_evaluations q
       WHERE q.specialist_id=o.specialist_id AND q.topic_id=o.topic_id
         AND q.jurisdiction=h.context->>'jurisdiction'
         AND q.service_format=h.context->>'format'
         AND q.age_group=h.context->>'age_group'
       ORDER BY q.evaluated_at DESC,q.id DESC LIMIT 1
    ) qualification ON qualification.decision='ELIGIBLE'
    WHERE p.state='AVAILABLE_NOW' AND p.available_until>p_now + interval '90 seconds'
      AND apgic_instant_supply_eligible(o.id)
      AND apgic_duty_schedule_allows(p.specialist_identity_id,p_now)
      AND o.topic_id=ANY(h.topics)
      AND p.specialist_identity_id<>p_identity
      AND NOT EXISTS (
        SELECT 1 FROM bookings b
        JOIN booking_slots scheduled_slot ON scheduled_slot.id=b.slot_id
        WHERE scheduled_slot.specialist_identity_id=p.specialist_identity_id
          AND b.state IN ('HELD','PENDING_PAYMENT','CONFIRMED')
          AND b.starts_at < p_now + interval '70 minutes'
          AND b.ends_at > p_now
      )
      AND NOT EXISTS (
        SELECT 1 FROM booking_holds h JOIN booking_slots hold_slot ON hold_slot.id=h.slot_id
        WHERE hold_slot.specialist_identity_id=p.specialist_identity_id
          AND h.state='ACTIVE' AND h.expires_at>p_now
          AND hold_slot.starts_at < p_now + interval '70 minutes'
          AND hold_slot.ends_at>p_now
      )
      -- A user who explicitly cancelled may choose to try again.
      -- Never silently re-offer a practitioner who declined, missed the
      -- deadline, or became ineligible during this HelpIntent.
      AND NOT EXISTS (SELECT 1 FROM instant_dispatches tried
        WHERE tried.help_intent_id=p_intent AND tried.specialist_identity_id=p.specialist_identity_id
          AND tried.state IN ('DECLINED','EXPIRED','OFFERED','ACCEPTED','INVALIDATED'))
    ORDER BY p.updated_at,p.specialist_identity_id
    FOR UPDATE OF p SKIP LOCKED LIMIT 1;
  IF NOT FOUND THEN
    INSERT INTO instant_dispatches(id,client_identity_id,request_key,help_intent_id,state)
    VALUES(p_id,p_identity,p_key,p_intent,'UNFILLED');
    RETURN 'DUTY_NO_SUPPLY';
  END IF;
  PERFORM pg_advisory_xact_lock(hashtextextended('apgic:schedule:'||selected.specialist_identity_id::text,0));
  IF NOT apgic_duty_schedule_allows(selected.specialist_identity_id,p_now) THEN
    INSERT INTO instant_dispatches(id,client_identity_id,request_key,help_intent_id,state)
    VALUES(p_id,p_identity,p_key,p_intent,'UNFILLED');
    RETURN 'DUTY_NO_SUPPLY';
  END IF;
  UPDATE instant_presence SET state='OFFERED',updated_at=p_now,version=version+1
    WHERE specialist_identity_id=selected.specialist_identity_id;
  INSERT INTO instant_dispatches
    (id,client_identity_id,request_key,help_intent_id,specialist_identity_id,
     offer_id,topic_id,price_minor,currency,state,offered_at,expires_at)
  VALUES (p_id,p_identity,p_key,p_intent,selected.specialist_identity_id,
     selected.offer_id,selected.topic_id,selected.price_minor,selected.currency,
     'OFFERED',p_now,p_now+interval '45 seconds');
  RETURN 'DUTY_OFFERED';
END;
$$;
CREATE OR REPLACE FUNCTION apgic_instant_answer(p_id uuid,p_specialist uuid,p_accept boolean,p_now timestamptz)
RETURNS text LANGUAGE plpgsql AS $$
DECLARE current_dispatch instant_dispatches%ROWTYPE;
BEGIN
  PERFORM apgic_instant_expire(p_now);
  SELECT * INTO current_dispatch FROM instant_dispatches WHERE id=p_id FOR UPDATE;
  IF NOT FOUND OR current_dispatch.specialist_identity_id<>p_specialist THEN
    RETURN 'DUTY_NOT_FOUND';
  END IF;
  IF current_dispatch.state='ACCEPTED' AND p_accept THEN
    RETURN 'DUTY_ALREADY_ACCEPTED';
  END IF;
  IF current_dispatch.state<>'OFFERED' THEN RETURN 'DUTY_OFFER_NOT_ACTIVE'; END IF;
  IF current_dispatch.expires_at<=p_now THEN RETURN 'DUTY_OFFER_NOT_ACTIVE'; END IF;
  -- Recheck the current qualification decision at acceptance, not merely
  -- the old Product/publication approval. A later MANUAL_REVIEW or revocation
  -- must not turn a stale OFFERED badge into a payable agreement.
  IF p_accept AND NOT EXISTS (
    SELECT 1
      FROM specialist_bookable_offers o
      JOIN help_intents h ON h.id=current_dispatch.help_intent_id
      JOIN LATERAL (
        SELECT q.decision FROM qualification_evaluations q
         WHERE q.specialist_id=o.specialist_id AND q.topic_id=o.topic_id
           AND q.jurisdiction=h.context->>'jurisdiction'
           AND q.service_format=h.context->>'format'
           AND q.age_group=h.context->>'age_group'
         ORDER BY q.evaluated_at DESC,q.id DESC LIMIT 1
      ) qualification ON qualification.decision='ELIGIBLE'
     WHERE o.id=current_dispatch.offer_id
       AND o.specialist_identity_id=p_specialist
       AND o.topic_id=ANY(h.topics)
       AND h.state='CONFIRMED'
       AND apgic_live_offer_valid(o.id)
  ) THEN
    RETURN 'DUTY_NOT_ELIGIBLE';
  END IF;
  IF p_accept AND EXISTS (
    SELECT 1 FROM bookings b JOIN booking_slots slot ON slot.id=b.slot_id
    WHERE slot.specialist_identity_id=p_specialist
      AND b.state IN ('HELD','PENDING_PAYMENT','CONFIRMED')
      AND b.starts_at < p_now + interval '70 minutes'
      AND b.ends_at > p_now
  ) THEN
    RETURN 'DUTY_SCHEDULE_CONFLICT';
  END IF;
  IF p_accept THEN
    PERFORM 1 FROM instant_presence WHERE specialist_identity_id=p_specialist FOR UPDATE;
    PERFORM pg_advisory_xact_lock(hashtextextended('apgic:schedule:'||p_specialist::text,0));
    IF NOT apgic_duty_schedule_allows(p_specialist,p_now) THEN RETURN 'DUTY_SCHEDULE_CONFLICT'; END IF;
  END IF;
  UPDATE instant_dispatches
   SET state=CASE WHEN p_accept THEN 'ACCEPTED' ELSE 'DECLINED' END,
       responded_at=p_now,
       expires_at=CASE WHEN p_accept THEN p_now+interval '10 minutes' ELSE expires_at END
   WHERE id=p_id;
  UPDATE instant_presence SET state=CASE WHEN p_accept THEN 'RESERVED' ELSE 'COOLDOWN' END,
       updated_at=p_now,version=version+1
   WHERE specialist_identity_id=p_specialist AND offer_id=current_dispatch.offer_id
     AND state='OFFERED';
  IF NOT FOUND THEN RAISE EXCEPTION 'instant duty presence changed during answer'; END IF;
  RETURN CASE WHEN p_accept THEN 'DUTY_ACCEPTED_PAYMENT_REQUIRED' ELSE 'DUTY_DECLINED' END;
END;
$$;

