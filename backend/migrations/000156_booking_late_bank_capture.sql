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
       OR NOT EXISTS (
         SELECT 1 FROM academy_courses c
         WHERE c.product_id = order_row.product_id
       )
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

  IF NEW.booking_id IS NULL THEN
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
