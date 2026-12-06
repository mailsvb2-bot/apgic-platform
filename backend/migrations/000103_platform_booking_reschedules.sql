BEGIN;

-- Immutable evidence of each canonical booking schedule revision.
CREATE TABLE booking_reschedules (
  id uuid PRIMARY KEY,
  booking_id uuid NOT NULL REFERENCES bookings(id),
  actor_id uuid NOT NULL REFERENCES identities(id),
  old_slot_id uuid NOT NULL REFERENCES booking_slots(id),
  new_slot_id uuid NOT NULL REFERENCES booking_slots(id),
  old_hold_id uuid NOT NULL REFERENCES booking_holds(id),
  new_hold_id uuid NOT NULL UNIQUE REFERENCES booking_holds(id),
  old_starts_at timestamptz NOT NULL,
  old_ends_at timestamptz NOT NULL,
  new_starts_at timestamptz NOT NULL,
  new_ends_at timestamptz NOT NULL,
  applied_at timestamptz NOT NULL,
  reason text NOT NULL CHECK (length(btrim(reason)) BETWEEN 3 AND 500),
  CHECK (old_slot_id<>new_slot_id AND old_hold_id<>new_hold_id),
  CHECK (old_ends_at-old_starts_at=new_ends_at-new_starts_at),
  UNIQUE (booking_id,applied_at)
);
CREATE TRIGGER booking_reschedules_append_only
BEFORE UPDATE OR DELETE ON booking_reschedules
FOR EACH ROW EXECUTE FUNCTION apgic_reject_mutation();

-- The revision itself is a validated transition, not a bypass flag.
CREATE FUNCTION apgic_booking_reschedule_guard()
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
    OR NOT dst.exclusive OR NOT apgic_live_offer_valid(dst.specialist_offer_id)
    OR apgic_account_restricted(b.client_identity_id)
    OR EXISTS(SELECT 1 FROM delete_account_requests WHERE identity_id IN (b.client_identity_id,src.specialist_identity_id,NEW.actor_id) AND state<>'REQUESTED')
    OR NOT EXISTS(SELECT 1 FROM platform_admin_grants WHERE identity_id=NEW.actor_id AND revoked_at IS NULL AND granted_at<=now())
    OR EXISTS(SELECT 1 FROM bookings WHERE slot_id=dst.id AND state IN ('HELD','PENDING_PAYMENT','CONFIRMED'))
    OR EXISTS(SELECT 1 FROM bookings WHERE client_identity_id=b.client_identity_id AND id<>b.id AND state IN ('HELD','PENDING_PAYMENT','CONFIRMED') AND starts_at<dst.ends_at AND ends_at>dst.starts_at)
    OR EXISTS(SELECT 1 FROM instant_booking_links WHERE booking_id=b.id)
    OR EXISTS(SELECT 1 FROM consultation_sessions WHERE booking_id=b.id)
    OR EXISTS(SELECT 1 FROM consultation_participant_readiness WHERE booking_id=b.id)
    OR EXISTS(SELECT 1 FROM communication_join_authorizations WHERE booking_id=b.id AND decision='ALLOW')
    OR EXISTS(SELECT 1 FROM calendar_sync_jobs WHERE booking_id=b.id)
    OR EXISTS(SELECT 1 FROM refund_requests WHERE booking_id=b.id)
    OR NOT EXISTS(SELECT 1 FROM orders o JOIN payment_attempts a ON a.order_id=o.id
      JOIN payment_effects e ON e.attempt_id=a.id AND e.effect_kind='CAPTURED'
      WHERE o.booking_id=b.id AND apgic_live_consultation_payment_authorized(b.id,'ledger/'||e.ledger_entry_id::text,clock_timestamp()))
    OR EXISTS(SELECT 1 FROM booking_access_entitlement_versions v
      WHERE v.booking_id=b.id AND NOT EXISTS(SELECT 1 FROM booking_access_entitlement_versions later
        WHERE later.booking_id=v.booking_id AND later.identity_id=v.identity_id AND later.role=v.role AND later.effective_from>v.effective_from)
      AND (v.state<>'ACTIVE' OR v.expires_at<dst.ends_at))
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
CREATE TRIGGER booking_reschedules_insert_guard BEFORE INSERT ON booking_reschedules
FOR EACH ROW EXECUTE FUNCTION apgic_booking_reschedule_guard();

CREATE OR REPLACE FUNCTION apgic_booking_transition_guard()
RETURNS trigger
LANGUAGE plpgsql
AS $$
BEGIN
  IF NEW.client_identity_id <> OLD.client_identity_id OR NEW.created_at <> OLD.created_at THEN
    RAISE EXCEPTION 'booking canonical identity is immutable';
  END IF;
  IF NEW.slot_id <> OLD.slot_id OR NEW.hold_id <> OLD.hold_id OR
     NEW.hold_expires_at <> OLD.hold_expires_at OR NEW.starts_at <> OLD.starts_at OR NEW.ends_at <> OLD.ends_at THEN
    IF OLD.state <> 'CONFIRMED' OR NEW.state <> OLD.state OR NOT EXISTS (
      SELECT 1 FROM booking_reschedules r
      WHERE r.booking_id=OLD.id AND r.old_slot_id=OLD.slot_id AND r.new_slot_id=NEW.slot_id
        AND r.old_hold_id=OLD.hold_id AND r.new_hold_id=NEW.hold_id
        AND r.old_starts_at=OLD.starts_at AND r.old_ends_at=OLD.ends_at
        AND r.new_starts_at=NEW.starts_at AND r.new_ends_at=NEW.ends_at
        AND r.applied_at=NEW.updated_at AND r.applied_at>OLD.updated_at
    ) OR NOT EXISTS (
      SELECT 1 FROM booking_holds h JOIN booking_slots s ON s.id=h.slot_id
      WHERE h.id=NEW.hold_id AND h.state='CONSUMED' AND h.client_identity_id=OLD.client_identity_id
        AND h.slot_id=NEW.slot_id AND h.expires_at=NEW.hold_expires_at
        AND s.starts_at=NEW.starts_at AND s.ends_at=NEW.ends_at
    ) THEN
      RAISE EXCEPTION 'booking canonical identity/timing is immutable outside a validated reschedule';
    END IF;
  END IF;

  IF NEW.updated_at < OLD.updated_at THEN
    RAISE EXCEPTION 'booking updated_at cannot move backwards';
  END IF;

  IF OLD.state = NEW.state THEN
    RETURN NEW;
  END IF;

  IF OLD.state IN ('HELD','PENDING_PAYMENT')
    AND NEW.state <> 'EXPIRED'
    AND NEW.updated_at >= OLD.hold_expires_at THEN
    RAISE EXCEPTION 'booking hold expired before transition';
  END IF;

  IF NEW.state = 'EXPIRED'
    AND (
      OLD.state NOT IN ('HELD','PENDING_PAYMENT')
      OR NEW.updated_at < OLD.hold_expires_at
    ) THEN
    RAISE EXCEPTION 'booking cannot expire before hold expiry';
  END IF;

  IF NEW.state = 'NO_SHOW'
    AND (
      OLD.state <> 'CONFIRMED'
      OR NEW.updated_at < OLD.starts_at
    ) THEN
    RAISE EXCEPTION 'booking cannot become NO_SHOW before start';
  END IF;

  IF NEW.state = 'COMPLETED' THEN
    IF OLD.state <> 'CONFIRMED' OR NOT EXISTS (
      SELECT 1
      FROM consultation_sessions
      WHERE booking_id = NEW.id
        AND state = 'COMPLETED'
        AND updated_at <= NEW.updated_at
    ) THEN
      RAISE EXCEPTION 'booking completion requires consultation completion evidence';
    END IF;
  END IF;

  IF OLD.state = 'HELD'
    AND NEW.state IN ('PENDING_PAYMENT','CONFIRMED','CANCELLED','EXPIRED') THEN
    RETURN NEW;
  ELSIF OLD.state = 'PENDING_PAYMENT'
    AND NEW.state IN ('CONFIRMED','CANCELLED','EXPIRED') THEN
    RETURN NEW;
  ELSIF OLD.state = 'CONFIRMED'
    AND NEW.state IN ('CANCELLED','COMPLETED','NO_SHOW') THEN
    RETURN NEW;
  END IF;

  RAISE EXCEPTION 'invalid booking transition: % -> %', OLD.state, NEW.state;
END;
$$;

COMMIT;
