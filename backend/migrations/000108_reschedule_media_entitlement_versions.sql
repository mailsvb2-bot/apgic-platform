-- Preserve the signed capture basis while revising the two existing grants.
-- A reschedule cannot resurrect a revoked entitlement or create a missing one.
CREATE FUNCTION apgic_reschedule_entitlements_valid(p_booking uuid,p_at timestamptz)
RETURNS boolean LANGUAGE sql STABLE AS $$
 SELECT count(*)=2 AND count(DISTINCT current_grant.role)=2
   AND COALESCE(bool_and(current_grant.state='ACTIVE'
      AND current_grant.effective_from<p_at
      AND current_grant.expires_at>=b.ends_at
      AND apgic_live_consultation_payment_authorized(b.id,current_grant.basis_ref,p_at)
      AND ((current_grant.role='CLIENT' AND current_grant.identity_id=b.client_identity_id)
        OR (current_grant.role='SPECIALIST' AND current_grant.identity_id=s.specialist_identity_id))),false)
 FROM bookings b JOIN booking_slots s ON s.id=b.slot_id
 JOIN LATERAL (
   SELECT DISTINCT ON (v.identity_id,v.role) v.*
   FROM booking_access_entitlement_versions v WHERE v.booking_id=b.id
   ORDER BY v.identity_id,v.role,v.effective_from DESC,v.created_at DESC,v.id DESC
 ) current_grant ON true
 WHERE b.id=p_booking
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


CREATE FUNCTION apgic_reschedule_revise_entitlements()
RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE n integer;
BEGIN
 IF NEW.slot_id=OLD.slot_id THEN RETURN NEW; END IF;
 INSERT INTO booking_access_entitlement_versions
   (id,booking_id,identity_id,role,state,basis_ref,policy_version,
    supersedes_id,effective_from,expires_at,created_at)
 SELECT gen_random_uuid(),v.booking_id,v.identity_id,v.role,'ACTIVE',v.basis_ref,
   v.policy_version,v.id,NEW.updated_at,NEW.ends_at,NEW.updated_at
 FROM (
   SELECT DISTINCT ON (identity_id,role) *
   FROM booking_access_entitlement_versions WHERE booking_id=NEW.id
   ORDER BY identity_id,role,effective_from DESC,created_at DESC,id DESC
 ) v
 WHERE v.state='ACTIVE' AND v.effective_from<NEW.updated_at
   AND v.expires_at>=OLD.ends_at
   AND apgic_live_consultation_payment_authorized(NEW.id,v.basis_ref,NEW.updated_at);
 GET DIAGNOSTICS n=ROW_COUNT;
 IF n<>2 THEN RAISE EXCEPTION 'reschedule requires both signed capture entitlement revisions'; END IF;
 RETURN NEW;
END;
$$;
CREATE TRIGGER bookings_reschedule_revise_entitlements
AFTER UPDATE OF slot_id ON bookings FOR EACH ROW
WHEN (OLD.slot_id IS DISTINCT FROM NEW.slot_id)
EXECUTE FUNCTION apgic_reschedule_revise_entitlements();
