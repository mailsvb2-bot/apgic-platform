-- A proposal is not a reservation. Only acceptance by the other participant
-- may commit the existing booking_reschedules transition and replace its hold.
CREATE TABLE booking_reschedule_requests (
 id uuid PRIMARY KEY,
 booking_id uuid NOT NULL REFERENCES bookings(id),
 source_slot_id uuid NOT NULL REFERENCES booking_slots(id),
 proposed_by uuid NOT NULL REFERENCES identities(id),
 proposed_start timestamptz NOT NULL,
 created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 state text NOT NULL DEFAULT 'PENDING' CHECK (state IN ('PENDING','ACCEPTED','DECLINED','CANCELLED')),
 decided_by uuid REFERENCES identities(id),
 decided_at timestamptz,
 CHECK (date_trunc('minute',proposed_start)=proposed_start),
 CHECK ((state='PENDING' AND decided_by IS NULL AND decided_at IS NULL) OR
        (state<>'PENDING' AND decided_by IS NOT NULL AND decided_at IS NOT NULL))
);
CREATE INDEX booking_reschedule_requests_booking ON booking_reschedule_requests(booking_id, created_at DESC);
CREATE FUNCTION apgic_reschedule_request_guard() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE b bookings%ROWTYPE; s booking_slots%ROWTYPE;
BEGIN
 SELECT * INTO b FROM bookings WHERE id=NEW.booking_id FOR UPDATE;
 SELECT * INTO s FROM booking_slots WHERE id=NEW.source_slot_id;
 IF TG_OP='UPDATE' THEN
   IF OLD.state<>'PENDING' OR NEW.state='PENDING' OR
      (NEW.id,NEW.booking_id,NEW.source_slot_id,NEW.proposed_by,NEW.proposed_start,NEW.created_at)
        IS DISTINCT FROM (OLD.id,OLD.booking_id,OLD.source_slot_id,OLD.proposed_by,OLD.proposed_start,OLD.created_at)
      OR NEW.decided_at<OLD.created_at
      OR NEW.decided_by NOT IN (b.client_identity_id,s.specialist_identity_id)
      OR (NEW.state='CANCELLED')<>(NEW.decided_by=NEW.proposed_by) THEN
      RAISE EXCEPTION 'booking reschedule request invalid';
   END IF;
 ELSE
   IF NEW.state<>'PENDING' OR NEW.proposed_by NOT IN (b.client_identity_id,s.specialist_identity_id)
     OR b.slot_id<>s.id OR s.tenant_scope<>'specialist/live'
     OR b.state<>'CONFIRMED' OR b.starts_at<=clock_timestamp()+interval '15 minutes'
     OR NEW.proposed_start<=clock_timestamp()+interval '15 minutes'
     OR NEW.proposed_start=b.starts_at THEN
     RAISE EXCEPTION 'booking reschedule request invalid';
   END IF;
 END IF;
 IF NEW.state='ACCEPTED' AND (b.slot_id<>s.id OR b.state<>'CONFIRMED' OR
    b.starts_at<=clock_timestamp()+interval '15 minutes' OR
    NEW.proposed_start<=clock_timestamp()+interval '15 minutes') THEN
    RAISE EXCEPTION 'booking reschedule request invalid';
 END IF;
 IF apgic_account_restricted(NEW.proposed_by) OR
    (NEW.decided_by IS NOT NULL AND apgic_account_restricted(NEW.decided_by)) THEN
    RAISE EXCEPTION 'booking reschedule request invalid';
 END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER booking_reschedule_request_guard BEFORE INSERT OR UPDATE ON booking_reschedule_requests
FOR EACH ROW EXECUTE FUNCTION apgic_reschedule_request_guard();

-- Historical slots must remain available for payment/booking audit. A slot
-- whose time overlaps with its replacement is retired rather than deleted.
-- Its lifecycle may only change together with an actual accepted revision.
ALTER TABLE booking_slots ADD COLUMN retired boolean NOT NULL DEFAULT false,
 ADD COLUMN schedule_revision_id uuid REFERENCES booking_reschedules(id) DEFERRABLE INITIALLY DEFERRED,
 ADD CHECK (NOT retired OR (tenant_scope='specialist/live' AND schedule_revision_id IS NOT NULL));
CREATE FUNCTION apgic_slot_revision_guard() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF TG_OP='UPDATE' AND NEW.retired=OLD.retired AND NEW.schedule_revision_id IS NOT DISTINCT FROM OLD.schedule_revision_id THEN RETURN NEW; END IF;
 IF TG_OP='INSERT' AND NEW.schedule_revision_id IS NULL AND NOT NEW.retired THEN RETURN NEW; END IF;
 IF NOT EXISTS (
   SELECT 1 FROM booking_reschedules r JOIN booking_reschedule_requests q ON q.id=r.id
   WHERE r.id=NEW.schedule_revision_id AND q.state='ACCEPTED' AND r.xmin=pg_current_xact_id()::text::xid
     AND ((NEW.retired AND (r.old_slot_id=NEW.id OR EXISTS(
       SELECT 1 FROM booking_slots dst WHERE dst.id=r.new_slot_id
         AND dst.specialist_identity_id=NEW.specialist_identity_id AND NEW.tenant_scope='specialist/live'
         AND NEW.starts_at<dst.ends_at AND NEW.ends_at>dst.starts_at
         AND NOT EXISTS(SELECT 1 FROM bookings b WHERE b.slot_id=NEW.id AND b.state IN ('HELD','PENDING_PAYMENT','CONFIRMED'))
         AND NOT EXISTS(SELECT 1 FROM booking_holds h WHERE h.slot_id=NEW.id AND h.state='ACTIVE' AND h.expires_at>clock_timestamp())
     ))) OR (NOT NEW.retired AND r.new_slot_id=NEW.id))
 ) THEN RAISE EXCEPTION 'slot lifecycle requires accepted booking revision'; END IF;
 RETURN NEW;
END $$;
CREATE CONSTRAINT TRIGGER booking_slots_revision_guard
AFTER INSERT OR UPDATE ON booking_slots DEFERRABLE INITIALLY DEFERRED
FOR EACH ROW EXECUTE FUNCTION apgic_slot_revision_guard();

CREATE FUNCTION apgic_retired_slot_hold_guard() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF EXISTS(SELECT 1 FROM booking_slots WHERE id=NEW.slot_id AND retired) THEN
   RAISE EXCEPTION 'live booking offer no longer eligible';
 END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER booking_holds_retired_slot_guard BEFORE INSERT ON booking_holds
FOR EACH ROW EXECUTE FUNCTION apgic_retired_slot_hold_guard();

CREATE OR REPLACE FUNCTION apgic_live_slot_write_guard()
RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
  offer_identity uuid;
BEGIN
  IF TG_OP = 'UPDATE' THEN
    -- Existing conformance catalog may refresh its rolling test horizon.
    -- Never impose LIVE immutability on unrelated conformance rows.
    IF OLD.tenant_scope = 'specialist/live'
       OR NEW.tenant_scope = 'specialist/live' THEN
      IF NEW.specialist_offer_id IS DISTINCT FROM OLD.specialist_offer_id
         OR NEW.specialist_identity_id IS DISTINCT FROM OLD.specialist_identity_id
         OR NEW.tenant_scope IS DISTINCT FROM OLD.tenant_scope
         OR NEW.starts_at IS DISTINCT FROM OLD.starts_at
         OR NEW.ends_at IS DISTINCT FROM OLD.ends_at THEN
        RAISE EXCEPTION 'live booking slot ownership and timing are immutable';
      END IF;
    END IF;
    IF NEW.retired=OLD.retired THEN
      RETURN NEW;
    END IF;
  END IF;
  IF NEW.tenant_scope <> 'specialist/live' THEN
    RETURN NEW;
  END IF;
  IF NEW.retired THEN RETURN NEW; END IF;
  SELECT specialist_identity_id INTO offer_identity
    FROM specialist_bookable_offers WHERE id = NEW.specialist_offer_id;
  IF offer_identity IS NULL OR offer_identity <> NEW.specialist_identity_id
     OR NOT apgic_live_offer_valid(NEW.specialist_offer_id) THEN
    RAISE EXCEPTION 'live slot requires active authorized priced offer';
  END IF;
  IF NOT NEW.exclusive OR NEW.starts_at <= clock_timestamp() + interval '15 minutes'
     OR NEW.ends_at <= NEW.starts_at THEN
    RAISE EXCEPTION 'live slot must be future, exclusive and have valid duration';
  END IF;
  -- Serialize overlapping offers/slots of the same specialist across API
  -- instances, not just identical start timestamps.
  PERFORM pg_advisory_xact_lock(hashtextextended('apgic:live-slot:' || offer_identity::text, 0));
  IF EXISTS (
    SELECT 1 FROM booking_slots existing
     WHERE existing.tenant_scope = 'specialist/live' AND NOT existing.retired AND existing.id<>NEW.id
       AND existing.specialist_identity_id = offer_identity
       AND existing.starts_at < NEW.ends_at
       AND existing.ends_at > NEW.starts_at
  ) THEN
    RAISE EXCEPTION 'overlapping live specialist slot';
  END IF;
  RETURN NEW;
END;
$$;

CREATE OR REPLACE FUNCTION apgic_booking_reschedule_guard()
RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE b bookings%ROWTYPE; src booking_slots%ROWTYPE; dst booking_slots%ROWTYPE;
BEGIN
  SELECT * INTO b FROM bookings WHERE id=NEW.booking_id FOR UPDATE;
  SELECT * INTO src FROM booking_slots WHERE id=NEW.old_slot_id;
  SELECT * INTO dst FROM booking_slots WHERE id=NEW.new_slot_id FOR UPDATE;
  IF b.id IS NULL OR src.id IS NULL OR dst.id IS NULL
    OR b.state<>'CONFIRMED' OR b.slot_id<>src.id OR b.hold_id<>NEW.old_hold_id
    OR b.starts_at<>NEW.old_starts_at OR b.ends_at<>NEW.old_ends_at
    OR dst.starts_at<>NEW.new_starts_at OR dst.ends_at<>NEW.new_ends_at
    OR NEW.applied_at<=b.updated_at
    OR b.starts_at<=clock_timestamp()+interval '15 minutes'
    OR dst.starts_at<=clock_timestamp()+interval '15 minutes'
    OR src.tenant_scope<>'specialist/live' OR dst.tenant_scope<>src.tenant_scope
    OR src.specialist_identity_id<>dst.specialist_identity_id
    OR src.specialist_offer_id IS DISTINCT FROM dst.specialist_offer_id
    OR dst.retired OR NOT dst.exclusive OR NOT apgic_live_offer_valid(dst.specialist_offer_id)
    OR apgic_account_restricted(b.client_identity_id)
    OR apgic_account_restricted(NEW.actor_id)
    OR EXISTS(SELECT 1 FROM delete_account_requests WHERE identity_id IN (b.client_identity_id,src.specialist_identity_id,NEW.actor_id) AND state<>'REQUESTED')
    OR NOT (
      EXISTS(SELECT 1 FROM platform_admin_grants WHERE identity_id=NEW.actor_id AND revoked_at IS NULL AND granted_at<=now())
      OR (NEW.actor_id=b.client_identity_id AND dst.ends_at<=b.starts_at
        AND EXISTS(SELECT 1 FROM client_waitlist w JOIN booking_holds origin ON origin.id=b.hold_id
          WHERE w.id=NEW.id AND w.identity_id=NEW.actor_id AND w.booking_id=b.id
            AND w.mode='EARLIER' AND w.intent_id=origin.help_intent_id AND dst.ends_at<=w.before_at))
      OR EXISTS(SELECT 1 FROM booking_reschedule_requests q
        WHERE q.id=NEW.id AND q.booking_id=b.id AND q.source_slot_id=src.id
          AND q.state='ACCEPTED' AND q.decided_by=NEW.actor_id AND q.proposed_start=dst.starts_at
          AND q.proposed_by IN (b.client_identity_id,src.specialist_identity_id)
          AND q.decided_by IN (b.client_identity_id,src.specialist_identity_id)
          AND q.proposed_by<>q.decided_by)
    )
    OR EXISTS(SELECT 1 FROM bookings WHERE slot_id=dst.id AND state IN ('HELD','PENDING_PAYMENT','CONFIRMED'))
    OR EXISTS(SELECT 1 FROM bookings WHERE client_identity_id=b.client_identity_id AND id<>b.id AND state IN ('HELD','PENDING_PAYMENT','CONFIRMED') AND starts_at<dst.ends_at AND ends_at>dst.starts_at)
    OR EXISTS(SELECT 1 FROM instant_booking_links WHERE booking_id=b.id)
    OR NOT apgic_reschedule_media_idle(b.id)
    OR EXISTS(SELECT 1 FROM consultation_participant_readiness WHERE booking_id=b.id)
    OR EXISTS(SELECT 1 FROM communication_join_authorizations WHERE booking_id=b.id AND decision='ALLOW')
    OR NOT apgic_reschedule_calendar_ready(b.id)
    OR EXISTS(SELECT 1 FROM refund_requests WHERE booking_id=b.id)
    OR NOT EXISTS(SELECT 1 FROM orders o JOIN payment_attempts a ON a.order_id=o.id
      JOIN payment_effects e ON e.attempt_id=a.id AND e.effect_kind='CAPTURED'
      WHERE o.booking_id=b.id AND apgic_live_consultation_payment_authorized(b.id,'ledger/'||e.ledger_entry_id::text,clock_timestamp()))
    OR EXISTS(SELECT 1 FROM booking_access_entitlement_versions v
      WHERE v.booking_id=b.id AND NOT EXISTS(SELECT 1 FROM booking_access_entitlement_versions later
        WHERE later.booking_id=v.booking_id AND later.identity_id=v.identity_id AND later.role=v.role AND later.effective_from>v.effective_from)
      AND (v.state<>'ACTIVE' OR v.expires_at<b.ends_at OR v.effective_from>=NEW.applied_at
        OR NOT apgic_live_consultation_payment_authorized(b.id,v.basis_ref,NEW.applied_at)))
    OR NOT apgic_reschedule_entitlements_valid(b.id,NEW.applied_at)
    OR NOT EXISTS(SELECT 1 FROM booking_holds h JOIN booking_holds origin ON origin.id=b.hold_id
      WHERE h.id=NEW.new_hold_id AND h.slot_id=dst.id AND h.state='CONSUMED'
        AND h.client_identity_id=b.client_identity_id
        AND h.help_intent_id IS NOT DISTINCT FROM origin.help_intent_id
        AND h.specialist_offer_id IS NOT DISTINCT FROM origin.specialist_offer_id
        AND NOT EXISTS(SELECT 1 FROM bookings used WHERE used.hold_id=h.id))
  THEN RAISE EXCEPTION 'booking reschedule unavailable'; END IF;
  RETURN NEW;
END;
$$;

CREATE OR REPLACE FUNCTION apgic_schedule_hold_guard() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE s booking_slots%ROWTYPE; excluded uuid;
BEGIN
 SELECT * INTO s FROM booking_slots WHERE id=NEW.slot_id;
 IF s.tenant_scope='specialist/live' THEN
  PERFORM pg_advisory_xact_lock(hashtextextended('apgic:schedule:'||s.specialist_identity_id::text,0));
  excluded:=s.id;
  SELECT q.source_slot_id INTO excluded
  FROM booking_reschedule_requests q JOIN bookings b ON b.id=q.booking_id
  JOIN booking_slots source ON source.id=q.source_slot_id
  WHERE q.state='ACCEPTED' AND q.proposed_start=s.starts_at AND b.slot_id=q.source_slot_id
    AND b.client_identity_id=NEW.client_identity_id
    AND source.specialist_identity_id=s.specialist_identity_id
    AND source.specialist_offer_id=s.specialist_offer_id
    AND NOT EXISTS(SELECT 1 FROM booking_reschedules r WHERE r.id=q.id)
  LIMIT 1;
  IF NOT apgic_schedule_allows(s.specialist_identity_id,s.starts_at,s.ends_at,COALESCE(excluded,s.id)) THEN
   RAISE EXCEPTION 'live booking offer no longer eligible';
  END IF;
 END IF;
 RETURN NEW;
END $$;

CREATE FUNCTION apgic_accepted_reschedule_has_revision() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF NEW.state='ACCEPTED' AND NOT EXISTS (
   SELECT 1 FROM booking_reschedules r WHERE r.id=NEW.id AND r.booking_id=NEW.booking_id AND r.xmin=pg_current_xact_id()::text::xid
    AND r.actor_id=NEW.decided_by AND r.old_slot_id=NEW.source_slot_id AND r.new_starts_at=NEW.proposed_start
 ) THEN RAISE EXCEPTION 'accepted reschedule requires canonical revision'; END IF;
 RETURN NEW;
END $$;
CREATE CONSTRAINT TRIGGER accepted_reschedule_has_revision
AFTER INSERT OR UPDATE ON booking_reschedule_requests DEFERRABLE INITIALLY DEFERRED
FOR EACH ROW EXECUTE FUNCTION apgic_accepted_reschedule_has_revision();
