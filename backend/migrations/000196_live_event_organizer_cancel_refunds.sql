-- Organizer cancellation before the earliest legitimate join window.
-- No paid checkout/service release. Full refunds reuse original Commerce
-- capture lineage, refund requests/effects and the existing event owner.
CREATE FUNCTION apgic_live_event_cancel_owner_evidence(p_event uuid,p_org uuid,p_at timestamptz)
RETURNS boolean LANGUAGE sql STABLE AS $$
 SELECT EXISTS(
  SELECT 1 FROM live_event_mutations m WHERE m.event_id=p_event AND m.action='CANCEL'
   AND m.idempotency_key='paid-pre-admission-cancel:'||p_event::text AND m.created_at=p_at
   AND m.fingerprint=encode(sha256(convert_to('paid-pre-admission-cancel:'||p_event::text||':'||m.actor_id::text,'UTF8')),'hex')
   AND EXISTS(SELECT 1 FROM organization_ownerships owner
    JOIN organizations org ON org.id=owner.organization_id AND org.status='ACTIVE'
    JOIN organization_memberships member ON member.organization_id=org.id AND member.identity_id=owner.identity_id AND member.status='ACTIVE'
    WHERE owner.organization_id=p_org AND owner.identity_id=m.actor_id AND owner.status='ACTIVE'
     AND NOT apgic_account_restricted(owner.identity_id)
     AND NOT EXISTS(SELECT 1 FROM delete_account_requests d WHERE d.identity_id=owner.identity_id AND d.state<>'REQUESTED'))
 );
$$;
-- The cancellation evidence must be immutable after an accepted transition.
-- Later account/organization restriction is not a reason to withhold an
-- already established full refund. This predicate checks historical facts,
-- not current seller authority, after the event-local authorization.
CREATE FUNCTION apgic_live_event_organizer_refund_basis(p_order uuid)
RETURNS boolean LANGUAGE sql STABLE AS $$
 SELECT EXISTS(
  SELECT 1 FROM orders o JOIN live_event_seat_holds h ON h.id=o.live_event_hold_id AND h.state='CONSUMED'
  JOIN live_events e ON e.id=h.event_id AND e.state='CANCELLED' AND e.updated_at<e.starts_at-interval '15 minutes'
  JOIN live_event_registrations r ON r.payment_order_id=o.id AND r.event_id=e.id AND r.identity_id=h.buyer_identity_id AND r.state='REGISTERED'
  JOIN live_event_mutations m ON m.event_id=e.id AND m.action='CANCEL' AND m.created_at=e.updated_at
   AND m.idempotency_key='paid-pre-admission-cancel:'||e.id::text
   AND m.fingerprint=encode(sha256(convert_to('paid-pre-admission-cancel:'||e.id::text||':'||m.actor_id::text,'UTF8')),'hex')
  WHERE o.id=p_order AND apgic_live_event_capture_proven(o.id)
   AND NOT EXISTS(SELECT 1 FROM live_event_attendance_facts f WHERE f.event_id=e.id)
   AND NOT EXISTS(SELECT 1 FROM live_event_attendance_snapshots f WHERE f.event_id=e.id)
 );
$$;

CREATE FUNCTION apgic_live_event_paid_cancel_eligible(p_event uuid)
RETURNS boolean LANGUAGE sql VOLATILE AS $$
 SELECT EXISTS(
  SELECT 1 FROM live_events e WHERE e.id=p_event AND e.state='PUBLISHED' AND e.price_minor>0
   AND e.starts_at>clock_timestamp()+interval '15 minutes'
   AND NOT EXISTS(SELECT 1 FROM live_event_attendance_facts f WHERE f.event_id=e.id)
   AND NOT EXISTS(SELECT 1 FROM live_event_attendance_snapshots f WHERE f.event_id=e.id)
   AND NOT EXISTS(
    SELECT 1 FROM live_event_registrations r WHERE r.event_id=e.id AND r.state='REGISTERED'
     AND (r.payment_order_id IS NULL OR NOT apgic_live_event_capture_proven(r.payment_order_id)
          OR EXISTS(SELECT 1 FROM refund_requests f WHERE f.order_id=r.payment_order_id))
   )
 );
$$;

-- A failed/terminal refund cannot reopen canceled paid access.
CREATE OR REPLACE FUNCTION apgic_live_registration_has_access(p_registration uuid) RETURNS boolean LANGUAGE sql STABLE AS $$
 SELECT EXISTS(SELECT 1 FROM live_event_registrations r JOIN live_events e ON e.id=r.event_id
 WHERE r.id=p_registration AND r.state='REGISTERED' AND NOT apgic_account_restricted(r.identity_id)
 AND (e.price_minor=0 OR e.state<>'CANCELLED')
 AND ((e.price_minor=0 AND r.payment_order_id IS NULL) OR
      (e.price_minor>0 AND r.payment_order_id IS NOT NULL AND apgic_live_event_capture_proven(r.payment_order_id)
       AND NOT EXISTS(SELECT 1 FROM refund_requests f WHERE f.order_id=r.payment_order_id AND f.state IN ('REQUESTED','SENT','PENDING','AMBIGUOUS','SUCCEEDED')))));
$$;

-- Even direct provider attendance writes serialize against cancellation. The
-- caller's event lock and the actual row state establish a single ordering.
CREATE OR REPLACE FUNCTION apgic_r9_attendance_guard()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 PERFORM 1 FROM live_events WHERE id=NEW.event_id FOR SHARE;
 IF NOT EXISTS (
  SELECT 1 FROM live_event_registrations r JOIN live_events e ON e.id=r.event_id
  WHERE r.id=NEW.registration_id AND e.id=NEW.event_id AND e.provider_instance_id=NEW.connector_instance_id
    AND r.state='REGISTERED' AND e.state IN ('PUBLISHED','LIVE')
 ) THEN RAISE EXCEPTION 'R9 attendance requires registered participant and bound provider'; END IF;
 RETURN NEW;
END;
$$;
CREATE OR REPLACE FUNCTION apgic_r9_attendance_snapshot_guard()
RETURNS trigger LANGUAGE plpgsql AS $r9_guard$
BEGIN
 PERFORM 1 FROM live_events WHERE id=NEW.event_id FOR SHARE;
 IF NOT EXISTS(
  SELECT 1 FROM live_events e JOIN live_event_registrations r ON r.event_id=e.id
  WHERE e.id=NEW.event_id AND r.identity_id=NEW.identity_id AND e.provider_instance_id=NEW.provider_instance_id
  AND e.ucr_conference_id=NEW.ucr_conference_id AND e.state IN ('PUBLISHED','LIVE','COMPLETED')
 ) THEN RAISE EXCEPTION 'R9 attendance snapshot requires matching event, registration and provider'; END IF;
 RETURN NEW;
END;
$r9_guard$;

CREATE OR REPLACE FUNCTION apgic_live_event_commercial_guard()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF TG_OP='UPDATE' AND NEW.product_id IS DISTINCT FROM OLD.product_id THEN
  RAISE EXCEPTION 'live event commercial product is immutable';
 END IF;
 IF NEW.price_minor>0 AND
    (TG_OP='INSERT' OR (TG_OP='UPDATE' AND OLD.state='DRAFT' AND NEW.state='PUBLISHED')) THEN
  IF NOT EXISTS (
   SELECT 1 FROM products p
   JOIN organizations g ON g.id=p.owner_id AND g.status='ACTIVE'
   JOIN organization_memberships m ON m.organization_id=g.id
     AND m.identity_id=NEW.organizer_identity_id AND m.status='ACTIVE'
   JOIN organization_ownerships o ON o.organization_id=g.id
     AND o.identity_id=m.identity_id AND o.status='ACTIVE'
   WHERE p.id=NEW.product_id AND p.owner_type='ORGANIZATION'
     AND p.owner_id=NEW.organization_id AND p.status='PUBLISHED'
     AND apgic_lock_product_scope(p.id) AND NOT apgic_account_restricted(m.identity_id)
     AND NOT EXISTS(SELECT 1 FROM academy_courses course WHERE course.product_id=p.id)
     AND NOT EXISTS(SELECT 1 FROM specialist_bookable_offers offer WHERE offer.product_id=p.id)
  ) THEN RAISE EXCEPTION 'live event paid draft requires its own published organization product'; END IF;
 END IF;
 IF NEW.price_minor>0 THEN
  IF TG_OP='UPDATE' AND NEW.state='CANCELLED' AND OLD.state<>'CANCELLED' AND EXISTS(
    SELECT 1 FROM live_event_registrations r WHERE r.event_id=NEW.id AND r.state='REGISTERED'
  ) THEN
   IF NOT apgic_live_event_paid_cancel_eligible(OLD.id)
      OR NEW.updated_at>=OLD.starts_at-interval '15 minutes'
      OR NEW.updated_at>clock_timestamp() OR NEW.updated_at<clock_timestamp()-interval '30 seconds'
      OR NOT apgic_live_event_cancel_owner_evidence(NEW.id,NEW.organization_id,NEW.updated_at)
   THEN RAISE EXCEPTION 'paid event cancellation requires proven pre-admission organizer refund policy'; END IF;
  END IF;
  IF NEW.state IN ('LIVE','COMPLETED') THEN RAISE EXCEPTION 'paid live event service execution not configured'; END IF;
  IF TG_OP='INSERT' AND NEW.paid_reservations_enabled THEN
   RAISE EXCEPTION 'paid reservation release requires explicit activation after draft';
  END IF;
  IF TG_OP='UPDATE' AND NEW.paid_reservations_enabled IS DISTINCT FROM OLD.paid_reservations_enabled
   AND NOT (OLD.state='DRAFT' AND NEW.state='DRAFT' AND NEW.paid_reservations_enabled) THEN
   RAISE EXCEPTION 'paid reservation release requires explicit activation after draft';
  END IF;
  IF NOT NEW.paid_reservations_enabled AND (NEW.state NOT IN ('DRAFT','CANCELLED') OR
    NEW.provider_instance_id IS NOT NULL OR NEW.ucr_conference_id IS NOT NULL OR NEW.ucr_integration_id IS NOT NULL) THEN
   RAISE EXCEPTION 'live event paid checkout not configured';
  END IF;
 END IF;
 RETURN NEW;
END;
$$;

CREATE OR REPLACE FUNCTION apgic_refund_request_insert_guard()
RETURNS trigger
LANGUAGE plpgsql
AS $$
DECLARE
  booking_row bookings%ROWTYPE;
  order_row orders%ROWTYPE;
  payment_row payment_attempts%ROWTYPE;
  captured_effect payment_effects%ROWTYPE;
  routed_provider_config_id uuid;
  already_reserved bigint;
BEGIN
  SELECT * INTO order_row FROM orders WHERE id = NEW.order_id;
  IF NOT FOUND THEN
    RAISE EXCEPTION 'refund order not found';
  END IF;

  IF NEW.booking_id IS NOT NULL THEN
    -- A no-show is not a cancellation; only a bound approval can extend the gate.
    SELECT * INTO booking_row FROM bookings WHERE id = NEW.booking_id;
    IF NOT FOUND OR (booking_row.state <> 'CANCELLED' AND NOT (
      booking_row.state='EXPIRED' AND NEW.policy_version='booking-late-capture-v1'
      AND NEW.reason_code='CAPTURE_AFTER_BOOKING_CLOSED'
    ) AND NOT (
      booking_row.state='NO_SHOW' AND apgic_no_show_refund_current(NEW.id,NEW.booking_id,NEW.original_payment_attempt_id)
      AND NEW.policy_version='booking-no-show-refund-v1' AND NEW.reason_code='CONFIRMED_NO_SHOW_REFUND'
    )) THEN
      RAISE EXCEPTION 'refund requires a cancelled booking';
    END IF;
    IF order_row.booking_id IS DISTINCT FROM NEW.booking_id THEN
      RAISE EXCEPTION 'refund order/booking mismatch';
    END IF;
  ELSE
    -- A direct Academy order has no fictitious Booking. Its existing paid
    -- purchase and original provider must be independently verifiable.
    IF order_row.booking_id IS NOT NULL
       OR order_row.direct_buyer_identity_id IS NULL
       OR (order_row.live_event_hold_id IS NULL AND NOT EXISTS (
         SELECT 1 FROM academy_courses c
         WHERE c.product_id = order_row.product_id
       ))
    THEN
      RAISE EXCEPTION 'direct refund requires canonical Academy order';
    END IF;
  END IF;

  SELECT *
  INTO payment_row
  FROM payment_attempts
  WHERE id = NEW.original_payment_attempt_id
  FOR UPDATE;

  IF NOT FOUND OR
     payment_row.order_id <> NEW.order_id OR
     payment_row.state <> 'SUCCEEDED' OR
     payment_row.currency <> NEW.currency THEN
    RAISE EXCEPTION 'refund requires the successful original payment attempt';
  END IF;

  SELECT *
  INTO captured_effect
  FROM payment_effects
  WHERE attempt_id = NEW.original_payment_attempt_id
    AND effect_kind = 'CAPTURED'
  FOR UPDATE;

  IF NOT FOUND THEN
    RAISE EXCEPTION 'refund requires captured provider/ledger evidence';
  END IF;

  IF order_row.live_event_hold_id IS NOT NULL THEN
    IF NEW.booking_id IS NOT NULL OR NEW.amount_minor<>payment_row.amount_minor
      OR NOT apgic_live_event_capture_proven(order_row.id)
      OR NOT (
        (NEW.policy_version='live-event-late-capture-v1' AND NEW.reason_code='CAPTURE_AFTER_LIVE_SEAT_CLOSED'
         AND EXISTS(SELECT 1 FROM live_event_seat_holds h WHERE h.id=order_row.live_event_hold_id AND h.state IN ('EXPIRED','CANCELLED'))
         AND NOT EXISTS(SELECT 1 FROM live_event_registrations r WHERE r.payment_order_id=order_row.id))
        OR (NEW.policy_version='live-event-organizer-cancellation-v1' AND NEW.reason_code='ORGANIZER_CANCELLED_BEFORE_SERVICE'
         AND NEW.idempotency_key='live-event-organizer-cancellation:'||payment_row.id::text
         AND apgic_live_event_organizer_refund_basis(order_row.id))
      ) THEN RAISE EXCEPTION 'live event refund requires exact original captured closed seat or pre-service organizer cancellation'; END IF;
  ELSIF NEW.booking_id IS NULL THEN
    -- Direct bank refunds require an actual ONE_TIME purchase linked to the
    -- captured attempt, not merely a bank-looking provider reference.
    IF NEW.amount_minor <> payment_row.amount_minor OR
       NOT EXISTS (
         SELECT 1 FROM store_transaction_verifications v
         JOIN store_entitlements e ON e.verification_id = v.id
         WHERE v.payment_attempt_id = payment_row.id
           AND v.order_id = NEW.order_id
           AND v.identity_id = order_row.direct_buyer_identity_id
           AND v.product_ref = order_row.product_id::text
           AND v.entitlement_kind = 'ONE_TIME'
           AND e.identity_id = v.identity_id
       ) THEN
      RAISE EXCEPTION 'direct bank refund requires entire verified one-time purchase';
    END IF;
  END IF;

  IF NEW.policy_version='booking-no-show-refund-v1' AND (
    NEW.booking_id IS NULL OR booking_row.state<>'NO_SHOW' OR NEW.amount_minor<>payment_row.amount_minor
    OR NOT EXISTS(SELECT 1 FROM booking_no_show_refund_approvals a WHERE a.refund_id=NEW.id
      AND a.booking_id=NEW.booking_id AND a.attempt_id=NEW.original_payment_attempt_id)
  ) THEN RAISE EXCEPTION 'no-show refund requires full captured payment and bound approval'; END IF;

  IF NEW.policy_version='booking-late-capture-v1' AND (
    NEW.booking_id IS NULL OR booking_row.state NOT IN ('EXPIRED','CANCELLED')
    OR NEW.reason_code<>'CAPTURE_AFTER_BOOKING_CLOSED' OR NEW.amount_minor<>payment_row.amount_minor
    OR NOT EXISTS(SELECT 1 FROM payment_webhook_receipts w
      JOIN ledger_entries l ON l.id=captured_effect.ledger_entry_id
      JOIN payment_routing_decisions d ON d.id=payment_row.routing_decision_id
      JOIN payment_provider_config_versions cfg ON cfg.id=d.provider_config_id
      JOIN connector_instances ci ON ci.id=cfg.provider_instance_id
      WHERE w.id=captured_effect.receipt_id AND w.signature_verified
      AND l.economic_event_ref=NEW.order_id::text AND l.amount_minor=NEW.amount_minor
      AND l.currency=NEW.currency AND ci.provider_kind='TBANK'
      AND payment_row.provider_reference LIKE 'tbank/%')
  ) THEN RAISE EXCEPTION 'late capture refund requires full signed original bank effect'; END IF;

  SELECT decision.provider_config_id
  INTO routed_provider_config_id
  FROM payment_routing_decisions decision
  WHERE decision.id = payment_row.routing_decision_id;

  IF routed_provider_config_id IS NULL OR
     NEW.original_provider_config_id <> routed_provider_config_id THEN
    RAISE EXCEPTION 'refund must execute through the original payment provider';
  END IF;

  IF NEW.state <> 'REQUESTED' OR
     NEW.updated_at <> NEW.created_at OR
     NEW.amount_minor > payment_row.amount_minor THEN
    RAISE EXCEPTION 'invalid initial refund request';
  END IF;

  SELECT coalesce(sum(amount_minor), 0)
  INTO already_reserved
  FROM refund_requests
  WHERE original_payment_attempt_id = NEW.original_payment_attempt_id
    AND state IN ('REQUESTED','SENT','PENDING','AMBIGUOUS','SUCCEEDED');

  IF already_reserved + NEW.amount_minor > payment_row.amount_minor THEN
    RAISE EXCEPTION 'refund amount exceeds captured payment amount';
  END IF;

  RETURN NEW;
END;
$$;

CREATE OR REPLACE FUNCTION apgic_apply_refund_success(
  p_refund_request_id uuid,
  p_receipt_id uuid,
  p_provider_evidence_ref text,
  p_ledger_entry_id uuid,
  p_refund_effect_id uuid,
  p_now timestamptz
)
RETURNS TABLE(applied boolean, reason_code text)
LANGUAGE plpgsql
AS $$
DECLARE
  current_refund refund_requests%ROWTYPE;
BEGIN
  SELECT *
  INTO current_refund
  FROM refund_requests
  WHERE id = p_refund_request_id
  FOR UPDATE;

  IF NOT FOUND THEN
    RETURN QUERY SELECT false, 'REFUND_NOT_FOUND';
    RETURN;
  END IF;

  IF current_refund.state = 'SUCCEEDED' THEN
    IF EXISTS (
      SELECT 1 FROM refund_effects WHERE refund_request_id = p_refund_request_id
    ) THEN
      RETURN QUERY SELECT false, 'REFUND_ALREADY_APPLIED';
      RETURN;
    END IF;
    RAISE EXCEPTION 'succeeded refund is missing immutable effect evidence';
  END IF;

  IF current_refund.state NOT IN ('SENT','PENDING','AMBIGUOUS') OR
     btrim(coalesce(p_provider_evidence_ref, '')) = '' OR
     p_receipt_id IS NULL OR
     p_ledger_entry_id IS NULL OR
     p_refund_effect_id IS NULL OR
     p_now IS NULL THEN
    RETURN QUERY SELECT false, 'REFUND_OUTCOME_INVALID';
    RETURN;
  END IF;

  UPDATE refund_requests
  SET state = 'SUCCEEDED',
      provider_evidence_ref = p_provider_evidence_ref,
      updated_at = p_now
  WHERE id = p_refund_request_id;

  INSERT INTO refund_effects (
    id, refund_request_id, receipt_id,
    provider_evidence_ref, ledger_entry_id, occurred_at
  ) VALUES (
    p_refund_effect_id, p_refund_request_id, p_receipt_id,
    p_provider_evidence_ref, p_ledger_entry_id, p_now
  );

  -- Refund success, signed receipt and reversal ledger are committed together.
  -- Revoke paid learner access only for direct Academy FULL refunds; partial
  -- provider outcomes cannot silently rewrite unrelated entitlements.
  IF EXISTS(SELECT 1 FROM orders o WHERE o.id=current_refund.order_id AND o.live_event_hold_id IS NOT NULL) THEN
    IF current_refund.policy_version='live-event-organizer-cancellation-v1'
       AND current_refund.reason_code='ORGANIZER_CANCELLED_BEFORE_SERVICE'
       AND apgic_live_event_organizer_refund_basis(current_refund.order_id)
    THEN
      -- Only the verified original refund effect may change the corresponding
      -- already-admitted registration. The event has been cancelled earlier.
      UPDATE live_event_registrations SET state='CANCELLED',cancelled_at=p_now
        WHERE payment_order_id=current_refund.order_id AND state='REGISTERED';
      IF NOT FOUND THEN RAISE EXCEPTION 'organizer refund missing registered event purchase'; END IF;
    ELSIF current_refund.policy_version<>'live-event-late-capture-v1'
       OR EXISTS(SELECT 1 FROM live_event_registrations r WHERE r.payment_order_id=current_refund.order_id)
    THEN RAISE EXCEPTION 'live event refund cannot silently revoke another service'; END IF;
  ELSIF current_refund.booking_id IS NULL THEN
    UPDATE store_entitlements entitlement
    SET state = 'REVOKED', updated_at = p_now
    FROM store_transaction_verifications verification
    WHERE entitlement.verification_id = verification.id
      AND verification.payment_attempt_id = current_refund.original_payment_attempt_id
      AND verification.order_id = current_refund.order_id
      AND entitlement.kind = 'ONE_TIME'
      AND entitlement.state = 'ACTIVE';
    IF NOT FOUND THEN
      -- A previously revoked entitlement is legitimate on a retried admin
      -- action, but the transaction must still refer to a real purchase.
      IF NOT EXISTS (
        SELECT 1 FROM store_entitlements entitlement
        JOIN store_transaction_verifications verification
          ON verification.id=entitlement.verification_id
        WHERE verification.payment_attempt_id=current_refund.original_payment_attempt_id
          AND verification.order_id=current_refund.order_id
          AND entitlement.state='REVOKED'
      ) THEN
        RAISE EXCEPTION 'direct refund missing learner entitlement for revocation';
      END IF;
    END IF;
  END IF;

  RETURN QUERY SELECT true, 'REFUND_APPLIED';
END;
$$;

-- Atomic refund admission immediately after organiser's local cancellation.
-- No Cancel network operation, no fabricated refund effect, no second ledger.
CREATE FUNCTION apgic_live_event_organizer_cancel_refunds()
RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE expected integer; admitted integer;
BEGIN
 IF NEW.price_minor<=0 OR NEW.state<>'CANCELLED' OR OLD.state='CANCELLED' THEN RETURN NEW; END IF;
 SELECT count(*) INTO expected FROM live_event_registrations
 WHERE event_id=NEW.id AND state='REGISTERED';
 IF expected=0 THEN RETURN NEW; END IF;
 INSERT INTO refund_requests(id,booking_id,order_id,original_payment_attempt_id,original_provider_config_id,
  amount_minor,currency,policy_version,policy_decision,reason_code,idempotency_key,execution_owner,state,created_at,updated_at)
 SELECT gen_random_uuid(),NULL,o.id,pa.id,route.provider_config_id,pa.amount_minor,pa.currency,
  'live-event-organizer-cancellation-v1','ALLOW','ORGANIZER_CANCELLED_BEFORE_SERVICE',
  'live-event-organizer-cancellation:'||pa.id::text,'EXTERNAL_PROVIDER','REQUESTED',NEW.updated_at,NEW.updated_at
 FROM live_event_registrations r JOIN orders o ON o.id=r.payment_order_id
 JOIN payment_attempts pa ON pa.order_id=o.id AND pa.state='SUCCEEDED'
 JOIN payment_routing_decisions route ON route.id=pa.routing_decision_id AND route.order_id=o.id
 WHERE r.event_id=NEW.id AND r.state='REGISTERED' AND apgic_live_event_organizer_refund_basis(o.id);
 GET DIAGNOSTICS admitted = ROW_COUNT;
 IF admitted<>expected THEN RAISE EXCEPTION 'paid event cancellation requires exactly one full refund per registration'; END IF;
 RETURN NEW;
END;
$$;
CREATE TRIGGER live_event_organizer_cancel_refunds AFTER UPDATE OF state ON live_events
 FOR EACH ROW EXECUTE FUNCTION apgic_live_event_organizer_cancel_refunds();
