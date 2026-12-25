BEGIN;
-- Existing store event/projection authority. No new billing or entitlement owner.
CREATE OR REPLACE FUNCTION apgic_apply_store_lifecycle_event(
  p_event_id uuid,
  p_effect_id uuid,
  p_provider_instance_id uuid,
  p_provider_event_id text,
  p_external_transaction_id text,
  p_subscription_ref text,
  p_identity_id uuid,
  p_entitlement_id uuid,
  p_provider_sequence bigint,
  p_event_type text,
  p_amount_minor bigint,
  p_currency text,
  p_provider_evidence_ref text,
  p_ledger_entry_id uuid,
  p_occurred_at timestamptz
)
RETURNS TABLE(applied boolean, reason_code text)
LANGUAGE plpgsql
AS $$
DECLARE
  inserted_event boolean := false;
  existing_event store_subscription_lifecycle_events%ROWTYPE;
  bound_entitlement store_entitlements%ROWTYPE;
  current_projection store_subscription_projections%ROWTYPE;
  next_subscription_state text;
  next_entitlement_state text;
  entitlement_effect text;
  ledger_effect text;
BEGIN
  -- The initial projection must be serialized as well as subsequent ones.
  -- No second subscription can claim an existing entitlement or reuse an
  -- already-bound provider subscription identity with another entitlement.
  PERFORM pg_advisory_xact_lock(hashtextextended('store-lifecycle/'||p_provider_instance_id::text||'/'||p_subscription_ref,0));
  SELECT * INTO bound_entitlement FROM store_entitlements WHERE id=p_entitlement_id FOR UPDATE;
  IF NOT FOUND OR bound_entitlement.identity_id<>p_identity_id OR bound_entitlement.kind<>'SUBSCRIPTION'
    OR NOT EXISTS(SELECT 1 FROM store_transaction_verifications v WHERE v.id=bound_entitlement.verification_id
      AND v.identity_id=p_identity_id AND v.provider_instance_id=p_provider_instance_id AND v.entitlement_kind='SUBSCRIPTION')
  THEN RAISE EXCEPTION 'store lifecycle binding does not match verified subscription'; END IF;
  IF EXISTS(SELECT 1 FROM store_subscription_projections p WHERE
    (p.provider_instance_id=p_provider_instance_id AND p.subscription_ref=p_subscription_ref
      AND (p.entitlement_id<>p_entitlement_id OR p.identity_id<>p_identity_id))
    OR (p.entitlement_id=p_entitlement_id AND
      (p.provider_instance_id<>p_provider_instance_id OR p.subscription_ref<>p_subscription_ref OR p.identity_id<>p_identity_id)))
  THEN RAISE EXCEPTION 'store lifecycle identity conflicts with canonical projection'; END IF;
  IF EXISTS(SELECT 1 FROM store_subscription_lifecycle_events previous WHERE
    (previous.provider_instance_id=p_provider_instance_id AND previous.subscription_ref=p_subscription_ref
      AND (previous.entitlement_id<>p_entitlement_id OR previous.identity_id<>p_identity_id))
    OR (previous.entitlement_id=p_entitlement_id AND
      (previous.provider_instance_id<>p_provider_instance_id OR previous.subscription_ref<>p_subscription_ref OR previous.identity_id<>p_identity_id)))
  THEN RAISE EXCEPTION 'store lifecycle identity conflicts with historical evidence'; END IF;

  INSERT INTO store_subscription_lifecycle_events (
    id, provider_instance_id, provider_event_id, external_transaction_id,
    subscription_ref, identity_id, entitlement_id, provider_sequence,
    event_type, amount_minor, currency, provider_evidence_ref,
    ledger_entry_id, occurred_at
  ) VALUES (
    p_event_id, p_provider_instance_id, p_provider_event_id, p_external_transaction_id,
    p_subscription_ref, p_identity_id, p_entitlement_id, p_provider_sequence,
    p_event_type, p_amount_minor, p_currency, p_provider_evidence_ref,
    p_ledger_entry_id, p_occurred_at
  )
  ON CONFLICT (provider_instance_id, provider_event_id) DO NOTHING;

  inserted_event := FOUND;
  IF NOT inserted_event THEN
    SELECT * INTO existing_event FROM store_subscription_lifecycle_events
       WHERE provider_instance_id=p_provider_instance_id AND provider_event_id=p_provider_event_id;
    IF NOT FOUND OR existing_event.external_transaction_id IS DISTINCT FROM p_external_transaction_id
       OR existing_event.subscription_ref IS DISTINCT FROM p_subscription_ref
       OR existing_event.identity_id IS DISTINCT FROM p_identity_id
       OR existing_event.entitlement_id IS DISTINCT FROM p_entitlement_id
       OR existing_event.provider_sequence IS DISTINCT FROM p_provider_sequence
       OR existing_event.event_type IS DISTINCT FROM p_event_type
       OR existing_event.amount_minor IS DISTINCT FROM p_amount_minor
       OR existing_event.currency IS DISTINCT FROM p_currency
       OR existing_event.provider_evidence_ref IS DISTINCT FROM p_provider_evidence_ref
       OR existing_event.ledger_entry_id IS DISTINCT FROM p_ledger_entry_id
       OR existing_event.occurred_at IS DISTINCT FROM p_occurred_at
    THEN RAISE EXCEPTION 'store lifecycle duplicate identity has contradictory evidence'; END IF;
    RETURN QUERY SELECT false, 'STORE_EVENT_DUPLICATE';
    RETURN;
  END IF;

  SELECT *
  INTO current_projection
  FROM store_subscription_projections
  WHERE provider_instance_id = p_provider_instance_id
    AND subscription_ref = p_subscription_ref
  FOR UPDATE;

  IF FOUND AND p_provider_sequence <= current_projection.last_provider_sequence THEN
    RETURN QUERY SELECT false, 'STORE_EVENT_STALE';
    RETURN;
  END IF;

  -- A failed/ended period cannot be reopened by a non-financial grace
  -- observation. Only a new distinct verified renewal can reactivate it.
  IF (p_event_type='GRACE_STARTED' AND current_projection.subscription_state IN ('HOLD','EXPIRED','REVOKED'))
     OR (p_event_type IN ('GRACE_STARTED','HOLD_STARTED','EXPIRED') AND current_projection.subscription_state='REVOKED')
     OR (p_event_type='HOLD_STARTED' AND current_projection.subscription_state='EXPIRED')
  THEN RAISE EXCEPTION 'store lifecycle requires a verified renewal after access ended'; END IF;

  IF p_event_type IN ('RENEWAL','REFUND','CHARGEBACK') THEN
    -- Exact financial fact may be applied once even under a different
    -- transport event ID. Row/advisory locks fence concurrent attempts.
    PERFORM pg_advisory_xact_lock(hashtextextended('store-financial/'||p_provider_instance_id::text||'/'||p_event_type||'/'||p_external_transaction_id,0));
    PERFORM 1 FROM ledger_entries WHERE id=p_ledger_entry_id FOR UPDATE;
    IF EXISTS(SELECT 1 FROM store_transaction_verifications original
      WHERE original.id=bound_entitlement.verification_id AND
       (original.ledger_entry_id=p_ledger_entry_id OR
        (p_event_type='RENEWAL' AND original.external_transaction_id=p_external_transaction_id)))
    THEN RAISE EXCEPTION 'store lifecycle renewal/reversal cannot reuse original capture'; END IF;
    IF EXISTS(SELECT 1 FROM store_lifecycle_effects effect JOIN store_subscription_lifecycle_events applied_event ON applied_event.id=effect.lifecycle_event_id
     WHERE effect.ledger_entry_id=p_ledger_entry_id OR
       (applied_event.provider_instance_id=p_provider_instance_id AND applied_event.event_type=p_event_type
        AND applied_event.external_transaction_id=p_external_transaction_id))
    THEN RAISE EXCEPTION 'store lifecycle financial evidence already applied'; END IF;
  END IF;

  CASE p_event_type
    WHEN 'RENEWAL' THEN
      next_subscription_state := 'ACTIVE';
      next_entitlement_state := 'ACTIVE';
      entitlement_effect := 'ACTIVATE';
      ledger_effect := 'RENEWAL_CAPTURE';
    WHEN 'REFUND' THEN
      next_subscription_state := 'REVOKED';
      next_entitlement_state := 'REVOKED';
      entitlement_effect := 'REVOKE';
      ledger_effect := 'REFUND';
    WHEN 'CHARGEBACK' THEN
      next_subscription_state := 'REVOKED';
      next_entitlement_state := 'REVOKED';
      entitlement_effect := 'REVOKE';
      ledger_effect := 'CHARGEBACK';
    WHEN 'REVOCATION' THEN
      next_subscription_state := 'REVOKED';
      next_entitlement_state := 'REVOKED';
      entitlement_effect := 'REVOKE';
      ledger_effect := 'NONE';
    WHEN 'GRACE_STARTED' THEN
      next_subscription_state := 'GRACE';
      next_entitlement_state := 'ACTIVE';
      entitlement_effect := 'KEEP';
      ledger_effect := 'NONE';
    WHEN 'HOLD_STARTED' THEN
      next_subscription_state := 'HOLD';
      next_entitlement_state := 'ACTIVE';
      entitlement_effect := 'KEEP';
      ledger_effect := 'NONE';
    WHEN 'EXPIRED' THEN
      next_subscription_state := 'EXPIRED';
      next_entitlement_state := 'EXPIRED';
      entitlement_effect := 'EXPIRE';
      ledger_effect := 'NONE';
    ELSE
      RAISE EXCEPTION 'unsupported store lifecycle event type';
  END CASE;

  INSERT INTO store_lifecycle_effects (
    id, lifecycle_event_id, entitlement_effect, ledger_effect,
    ledger_entry_id, applied_at
  ) VALUES (
    p_effect_id, p_event_id, entitlement_effect, ledger_effect,
    CASE WHEN ledger_effect = 'NONE' THEN NULL ELSE p_ledger_entry_id END,
    p_occurred_at
  );

  IF current_projection.provider_instance_id IS NULL THEN
    INSERT INTO store_subscription_projections (
      provider_instance_id, subscription_ref, identity_id, entitlement_id,
      subscription_state, entitlement_state, last_provider_sequence,
      last_event_id, applied_event_count, updated_at
    ) VALUES (
      p_provider_instance_id, p_subscription_ref, p_identity_id, p_entitlement_id,
      next_subscription_state, next_entitlement_state, p_provider_sequence,
      p_event_id, 1, p_occurred_at
    );
  ELSE
    UPDATE store_subscription_projections
    SET subscription_state = next_subscription_state,
        entitlement_state = next_entitlement_state,
        last_provider_sequence = p_provider_sequence,
        last_event_id = p_event_id,
        applied_event_count = applied_event_count + 1,
        updated_at = p_occurred_at
    WHERE provider_instance_id = p_provider_instance_id
      AND subscription_ref = p_subscription_ref;
  END IF;

  RETURN QUERY SELECT true, 'STORE_EVENT_APPLIED';
END;
$$;


-- Validate projection source on inserts as well. Existing historic
-- inconsistent records are not rewritten; the read gate below denies them.
CREATE OR REPLACE FUNCTION apgic_store_subscription_projection_guard()
RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE event store_subscription_lifecycle_events%ROWTYPE;
DECLARE effect store_lifecycle_effects%ROWTYPE;
BEGIN
 IF TG_OP='UPDATE' THEN
  IF NEW.provider_instance_id<>OLD.provider_instance_id OR NEW.subscription_ref<>OLD.subscription_ref
    OR NEW.identity_id<>OLD.identity_id OR NEW.entitlement_id<>OLD.entitlement_id
  THEN RAISE EXCEPTION 'store subscription projection identity is immutable'; END IF;
  IF NEW.last_provider_sequence<=OLD.last_provider_sequence OR NEW.applied_event_count<>OLD.applied_event_count+1
    OR NEW.updated_at<OLD.updated_at
  THEN RAISE EXCEPTION 'store subscription projection must advance monotonically'; END IF;
 ELSIF NEW.applied_event_count<>1 THEN RAISE EXCEPTION 'new store projection must start with one applied event';
 END IF;
 PERFORM 1 FROM store_entitlements WHERE id=NEW.entitlement_id FOR UPDATE;
 IF EXISTS(SELECT 1 FROM store_subscription_projections p WHERE p.entitlement_id=NEW.entitlement_id
  AND (p.provider_instance_id<>NEW.provider_instance_id OR p.subscription_ref<>NEW.subscription_ref))
 THEN RAISE EXCEPTION 'store entitlement already has a different subscription projection'; END IF;
 SELECT * INTO event FROM store_subscription_lifecycle_events WHERE id=NEW.last_event_id;
 SELECT * INTO effect FROM store_lifecycle_effects WHERE lifecycle_event_id=NEW.last_event_id;
 IF event.id IS NULL OR effect.id IS NULL OR event.provider_instance_id<>NEW.provider_instance_id
  OR event.subscription_ref<>NEW.subscription_ref OR event.identity_id<>NEW.identity_id
  OR event.entitlement_id<>NEW.entitlement_id OR event.provider_sequence<>NEW.last_provider_sequence
  OR event.occurred_at<>NEW.updated_at
  OR NEW.subscription_state<>(CASE event.event_type WHEN 'RENEWAL' THEN 'ACTIVE' WHEN 'GRACE_STARTED' THEN 'GRACE'
       WHEN 'HOLD_STARTED' THEN 'HOLD' WHEN 'EXPIRED' THEN 'EXPIRED' ELSE 'REVOKED' END)
  OR NEW.entitlement_state<>(CASE event.event_type WHEN 'EXPIRED' THEN 'EXPIRED'
       WHEN 'REFUND' THEN 'REVOKED' WHEN 'REVOCATION' THEN 'REVOKED' WHEN 'CHARGEBACK' THEN 'REVOKED' ELSE 'ACTIVE' END)
  OR effect.entitlement_effect<>(CASE event.event_type WHEN 'RENEWAL' THEN 'ACTIVATE' WHEN 'EXPIRED' THEN 'EXPIRE'
       WHEN 'REFUND' THEN 'REVOKE' WHEN 'REVOCATION' THEN 'REVOKE' WHEN 'CHARGEBACK' THEN 'REVOKE' ELSE 'KEEP' END)
  OR effect.ledger_effect<>(CASE event.event_type WHEN 'RENEWAL' THEN 'RENEWAL_CAPTURE' WHEN 'REFUND' THEN 'REFUND'
       WHEN 'CHARGEBACK' THEN 'CHARGEBACK' ELSE 'NONE' END)
  OR effect.ledger_entry_id IS DISTINCT FROM event.ledger_entry_id OR effect.applied_at<>event.occurred_at
 THEN RAISE EXCEPTION 'store projection does not match applied canonical event'; END IF;
 RETURN NEW;
END;
$$;
DROP TRIGGER store_subscription_projections_update_guard ON store_subscription_projections;
CREATE TRIGGER store_subscription_projections_update_guard BEFORE INSERT OR UPDATE ON store_subscription_projections
 FOR EACH ROW EXECUTE FUNCTION apgic_store_subscription_projection_guard();

-- One effective read owner shared by user history and existing learning
-- access. A provider HOLD is not an entitlement to continue using a service.
-- Initial verified paid access is preserved; no expiry date is invented.
CREATE OR REPLACE FUNCTION apgic_store_subscription_access_status(p_entitlement uuid)
RETURNS text LANGUAGE sql STABLE AS $$
 WITH verified AS(
 SELECT t.id,t.identity_id,t.state,t.verification_id,v.provider_instance_id
 FROM store_entitlements t
 JOIN store_transaction_verifications v ON v.id=t.verification_id AND v.identity_id=t.identity_id
    AND v.product_ref=t.product_ref AND v.entitlement_kind=t.kind
 JOIN orders o ON o.id=v.order_id
 JOIN payment_attempts pa ON pa.id=v.payment_attempt_id AND pa.order_id=o.id AND pa.state='SUCCEEDED'
    AND pa.amount_minor=o.amount_minor AND pa.currency=o.currency
 JOIN payment_routing_decisions r ON r.id=pa.routing_decision_id AND r.selected_rail_code='STORE_BILLING'
 JOIN payment_provider_config_versions cfg ON cfg.id=r.provider_config_id AND cfg.provider_instance_id=v.provider_instance_id
 JOIN payment_effects pe ON pe.id=v.payment_effect_id AND pe.attempt_id=pa.id AND pe.effect_kind='CAPTURED'
    AND pe.ledger_entry_id=v.ledger_entry_id
 JOIN ledger_entries le ON le.id=v.ledger_entry_id AND le.provider_evidence_ref=pe.provider_evidence_ref
 JOIN bookings b ON b.id=o.booking_id AND b.client_identity_id=t.identity_id
 WHERE t.id=p_entitlement AND t.kind='SUBSCRIPTION'
 ), current_projection AS(
 SELECT p.*,v.state AS base_state,v.identity_id AS verified_identity,v.provider_instance_id AS verified_provider
 FROM verified v JOIN store_subscription_projections p ON p.entitlement_id=v.id
 ), checked AS(
 SELECT p.*,e.id AS event_id,f.id AS effect_id
 FROM current_projection p
 LEFT JOIN store_subscription_lifecycle_events e ON e.id=p.last_event_id AND e.provider_instance_id=p.provider_instance_id
  AND e.subscription_ref=p.subscription_ref AND e.entitlement_id=p.entitlement_id AND e.identity_id=p.identity_id
  AND e.provider_sequence=p.last_provider_sequence AND e.occurred_at=p.updated_at
  AND p.subscription_state=CASE e.event_type WHEN 'RENEWAL' THEN 'ACTIVE' WHEN 'GRACE_STARTED' THEN 'GRACE'
      WHEN 'HOLD_STARTED' THEN 'HOLD' WHEN 'EXPIRED' THEN 'EXPIRED' ELSE 'REVOKED' END
  AND p.entitlement_state=CASE e.event_type WHEN 'EXPIRED' THEN 'EXPIRED'
      WHEN 'REFUND' THEN 'REVOKED' WHEN 'REVOCATION' THEN 'REVOKED' WHEN 'CHARGEBACK' THEN 'REVOKED' ELSE 'ACTIVE' END
 LEFT JOIN store_lifecycle_effects f ON f.lifecycle_event_id=e.id AND f.ledger_entry_id IS NOT DISTINCT FROM e.ledger_entry_id AND f.applied_at=e.occurred_at
   AND f.entitlement_effect=CASE e.event_type WHEN 'RENEWAL' THEN 'ACTIVATE' WHEN 'EXPIRED' THEN 'EXPIRE'
      WHEN 'REFUND' THEN 'REVOKE' WHEN 'REVOCATION' THEN 'REVOKE' WHEN 'CHARGEBACK' THEN 'REVOKE' ELSE 'KEEP' END
   AND f.ledger_effect=CASE e.event_type WHEN 'RENEWAL' THEN 'RENEWAL_CAPTURE' WHEN 'REFUND' THEN 'REFUND'
      WHEN 'CHARGEBACK' THEN 'CHARGEBACK' ELSE 'NONE' END
 )
 SELECT CASE WHEN NOT EXISTS(SELECT 1 FROM verified) THEN 'UNVERIFIED'
  WHEN EXISTS(SELECT 1 FROM verified WHERE state='REVOKED') THEN 'REVOKED'
  WHEN EXISTS(SELECT 1 FROM verified WHERE state='EXPIRED') THEN 'EXPIRED'
  WHEN (SELECT count(*) FROM checked)>1 OR EXISTS(SELECT 1 FROM checked WHERE event_id IS NULL OR effect_id IS NULL
    OR verified_identity<>identity_id OR verified_provider<>provider_instance_id) THEN 'REVIEW_REQUIRED'
  WHEN EXISTS(
    SELECT 1 FROM checked p JOIN store_subscription_lifecycle_events loss ON loss.entitlement_id=p.entitlement_id
     AND loss.provider_instance_id=p.provider_instance_id AND loss.subscription_ref=p.subscription_ref
     AND loss.provider_sequence<=p.last_provider_sequence AND loss.event_type IN ('HOLD_STARTED','EXPIRED','REFUND','REVOCATION','CHARGEBACK')
    JOIN store_lifecycle_effects loss_effect ON loss_effect.lifecycle_event_id=loss.id
    WHERE p.subscription_state IN ('ACTIVE','GRACE') AND NOT EXISTS(
      SELECT 1 FROM store_subscription_lifecycle_events renewal JOIN store_lifecycle_effects renewal_effect
      ON renewal_effect.lifecycle_event_id=renewal.id AND renewal_effect.ledger_effect='RENEWAL_CAPTURE'
      WHERE renewal.entitlement_id=p.entitlement_id AND renewal.provider_instance_id=p.provider_instance_id
      AND renewal.subscription_ref=p.subscription_ref AND renewal.event_type='RENEWAL'
      AND renewal.provider_sequence>loss.provider_sequence AND renewal.provider_sequence<=p.last_provider_sequence
    )) THEN 'REVIEW_REQUIRED'
  WHEN NOT EXISTS(SELECT 1 FROM checked) AND EXISTS(
    SELECT 1 FROM verified v JOIN store_subscription_lifecycle_events e ON e.entitlement_id=v.id
    JOIN store_lifecycle_effects f ON f.lifecycle_event_id=e.id) THEN 'REVIEW_REQUIRED'
  WHEN NOT EXISTS(SELECT 1 FROM checked) THEN 'INITIAL_PURCHASE'
  ELSE (SELECT subscription_state FROM checked LIMIT 1) END
$$;

CREATE OR REPLACE FUNCTION academy_entitlement_is_active(p_entitlement uuid)
RETURNS boolean LANGUAGE sql STABLE AS $academy_entitlement_access$
 SELECT EXISTS(
  SELECT 1 FROM store_entitlements t
  WHERE t.id=p_entitlement AND t.kind='FREE'
    AND t.state='ACTIVE' AND t.verification_id IS NULL
 ) OR EXISTS(
  SELECT 1 FROM store_entitlements t
  JOIN store_transaction_verifications sv ON sv.id=t.verification_id
   AND sv.identity_id=t.identity_id AND sv.product_ref=t.product_ref
  JOIN orders o ON o.id=sv.order_id AND o.product_id::text=t.product_ref
  JOIN payment_attempts pa ON pa.id=sv.payment_attempt_id
   AND pa.order_id=o.id AND pa.state='SUCCEEDED'
   AND pa.amount_minor=o.amount_minor AND pa.currency=o.currency
  JOIN payment_effects pe ON pe.id=sv.payment_effect_id
   AND pe.attempt_id=pa.id AND pe.effect_kind='CAPTURED'
   AND pe.ledger_entry_id=sv.ledger_entry_id
  JOIN ledger_entries le ON le.id=sv.ledger_entry_id
   AND le.provider_evidence_ref=pe.provider_evidence_ref
  WHERE t.id=p_entitlement AND t.state='ACTIVE' AND t.kind<>'FREE'
   AND (t.kind<>'SUBSCRIPTION' OR apgic_store_subscription_access_status(t.id) IN ('INITIAL_PURCHASE','ACTIVE','GRACE'))
   AND NOT EXISTS(SELECT 1 FROM store_subscription_projections projection
    WHERE projection.entitlement_id=t.id
      AND (projection.identity_id IS DISTINCT FROM t.identity_id
       OR projection.entitlement_state<>'ACTIVE'))
 );
$academy_entitlement_access$;


COMMIT;
