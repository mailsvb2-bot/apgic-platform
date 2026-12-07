-- A preallocated session has no independent schedule: it follows the booking.
-- Never move a session with provider facts, recovery decisions or issued access.
CREATE FUNCTION apgic_reschedule_media_idle(p_booking uuid)
RETURNS boolean LANGUAGE sql VOLATILE AS $$
 SELECT NOT EXISTS (
   SELECT 1 FROM consultation_sessions s WHERE s.booking_id=p_booking
   AND (s.state<>'SCHEDULED'
     OR EXISTS(SELECT 1 FROM consultation_lifecycle_facts f WHERE f.session_id=s.id)
     OR EXISTS(SELECT 1 FROM consultation_recovery_decisions d WHERE d.session_id=s.id))
 )
 AND NOT EXISTS(SELECT 1 FROM consultation_participant_readiness WHERE booking_id=p_booking)
 AND NOT EXISTS(SELECT 1 FROM communication_join_authorizations WHERE booking_id=p_booking AND decision='ALLOW')
$$;

-- Serialize allocation and join admission with the booking row locked by rescheduling.
CREATE FUNCTION apgic_lock_consultation_booking()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 PERFORM 1 FROM bookings WHERE id=NEW.booking_id FOR UPDATE;
 RETURN NEW;
END;
$$;
CREATE TRIGGER a_consultation_session_booking_lock BEFORE INSERT ON consultation_sessions
FOR EACH ROW EXECUTE FUNCTION apgic_lock_consultation_booking();
CREATE TRIGGER a_communication_join_booking_lock BEFORE INSERT ON communication_join_authorizations
FOR EACH ROW EXECUTE FUNCTION apgic_lock_consultation_booking();

-- Provider facts and recovery decisions must serialize with the same booking.
CREATE FUNCTION apgic_lock_consultation_fact_booking()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 PERFORM 1 FROM bookings b JOIN consultation_sessions s ON s.booking_id=b.id
 WHERE s.id=NEW.session_id FOR UPDATE OF b;
 RETURN NEW;
END;
$$;
CREATE TRIGGER a_consultation_fact_booking_lock BEFORE INSERT ON consultation_lifecycle_facts
FOR EACH ROW EXECUTE FUNCTION apgic_lock_consultation_fact_booking();
CREATE TRIGGER a_consultation_recovery_booking_lock BEFORE INSERT ON consultation_recovery_decisions
FOR EACH ROW EXECUTE FUNCTION apgic_lock_consultation_fact_booking();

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
    OR NOT dst.exclusive OR NOT apgic_live_offer_valid(dst.specialist_offer_id)
    OR apgic_account_restricted(b.client_identity_id)
    OR EXISTS(SELECT 1 FROM delete_account_requests WHERE identity_id IN (b.client_identity_id,src.specialist_identity_id,NEW.actor_id) AND state<>'REQUESTED')
    OR NOT EXISTS(SELECT 1 FROM platform_admin_grants WHERE identity_id=NEW.actor_id AND revoked_at IS NULL AND granted_at<=now())
    OR EXISTS(SELECT 1 FROM bookings WHERE slot_id=dst.id AND state IN ('HELD','PENDING_PAYMENT','CONFIRMED'))
    OR EXISTS(SELECT 1 FROM bookings WHERE client_identity_id=b.client_identity_id AND id<>b.id AND state IN ('HELD','PENDING_PAYMENT','CONFIRMED') AND starts_at<dst.ends_at AND ends_at>dst.starts_at)
    OR EXISTS(SELECT 1 FROM instant_booking_links WHERE booking_id=b.id)
    OR NOT apgic_reschedule_media_idle(b.id)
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
