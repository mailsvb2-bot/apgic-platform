-- Extend the canonical refund owner without rewriting booking history.
CREATE TABLE booking_no_show_refund_approvals (
 refund_id uuid PRIMARY KEY,
 booking_id uuid NOT NULL UNIQUE REFERENCES bookings(id),
 attempt_id uuid NOT NULL UNIQUE REFERENCES payment_attempts(id),
 audit_id uuid NOT NULL UNIQUE REFERENCES audit_records(id),
 revision bigint NOT NULL CHECK(revision>=0),
 responsibility text NOT NULL CHECK(responsibility IN ('SPECIALIST','PLATFORM')),
 source_set jsonb NOT NULL,
 approved_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 FOREIGN KEY(refund_id) REFERENCES refund_requests(id) DEFERRABLE INITIALLY DEFERRED
);
CREATE FUNCTION apgic_no_show_refund_current(p_refund uuid,p_booking uuid,p_attempt uuid)
RETURNS boolean LANGUAGE sql STABLE AS $$
 SELECT EXISTS(SELECT 1 FROM booking_no_show_refund_approvals a
 JOIN booking_no_show_responsibility r ON r.booking_id=a.booking_id
 WHERE a.refund_id=p_refund AND a.booking_id=p_booking AND a.attempt_id=p_attempt
 AND a.revision=r.revision AND a.responsibility=r.responsibility AND a.source_set=r.source_set)
$$;
CREATE FUNCTION apgic_no_show_refund_approval_guard() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 PERFORM 1 FROM bookings WHERE id=NEW.booking_id FOR UPDATE;
 IF NOT EXISTS(SELECT 1 FROM booking_no_show_responsibility r
 JOIN booking_no_show_sources s ON s.booking_id=r.booking_id
 JOIN audit_records a ON a.id=NEW.audit_id
 JOIN platform_admin_grants g ON g.identity_id::text=a.actor_id
 JOIN payment_attempts p ON p.id=NEW.attempt_id
 JOIN orders o ON o.id=p.order_id AND o.booking_id=r.booking_id
 WHERE r.booking_id=NEW.booking_id AND r.revision=NEW.revision
 AND r.responsibility=NEW.responsibility AND r.source_set=NEW.source_set
 AND a.action='platform.admin.booking.no-show.refund' AND a.scope='apgic/platform-admin'
 AND a.policy_version='booking-no-show-refund-v1'
 AND a.resource_ref='booking-no-show/'||NEW.booking_id::text
 AND a.new_state->>'refund_id'=NEW.refund_id::text
 AND a.new_state->>'attempt_id'=NEW.attempt_id::text
 AND a.new_state->>'revision'=NEW.revision::text
 AND a.new_state->>'responsibility'=NEW.responsibility
 AND a.actor_id<>s.client_identity_id::text AND a.actor_id<>s.specialist_identity_id::text
 AND g.revoked_at IS NULL AND g.granted_at<=now() AND NOT apgic_account_restricted(g.identity_id)
 AND p.state='SUCCEEDED' AND p.amount_minor=o.amount_minor AND p.currency=o.currency
 AND NOT EXISTS(SELECT 1 FROM consultation_sessions cs WHERE cs.booking_id=r.booking_id AND cs.state='COMPLETED')
 AND NOT EXISTS(SELECT 1 FROM finance_settlement_instructions f WHERE f.order_id=o.id)
 ) THEN RAISE EXCEPTION 'no-show refund approval lacks current independent evidence'; END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER booking_no_show_refund_approval_guard BEFORE INSERT ON booking_no_show_refund_approvals
 FOR EACH ROW EXECUTE FUNCTION apgic_no_show_refund_approval_guard();
CREATE TRIGGER booking_no_show_refund_approval_immutable BEFORE UPDATE OR DELETE ON booking_no_show_refund_approvals
 FOR EACH ROW EXECUTE FUNCTION apgic_reject_mutation();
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
-- Serialize the irreversible claim against attribution revision. Corrections
-- after SENT must not suppress reconciliation of the original bank operation.
CREATE FUNCTION apgic_no_show_refund_claim_guard() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF OLD.state='REQUESTED' AND NEW.state='SENT' AND OLD.policy_version='booking-no-show-refund-v1' THEN
  PERFORM 1 FROM bookings WHERE id=OLD.booking_id FOR UPDATE;
  IF NOT apgic_no_show_refund_current(OLD.id,OLD.booking_id,OLD.original_payment_attempt_id) THEN
   RAISE EXCEPTION 'no-show refund authorization is stale';
  END IF;
 END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER no_show_refund_claim_guard BEFORE UPDATE ON refund_requests
 FOR EACH ROW EXECUTE FUNCTION apgic_no_show_refund_claim_guard();
REVOKE ALL ON booking_no_show_refund_approvals FROM PUBLIC;
