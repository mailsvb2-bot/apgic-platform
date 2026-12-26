-- Explicit immutable purchased terms for existing non-monetary entitlement
-- owner. No existing product/order is automatically reclassified as a pack.
CREATE TABLE noncash_ai_package_terms(
 id uuid PRIMARY KEY,
 product_id uuid NOT NULL REFERENCES products(id),
 store_policy_snapshot_id uuid NOT NULL REFERENCES store_policy_snapshots(id),
 store_code text NOT NULL CHECK(btrim(store_code)<>''),
 method_code text NOT NULL CHECK(method_code IN ('APPLE_IAP','GOOGLE_PLAY_BILLING')),
 session_units integer NOT NULL CHECK(session_units BETWEEN 1 AND 10000),
 validity_seconds integer NOT NULL CHECK(validity_seconds BETWEEN 1 AND 31536000),
 created_at timestamptz NOT NULL DEFAULT clock_timestamp()
);
CREATE FUNCTION apgic_noncash_ai_package_terms_guard() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 -- Terms cannot be backdated into an already-created purchase.
 NEW.created_at:=clock_timestamp();
 IF NOT EXISTS(SELECT 1 FROM store_policy_rules r JOIN store_policy_snapshots s ON s.id=r.snapshot_id
  WHERE r.snapshot_id=NEW.store_policy_snapshot_id AND r.product_type='AI_SESSION_PACKAGE'
   AND r.store_code=NEW.store_code AND r.enabled AND r.rail_code='STORE_BILLING'
   AND s.effective_at<=NEW.created_at
   AND (NEW.method_code='APPLE_IAP' AND r.surface='IOS' OR NEW.method_code='GOOGLE_PLAY_BILLING' AND r.surface='ANDROID'))
 THEN RAISE EXCEPTION 'AI package terms require explicitly approved store package policy'; END IF;
 RETURN NEW;
END;
$$;
CREATE TRIGGER noncash_ai_package_terms_guard BEFORE INSERT ON noncash_ai_package_terms
 FOR EACH ROW EXECUTE FUNCTION apgic_noncash_ai_package_terms_guard();
CREATE TRIGGER noncash_ai_package_terms_immutable BEFORE UPDATE OR DELETE ON noncash_ai_package_terms
 FOR EACH ROW EXECUTE FUNCTION apgic_reject_mutation();
-- The existing model deployment is the authority that chooses whether a
-- package is required. Existing free/safety paths stay unchanged (NULL).
ALTER TABLE persona_model_deployments ADD COLUMN ai_package_product_id uuid REFERENCES products(id);
ALTER TABLE noncash_entitlement_entries DROP CONSTRAINT noncash_entitlement_entries_unit_kind_check;
ALTER TABLE noncash_entitlement_entries ADD CONSTRAINT noncash_entitlement_entries_unit_kind_check
 CHECK(unit_kind IN ('CREDITS','ORGANIZATION_BUDGET','GROWTH_BUDGET','AI_SESSIONS'));

-- Exact immutable checkout binding; absent package-specific offer and price
-- source is a denial. No Academy purchase, ordinary consultation or live
-- event checkout can match these reserved source references. Current public
-- checkout does not issue them; no package availability is implied.
CREATE VIEW noncash_ai_package_purchases AS
 SELECT t.id AS entitlement_id,t.identity_id,v.id AS verification_id,o.id AS order_id,o.product_id,
 terms.id AS terms_id,terms.session_units,pe.occurred_at AS captured_at,
 pe.occurred_at+make_interval(secs=>terms.validity_seconds) AS valid_until,
 CASE WHEN t.state='EXPIRED' THEN 'EXPIRED'
  WHEN t.state='REVOKED' OR EXISTS(SELECT 1 FROM refund_requests r JOIN refund_effects f ON f.refund_request_id=r.id
     WHERE r.original_payment_attempt_id=pa.id) THEN 'REVOKED'
  WHEN apgic_account_restricted(t.identity_id) THEN 'RESTRICTED'
  WHEN pe.occurred_at>clock_timestamp() THEN 'UNVERIFIED'
  WHEN pe.occurred_at+make_interval(secs=>terms.validity_seconds)<=clock_timestamp() THEN 'EXPIRED'
  ELSE 'ACTIVE' END AS access_state
 FROM store_entitlements t
 JOIN store_transaction_verifications v ON v.id=t.verification_id AND v.identity_id=t.identity_id
  AND v.product_ref=t.product_ref AND v.entitlement_kind=t.kind AND v.entitlement_kind='ONE_TIME'
 JOIN orders o ON o.id=v.order_id AND o.product_id::text=t.product_ref AND o.booking_id IS NOT NULL
 JOIN bookings b ON b.id=o.booking_id AND b.client_identity_id=t.identity_id
 JOIN payment_attempts pa ON pa.id=v.payment_attempt_id AND pa.order_id=o.id AND pa.state='SUCCEEDED'
  AND pa.amount_minor=o.amount_minor AND pa.currency=o.currency
 JOIN payment_routing_decisions route ON route.id=pa.routing_decision_id AND route.selected_rail_code='STORE_BILLING'
 JOIN payment_provider_config_versions cfg ON cfg.id=route.provider_config_id AND cfg.provider_instance_id=v.provider_instance_id
 JOIN payment_effects pe ON pe.id=v.payment_effect_id AND pe.attempt_id=pa.id AND pe.effect_kind='CAPTURED'
  AND pe.ledger_entry_id=v.ledger_entry_id
 JOIN ledger_entries le ON le.id=v.ledger_entry_id AND le.provider_evidence_ref=pe.provider_evidence_ref
  AND le.amount_minor=pa.amount_minor AND le.currency=pa.currency
 JOIN noncash_ai_package_terms terms ON terms.product_id=o.product_id
  AND terms.store_policy_snapshot_id=v.policy_snapshot_id AND terms.method_code=route.selected_method_code
  AND o.price_source_ref='noncash-package/terms/'||terms.id::text
  AND o.pricing_policy_version='noncash-package/'||terms.id::text
 JOIN store_commerce_decisions d ON d.snapshot_id=terms.store_policy_snapshot_id AND d.identity_id=t.identity_id
  AND d.product_ref=t.product_ref AND d.product_type='AI_SESSION_PACKAGE' AND d.store_code=terms.store_code
  AND d.outcome='ALLOWED' AND d.rail_code='STORE_BILLING' AND o.offer_ref='store-commerce/decision/'||d.id::text
  AND (terms.method_code='APPLE_IAP' AND d.surface='IOS' OR terms.method_code='GOOGLE_PLAY_BILLING' AND d.surface='ANDROID')
 WHERE terms.created_at<=d.decided_at AND d.decided_at<=o.captured_at AND o.captured_at<=pe.occurred_at
 AND pe.occurred_at<=v.verified_at AND v.verified_at<=clock_timestamp() AND t.activated_at>=v.verified_at;

-- Reservation binds one actual PENDING session. Its finite lease and the
-- existing avatar lifecycle determine availability; no parallel counter.
CREATE TABLE noncash_ai_package_reservations(
 session_id uuid PRIMARY KEY REFERENCES avatar_sessions(id),
 entitlement_id uuid NOT NULL REFERENCES store_entitlements(id),
 reserved_at timestamptz NOT NULL,
 expires_at timestamptz NOT NULL CHECK(expires_at>reserved_at)
);
CREATE INDEX noncash_ai_package_entitlement_reservations_idx ON noncash_ai_package_reservations(entitlement_id,expires_at);
CREATE TRIGGER noncash_ai_package_reservations_immutable BEFORE UPDATE OR DELETE ON noncash_ai_package_reservations
 FOR EACH ROW EXECUTE FUNCTION apgic_reject_mutation();
CREATE FUNCTION apgic_noncash_ai_package_reservation_guard() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE package noncash_ai_package_purchases%ROWTYPE;
BEGIN
 PERFORM 1 FROM store_entitlements WHERE id=NEW.entitlement_id FOR UPDATE;
 SELECT * INTO package FROM noncash_ai_package_purchases WHERE entitlement_id=NEW.entitlement_id;
 IF NOT FOUND OR package.access_state<>'ACTIVE' OR package.session_units<=
   (SELECT coalesce(sum(units),0) FROM noncash_entitlement_entries WHERE account_ref='store-entitlement/'||NEW.entitlement_id::text AND unit_kind='AI_SESSIONS' AND event_kind='SPEND')+
   (SELECT count(*) FROM noncash_ai_package_reservations r JOIN avatar_sessions s ON s.id=r.session_id WHERE r.entitlement_id=NEW.entitlement_id AND s.state='PENDING' AND r.expires_at>clock_timestamp())
  OR NEW.reserved_at>clock_timestamp() OR NEW.expires_at<=clock_timestamp()
 THEN RAISE EXCEPTION 'verified AI session package unavailable' USING ERRCODE='P1001'; END IF;
 IF NOT EXISTS(SELECT 1 FROM avatar_sessions s JOIN persona_model_deployments m ON m.policy_version=s.policy_version
   JOIN noncash_ai_package_purchases p ON p.product_id=m.ai_package_product_id AND p.identity_id=s.user_id
   WHERE s.id=NEW.session_id AND s.state='PENDING' AND p.entitlement_id=NEW.entitlement_id
     AND p.access_state='ACTIVE' AND NEW.reserved_at>=s.created_at AND NEW.expires_at<=p.valid_until
     AND NEW.expires_at<=NEW.reserved_at+interval '2 minutes')
 THEN RAISE EXCEPTION 'AI package reservation requires exact owned active package and pending session'; END IF;
 RETURN NEW;
END;
$$;
CREATE TRIGGER noncash_ai_package_reservation_guard BEFORE INSERT ON noncash_ai_package_reservations
 FOR EACH ROW EXECUTE FUNCTION apgic_noncash_ai_package_reservation_guard();

CREATE FUNCTION apgic_noncash_ai_package_used(p_entitlement uuid) RETURNS bigint LANGUAGE sql STABLE AS $$
 SELECT coalesce(sum(units),0)::bigint FROM noncash_entitlement_entries
 WHERE account_ref='store-entitlement/'||p_entitlement::text AND unit_kind='AI_SESSIONS' AND event_kind='SPEND'
$$;
CREATE FUNCTION apgic_noncash_ai_package_reserved(p_entitlement uuid) RETURNS bigint LANGUAGE sql AS $$
 SELECT count(*) FROM noncash_ai_package_reservations r JOIN avatar_sessions s ON s.id=r.session_id
 WHERE r.entitlement_id=p_entitlement AND s.state='PENDING' AND r.expires_at>clock_timestamp()
$$;

-- Preserve original ledger rules for all existing noncash categories.
-- New AI session units can only originate in the exact captured package.
CREATE OR REPLACE FUNCTION apgic_noncash_entitlement_guard() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE available bigint; package noncash_ai_package_purchases%ROWTYPE; entitlement uuid; session uuid;
BEGIN
 IF NEW.unit_kind='AI_SESSIONS' THEN
  NEW.occurred_at:=clock_timestamp();
  IF NEW.account_ref !~ '^store-entitlement/[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$'
  THEN RAISE EXCEPTION 'AI package units require immutable purchase account'; END IF;
  entitlement:=substring(NEW.account_ref from 19)::uuid;
  PERFORM 1 FROM store_entitlements WHERE id=entitlement FOR UPDATE;
  SELECT * INTO package FROM noncash_ai_package_purchases WHERE entitlement_id=entitlement;
  IF NOT FOUND OR package.access_state<>'ACTIVE' OR NEW.policy_version<>package.terms_id::text
  THEN RAISE EXCEPTION 'AI package units require verified active purchase'; END IF;
  IF NEW.event_kind='GRANT' THEN
   IF NEW.units<>package.session_units OR NEW.source_ref<>'purchase/'||package.verification_id::text
    OR NEW.idempotency_key<>'ai-package-grant/'||entitlement::text
   THEN RAISE EXCEPTION 'AI package grant must match immutable purchased terms'; END IF;
  ELSIF NEW.event_kind='SPEND' THEN
   IF NEW.source_ref !~ '^avatar-session/[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$'
   THEN RAISE EXCEPTION 'AI package spend requires exact session'; END IF;
   session:=substring(NEW.source_ref from 16)::uuid;
   IF NEW.units<>1 OR NEW.idempotency_key<>'ai-package-session/'||session::text OR NOT EXISTS(
    SELECT 1 FROM noncash_ai_package_reservations r JOIN avatar_sessions s ON s.id=r.session_id
    WHERE r.session_id=session AND r.entitlement_id=entitlement AND r.expires_at>clock_timestamp()
     AND s.user_id=package.identity_id AND s.state='ACTIVE' AND s.started_at IS NOT NULL
     AND s.provider_session_ref IS NOT NULL AND btrim(s.provider_session_ref)<>'')
   THEN RAISE EXCEPTION 'AI package spend requires provider-accepted reserved session'; END IF;
  ELSE RAISE EXCEPTION 'AI package expiry is a read-time entitlement boundary, not a financial event'; END IF;
 END IF;
 PERFORM pg_advisory_xact_lock(hashtext(NEW.account_ref || ':' || NEW.unit_kind));
 SELECT coalesce(sum(CASE WHEN event_kind='GRANT' THEN units WHEN event_kind IN ('SPEND','EXPIRE') THEN -units ELSE 0 END),0)
 INTO available FROM noncash_entitlement_entries WHERE account_ref=NEW.account_ref AND unit_kind=NEW.unit_kind;
 IF NEW.event_kind IN ('SPEND','EXPIRE') AND NEW.units>available THEN RAISE EXCEPTION 'insufficient non-cash entitlement units'; END IF;
 RETURN NEW;
END;
$$;

-- Existing actual session writer automatically reserves a unit on admission
-- and only spends upon provider-confirmed activation. Failed/expired pending
-- reservations release availability without manufacturing another grant.
CREATE FUNCTION apgic_avatar_package_admission() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE product uuid; candidate record; package noncash_ai_package_purchases%ROWTYPE; reservation noncash_ai_package_reservations%ROWTYPE;
DECLARE at timestamptz;
BEGIN
 SELECT ai_package_product_id INTO product FROM persona_model_deployments WHERE policy_version=NEW.policy_version;
 IF product IS NULL THEN RETURN NEW; END IF;
 IF TG_OP='UPDATE' AND NOT (OLD.state='PENDING' AND NEW.state='ACTIVE') THEN RETURN NEW; END IF;
 PERFORM pg_advisory_xact_lock(hashtextextended('persona-package/'||NEW.user_id::text,0));
 IF TG_OP='INSERT' THEN
  IF NEW.mode<>'TEXT' THEN RAISE EXCEPTION 'verified AI session package unavailable' USING ERRCODE='P1001'; END IF;
  FOR candidate IN SELECT p.entitlement_id FROM noncash_ai_package_purchases p
    WHERE p.identity_id=NEW.user_id AND p.product_id=product AND p.access_state='ACTIVE'
    ORDER BY p.valid_until,p.entitlement_id
  LOOP
   PERFORM 1 FROM store_entitlements WHERE id=candidate.entitlement_id FOR UPDATE;
   SELECT * INTO package FROM noncash_ai_package_purchases WHERE entitlement_id=candidate.entitlement_id;
   IF NOT FOUND OR package.access_state<>'ACTIVE' THEN CONTINUE; END IF;
   IF package.session_units<=apgic_noncash_ai_package_used(package.entitlement_id)+apgic_noncash_ai_package_reserved(package.entitlement_id)
    THEN CONTINUE; END IF;
   INSERT INTO noncash_entitlement_entries(id,account_ref,unit_kind,event_kind,units,source_ref,policy_version,idempotency_key,occurred_at)
    VALUES(gen_random_uuid(),'store-entitlement/'||package.entitlement_id::text,'AI_SESSIONS','GRANT',package.session_units,
      'purchase/'||package.verification_id::text,package.terms_id::text,'ai-package-grant/'||package.entitlement_id::text,clock_timestamp())
    ON CONFLICT(account_ref,unit_kind,idempotency_key) DO NOTHING;
   at:=clock_timestamp();
   IF package.valid_until<=at THEN CONTINUE; END IF;
   INSERT INTO noncash_ai_package_reservations(session_id,entitlement_id,reserved_at,expires_at)
    VALUES(NEW.id,package.entitlement_id,at,LEAST(package.valid_until,at+interval '2 minutes'));
   RETURN NEW;
  END LOOP;
  RAISE EXCEPTION 'verified AI session package unavailable' USING ERRCODE='P1001';
 END IF;
 -- Provider accepted this exact session, not a new order or payment.
 SELECT * INTO reservation FROM noncash_ai_package_reservations WHERE session_id=NEW.id;
 IF NOT FOUND THEN RAISE EXCEPTION 'verified AI session package unavailable' USING ERRCODE='P1001'; END IF;
 PERFORM 1 FROM store_entitlements WHERE id=reservation.entitlement_id FOR UPDATE;
 SELECT * INTO package FROM noncash_ai_package_purchases WHERE entitlement_id=reservation.entitlement_id;
 IF NOT FOUND OR package.access_state<>'ACTIVE' OR package.identity_id<>NEW.user_id OR package.product_id<>product
   OR reservation.expires_at<=clock_timestamp() OR NEW.mode<>'TEXT'
 THEN RAISE EXCEPTION 'verified AI session package unavailable' USING ERRCODE='P1001'; END IF;
 INSERT INTO noncash_entitlement_entries(id,account_ref,unit_kind,event_kind,units,source_ref,policy_version,idempotency_key,occurred_at)
 VALUES(gen_random_uuid(),'store-entitlement/'||package.entitlement_id::text,'AI_SESSIONS','SPEND',1,
  'avatar-session/'||NEW.id::text,package.terms_id::text,'ai-package-session/'||NEW.id::text,clock_timestamp());
 RETURN NEW;
END;
$$;
CREATE TRIGGER avatar_package_admission AFTER INSERT OR UPDATE ON avatar_sessions
 FOR EACH ROW EXECUTE FUNCTION apgic_avatar_package_admission();

CREATE FUNCTION apgic_avatar_package_access_allowed(p_session uuid) RETURNS boolean LANGUAGE sql AS $$
 SELECT EXISTS(SELECT 1 FROM avatar_sessions s JOIN persona_model_deployments m ON m.policy_version=s.policy_version
 WHERE s.id=p_session AND (m.ai_package_product_id IS NULL OR EXISTS(
   SELECT 1 FROM noncash_ai_package_reservations r JOIN noncash_ai_package_purchases p ON p.entitlement_id=r.entitlement_id
   JOIN noncash_entitlement_entries n ON n.account_ref='store-entitlement/'||p.entitlement_id::text
     AND n.unit_kind='AI_SESSIONS' AND n.event_kind='SPEND' AND n.units=1
     AND n.source_ref='avatar-session/'||s.id::text AND n.policy_version=p.terms_id::text
     AND n.idempotency_key='ai-package-session/'||s.id::text
   WHERE r.session_id=s.id AND p.identity_id=s.user_id AND p.product_id=m.ai_package_product_id AND p.access_state='ACTIVE')))
$$;
