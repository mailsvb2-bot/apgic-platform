-- A paid live event is neither an Academy purchase nor a consultation.
-- Reuse the canonical provider attempt / receipt / effect / ledger and the
-- existing live registration owner; capture never creates a store entitlement.
ALTER TABLE live_event_seat_holds DROP CONSTRAINT live_event_seat_holds_state_check;
ALTER TABLE live_event_seat_holds ADD CONSTRAINT live_event_seat_holds_state_check
 CHECK(state IN ('ACTIVE','EXPIRED','CANCELLED','CONSUMED'));
ALTER TABLE live_event_registrations ADD COLUMN payment_order_id uuid REFERENCES orders(id);
CREATE UNIQUE INDEX live_event_registration_payment_order_unique ON live_event_registrations(payment_order_id)
 WHERE payment_order_id IS NOT NULL;

-- Direct, exact captured evidence. Shared by paid-registration, seat consume,
-- replay and refund admission. A bare order flag or redirect is insufficient.
CREATE FUNCTION apgic_live_event_capture_proven(p_order uuid) RETURNS boolean LANGUAGE sql STABLE AS $$
 SELECT EXISTS(
  SELECT 1 FROM orders o JOIN live_event_seat_holds h ON h.id=o.live_event_hold_id
  JOIN live_events e ON e.id=h.event_id
  JOIN payment_attempts pa ON pa.order_id=o.id AND pa.state='SUCCEEDED'
  JOIN payment_routing_decisions d ON d.id=pa.routing_decision_id AND d.order_id=o.id
  JOIN payment_provider_config_versions cfg ON cfg.id=d.provider_config_id
  JOIN connector_instances ci ON ci.id=cfg.provider_instance_id AND ci.provider_kind='TBANK' AND ci.capability_class='PAYMENT_PROVIDER'
  JOIN payment_effects pe ON pe.attempt_id=pa.id AND pe.effect_kind='CAPTURED'
  JOIN payment_webhook_receipts w ON w.id=pe.receipt_id AND w.signature_verified AND w.provider_instance_id=ci.id
  JOIN ledger_entries le ON le.id=pe.ledger_entry_id AND le.provider_evidence_ref=pe.provider_evidence_ref
  JOIN audit_records a ON a.actor_id='provider/tbank' AND a.action='payment.live_event_capture_committed'
    AND a.scope='order/'||o.id::text AND a.resource_ref='payment/'||pa.id::text
    AND a.reason='signed_webhook_and_bank_getstate_confirmed' AND a.policy_version='live-event-tbank-capture-v1'
    AND a.new_state->>'order_id'=o.id::text AND a.new_state->>'attempt_id'=pa.id::text AND a.new_state->>'hold_id'=h.id::text
  WHERE o.id=p_order AND o.booking_id IS NULL AND o.direct_buyer_identity_id=h.buyer_identity_id
   AND o.product_id=h.product_id AND h.product_id=e.product_id
   AND o.amount_minor=h.price_minor AND h.price_minor=e.price_minor
   AND o.currency=h.currency AND h.currency=e.currency
   AND o.amount_minor=pa.amount_minor AND o.currency=pa.currency
   AND le.amount_minor=o.amount_minor AND le.currency=o.currency
   AND le.economic_event_ref='payment/'||pa.id::text AND le.credit_account_ref=o.payout_beneficiary_ref
   AND pa.provider_reference ~ '^tbank/[^/]+/[0-9]+$'
   AND pe.provider_evidence_ref='tbank/confirmed/'||split_part(pa.provider_reference,'/',2)||'/'||split_part(pa.provider_reference,'/',3)
   AND w.provider_event_id='tbank/captured/'||split_part(pa.provider_reference,'/',2)||'/'||split_part(pa.provider_reference,'/',3)
   AND pa.provider_evidence_ref=pe.provider_evidence_ref
   AND d.selected_method_code='BANK_CARD' AND d.selected_rail_code='APGIC_PAYMENT_PROVIDER'
 );
$$;

-- Permit only scoped, one-shot event attempts. Actual bank Init transport
-- remains closed in Go; direct event attempts in isolated tests model a
-- previously accepted provider instruction. No production checkout route.
CREATE OR REPLACE FUNCTION apgic_live_event_payment_attempt_closed() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE hold_id uuid;
BEGIN
 SELECT o.live_event_hold_id INTO hold_id FROM orders o WHERE o.id=NEW.order_id;
 IF hold_id IS NULL THEN RETURN NEW; END IF;
 IF NOT EXISTS(
  SELECT 1 FROM orders o JOIN live_event_seat_holds h ON h.id=o.live_event_hold_id
  JOIN live_events e ON e.id=h.event_id JOIN products p ON p.id=o.product_id
  JOIN payment_routing_decisions d ON d.id=NEW.routing_decision_id AND d.order_id=o.id
  JOIN payment_provider_config_versions cfg ON cfg.id=d.provider_config_id
  JOIN connector_instances ci ON ci.id=cfg.provider_instance_id
  JOIN commerce_bank_seller_bindings s ON s.provider_config_id=cfg.id AND s.product_owner_ref=o.product_owner_ref
    AND s.credential_version_ref=cfg.credential_version_ref AND s.revoked_at IS NULL
  WHERE o.id=NEW.order_id AND h.id=hold_id AND h.state='ACTIVE' AND h.expires_at>clock_timestamp()
   AND e.state='PUBLISHED' AND e.starts_at>clock_timestamp() AND e.paid_reservations_enabled
   AND p.status='PUBLISHED' AND apgic_lock_product_scope(p.id)
   AND NOT apgic_account_restricted(h.buyer_identity_id)
   AND o.direct_buyer_identity_id=h.buyer_identity_id AND o.product_id=h.product_id
   AND NEW.amount_minor=o.amount_minor AND NEW.currency=o.currency AND NEW.state='CREATED'
   AND ci.provider_kind='TBANK' AND ci.capability_class='PAYMENT_PROVIDER'
   AND d.selected_method_code='BANK_CARD' AND d.selected_rail_code='APGIC_PAYMENT_PROVIDER'
 ) THEN RAISE EXCEPTION 'live event payment execution requires active canonical seat and provider route'; END IF;
 RETURN NEW;
END;
$$;

CREATE OR REPLACE FUNCTION apgic_live_event_no_free_paid_registration()
RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE price bigint;
BEGIN
 SELECT price_minor INTO price FROM live_events WHERE id=NEW.event_id;
 IF TG_OP='UPDATE' AND NEW.payment_order_id IS DISTINCT FROM OLD.payment_order_id THEN
  RAISE EXCEPTION 'live event registration payment identity is immutable';
 END IF;
 IF price=0 THEN
  IF NEW.payment_order_id IS NOT NULL THEN RAISE EXCEPTION 'free event cannot use paid registration'; END IF;
  RETURN NEW;
 END IF;
 IF NEW.payment_order_id IS NULL OR NOT EXISTS(
  SELECT 1 FROM orders o JOIN live_event_seat_holds h ON h.id=o.live_event_hold_id
  WHERE o.id=NEW.payment_order_id AND h.event_id=NEW.event_id AND h.buyer_identity_id=NEW.identity_id
   AND h.state='CONSUMED' AND apgic_live_event_capture_proven(o.id)
 ) THEN RAISE EXCEPTION 'live event paid checkout required before registration'; END IF;
 IF NEW.state='REGISTERED' AND (
  EXISTS(SELECT 1 FROM refund_requests r WHERE r.order_id=NEW.payment_order_id AND r.state IN ('REQUESTED','SENT','PENDING','AMBIGUOUS','SUCCEEDED'))
  OR (TG_OP='UPDATE' AND OLD.state='CANCELLED')
 ) THEN RAISE EXCEPTION 'paid live event registration cannot be resurrected'; END IF;
 IF NEW.state='CANCELLED' AND NOT EXISTS(
  SELECT 1 FROM refund_requests r JOIN refund_effects effect ON effect.refund_request_id=r.id
  WHERE r.order_id=NEW.payment_order_id AND r.state='SUCCEEDED'
 ) THEN RAISE EXCEPTION 'paid live event cancellation requires verified refund'; END IF;
 RETURN NEW;
END;
$$;

CREATE FUNCTION apgic_live_registration_has_access(p_registration uuid) RETURNS boolean LANGUAGE sql STABLE AS $$
 SELECT EXISTS(SELECT 1 FROM live_event_registrations r JOIN live_events e ON e.id=r.event_id
 WHERE r.id=p_registration AND r.state='REGISTERED' AND NOT apgic_account_restricted(r.identity_id)
 AND ((e.price_minor=0 AND r.payment_order_id IS NULL) OR
      (e.price_minor>0 AND r.payment_order_id IS NOT NULL AND apgic_live_event_capture_proven(r.payment_order_id)
       AND NOT EXISTS(SELECT 1 FROM refund_requests f WHERE f.order_id=r.payment_order_id AND f.state IN ('REQUESTED','SENT','PENDING','AMBIGUOUS','SUCCEEDED')))));
$$;

CREATE OR REPLACE FUNCTION apgic_live_event_seat_hold_guard() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE event live_events%ROWTYPE; occupied integer; now_at timestamptz:=clock_timestamp();
BEGIN
 IF TG_OP='UPDATE' THEN
  IF (NEW.id,NEW.event_id,NEW.buyer_identity_id,NEW.product_id,NEW.price_minor,NEW.currency,NEW.idempotency_key,NEW.created_at,NEW.expires_at)
     IS DISTINCT FROM (OLD.id,OLD.event_id,OLD.buyer_identity_id,OLD.product_id,OLD.price_minor,OLD.currency,OLD.idempotency_key,OLD.created_at,OLD.expires_at)
     OR OLD.state<>'ACTIVE' OR NEW.state NOT IN ('EXPIRED','CANCELLED','CONSUMED') OR NEW.updated_at<OLD.updated_at
     OR (NEW.state='CONSUMED' AND (OLD.expires_at<=clock_timestamp() OR NOT EXISTS(SELECT 1 FROM orders o WHERE o.live_event_hold_id=OLD.id AND apgic_live_event_capture_proven(o.id))))
     OR (NEW.state='EXPIRED' AND OLD.expires_at>now_at)
  THEN RAISE EXCEPTION 'live event seat hold lifecycle or identity invalid'; END IF;
  RETURN NEW;
 END IF;
 SELECT * INTO event FROM live_events WHERE id=NEW.event_id FOR UPDATE;
 now_at:=clock_timestamp();
 IF NOT FOUND OR event.state<>'PUBLISHED' OR NOT event.paid_reservations_enabled OR event.price_minor<=0
    OR event.starts_at<=now_at OR event.organizer_identity_id=NEW.buyer_identity_id
    OR event.product_id IS DISTINCT FROM NEW.product_id OR event.price_minor<>NEW.price_minor OR event.currency<>NEW.currency
    OR NEW.state<>'ACTIVE' OR NEW.created_at>now_at OR NEW.created_at<now_at-interval '30 seconds'
    OR NEW.expires_at>event.starts_at OR NEW.expires_at<=now_at OR NEW.updated_at<>NEW.created_at
    OR apgic_account_restricted(NEW.buyer_identity_id) OR NOT apgic_lock_product_scope(event.product_id)
    OR EXISTS(SELECT 1 FROM live_event_registrations r WHERE r.event_id=event.id AND r.identity_id=NEW.buyer_identity_id)
    OR EXISTS(SELECT 1 FROM live_event_seat_holds h WHERE h.event_id=event.id AND h.buyer_identity_id=NEW.buyer_identity_id AND h.state='CONSUMED')
    OR EXISTS(SELECT 1 FROM live_event_seat_holds previous JOIN orders o ON o.live_event_hold_id=previous.id
       JOIN payment_attempts pa ON pa.order_id=o.id
       WHERE previous.event_id=event.id AND previous.buyer_identity_id=NEW.buyer_identity_id
        AND (pa.state IN ('SENT','PENDING','AMBIGUOUS') OR (pa.state='SUCCEEDED' AND NOT EXISTS(
          SELECT 1 FROM refund_requests r JOIN refund_effects effect ON effect.refund_request_id=r.id
          WHERE r.order_id=o.id AND r.state='SUCCEEDED'))))
    OR NOT EXISTS(SELECT 1 FROM products p WHERE p.id=event.product_id AND p.status='PUBLISHED'
      AND p.owner_type='ORGANIZATION' AND p.owner_id=event.organization_id)
 THEN RAISE EXCEPTION 'live event seat hold requires current reservation quote'; END IF;
 SELECT (SELECT count(*) FROM live_event_registrations r WHERE r.event_id=event.id AND r.state='REGISTERED')
      + (SELECT count(*) FROM live_event_seat_holds h WHERE h.event_id=event.id AND h.state='ACTIVE' AND h.expires_at>now_at)
 INTO occupied;
 IF occupied>=event.capacity THEN RAISE EXCEPTION 'live event seat capacity exhausted'; END IF;
 RETURN NEW;
END;
$$;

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
  IF TG_OP='UPDATE' AND NEW.state='CANCELLED' AND EXISTS(
    SELECT 1 FROM live_event_registrations r WHERE r.event_id=NEW.id AND r.state='REGISTERED'
  ) THEN RAISE EXCEPTION 'paid event cancellation requires canonical refund policy'; END IF;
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
      OR NEW.policy_version<>'live-event-late-capture-v1' OR NEW.reason_code<>'CAPTURE_AFTER_LIVE_SEAT_CLOSED'
      OR NOT apgic_live_event_capture_proven(order_row.id)
      OR NOT EXISTS(SELECT 1 FROM live_event_seat_holds h WHERE h.id=order_row.live_event_hold_id AND h.state IN ('EXPIRED','CANCELLED'))
      OR EXISTS(SELECT 1 FROM live_event_registrations r WHERE r.payment_order_id=order_row.id)
    THEN RAISE EXCEPTION 'late live event refund requires full captured closed seat without admission'; END IF;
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
    -- Late event refunds have no registration or store entitlement to revoke.
    -- The exact captured closed-seat policy was checked at request admission.
    IF current_refund.policy_version<>'live-event-late-capture-v1'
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


CREATE FUNCTION apgic_no_live_event_store_verification() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF EXISTS(SELECT 1 FROM orders o WHERE o.id=NEW.order_id AND o.live_event_hold_id IS NOT NULL)
 THEN RAISE EXCEPTION 'live event order cannot issue store entitlement'; END IF;
 RETURN NEW;
END;
$$;
CREATE TRIGGER live_event_no_store_verification BEFORE INSERT ON store_transaction_verifications
 FOR EACH ROW EXECUTE FUNCTION apgic_no_live_event_store_verification();
