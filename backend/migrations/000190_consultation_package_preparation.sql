-- A consultation package is an explicitly priced, separate Commerce product
-- preparing a future purchase. It is not a booking, order, entitlement or
-- settlement while capture/allocation and legal service policy are unavailable.
CREATE FUNCTION apgic_consultation_package_offer_eligible(p_product uuid,p_offer uuid)
RETURNS boolean LANGUAGE sql VOLATILE AS $$
 SELECT EXISTS(
  SELECT 1 FROM products p JOIN specialist_bookable_offers offer ON offer.id=p_offer
  JOIN products service ON service.id=offer.product_id
  WHERE p.id=p_product AND p.id<>service.id AND p.status='PUBLISHED' AND p.published_at IS NOT NULL
   AND p.owner_type='ORGANIZATION' AND service.owner_type='ORGANIZATION' AND p.owner_id=service.owner_id
   AND p.commercial_owner_ref=service.commercial_owner_ref AND p.revenue_beneficiary_ref=service.revenue_beneficiary_ref
   AND p.author_refs=service.author_refs AND apgic_product_scope_active(p.id) AND apgic_live_offer_valid(offer.id)
   AND NOT EXISTS(SELECT 1 FROM academy_courses c WHERE c.product_id=p.id)
   AND NOT EXISTS(SELECT 1 FROM live_events e WHERE e.product_id=p.id)
   AND NOT EXISTS(SELECT 1 FROM specialist_bookable_offers s WHERE s.product_id=p.id)
   AND NOT EXISTS(SELECT 1 FROM noncash_ai_package_terms ai WHERE ai.product_id=p.id)
   AND NOT EXISTS(SELECT 1 FROM orders o WHERE o.product_id=p.id)
 );
$$;
CREATE TABLE consultation_package_terms(
 id uuid PRIMARY KEY,
 product_id uuid NOT NULL REFERENCES products(id),
 specialist_offer_id uuid NOT NULL REFERENCES specialist_bookable_offers(id),
 revision bigint NOT NULL CHECK(revision>0),
 session_units integer NOT NULL CHECK(session_units BETWEEN 1 AND 1000),
 validity_days integer NOT NULL CHECK(validity_days BETWEEN 1 AND 365),
 amount_minor bigint NOT NULL CHECK(amount_minor BETWEEN 1 AND 10000000000),
 currency text NOT NULL CHECK(currency='RUB'),
 configured_by uuid NOT NULL REFERENCES identities(id),
 idempotency_key text NOT NULL CHECK(idempotency_key ~ '^[A-Za-z0-9._~-]{8,128}$'),
 created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 UNIQUE(product_id,revision), UNIQUE(product_id,configured_by,idempotency_key)
);
CREATE FUNCTION apgic_consultation_package_terms_guard() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE owner uuid; previous bigint;
BEGIN
 IF NOT apgic_lock_product_scope(NEW.product_id) THEN RAISE EXCEPTION 'inactive package product scope'; END IF;
 SELECT owner_id INTO owner FROM products WHERE id=NEW.product_id AND owner_type='ORGANIZATION' FOR UPDATE;
 IF NOT FOUND OR apgic_account_restricted(NEW.configured_by)
 OR EXISTS(SELECT 1 FROM delete_account_requests d WHERE d.identity_id=NEW.configured_by AND d.state<>'REQUESTED') OR NOT EXISTS(
  SELECT 1 FROM organization_ownerships o JOIN organizations org ON org.id=o.organization_id AND org.status='ACTIVE'
  WHERE o.organization_id=owner AND o.identity_id=NEW.configured_by AND o.status='ACTIVE'
 ) OR NOT apgic_consultation_package_offer_eligible(NEW.product_id,NEW.specialist_offer_id)
 THEN RAISE EXCEPTION 'package terms require current authorized product owner and qualified service offer'; END IF;
 SELECT coalesce(max(revision),0) INTO previous FROM consultation_package_terms WHERE product_id=NEW.product_id;
 IF NEW.revision<>previous+1 THEN RAISE EXCEPTION 'package terms revision conflict'; END IF;
 NEW.created_at:=clock_timestamp();
 RETURN NEW;
END;
$$;
CREATE TRIGGER consultation_package_terms_insert BEFORE INSERT ON consultation_package_terms
 FOR EACH ROW EXECUTE FUNCTION apgic_consultation_package_terms_guard();
CREATE TRIGGER consultation_package_terms_immutable BEFORE UPDATE OR DELETE ON consultation_package_terms
 FOR EACH ROW EXECUTE FUNCTION apgic_reject_mutation();

-- Do not overload the current Academy/live-event direct purchase admission or
-- the per-consultation signed ledger. Serialize conflicting classification
-- with immutable term publication; any ordinary order for this product fails.
CREATE FUNCTION apgic_consultation_package_order_closed() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF NEW.product_id IS NOT NULL THEN
  -- Follow canonical organization/direction-before-product lock order.
  -- Existing route owners still decide scope admission for ordinary orders.
  PERFORM apgic_lock_product_scope(NEW.product_id);
  PERFORM 1 FROM products WHERE id=NEW.product_id FOR SHARE;
  IF EXISTS(SELECT 1 FROM consultation_package_terms WHERE product_id=NEW.product_id)
  THEN RAISE EXCEPTION 'consultation package checkout blocked: verified capture and service allocation unavailable'; END IF;
 END IF;
 RETURN NEW;
END;
$$;
CREATE TRIGGER consultation_package_order_closed BEFORE INSERT ON orders
 FOR EACH ROW EXECUTE FUNCTION apgic_consultation_package_order_closed();

CREATE TABLE consultation_package_preparations(
 id uuid PRIMARY KEY,
 terms_id uuid NOT NULL REFERENCES consultation_package_terms(id),
 product_id uuid NOT NULL REFERENCES products(id),
 buyer_identity_id uuid NOT NULL REFERENCES identities(id),
 idempotency_key text NOT NULL CHECK(idempotency_key ~ '^[A-Za-z0-9._~-]{8,128}$'),
 state text NOT NULL CHECK(state IN ('PREPARED','CANCELLED','EXPIRED')),
 created_at timestamptz NOT NULL, expires_at timestamptz NOT NULL, updated_at timestamptz NOT NULL,
 CHECK(expires_at=created_at+interval '10 minutes' AND updated_at>=created_at),
 UNIQUE(buyer_identity_id,product_id,idempotency_key)
);
CREATE UNIQUE INDEX consultation_package_one_preparation
 ON consultation_package_preparations(buyer_identity_id,product_id) WHERE state='PREPARED';
CREATE FUNCTION apgic_consultation_package_preparation_guard() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE terms consultation_package_terms%ROWTYPE; seller uuid;
BEGIN
 IF TG_OP='UPDATE' THEN
  IF NEW.id<>OLD.id OR NEW.terms_id<>OLD.terms_id OR NEW.product_id<>OLD.product_id
    OR NEW.buyer_identity_id<>OLD.buyer_identity_id OR NEW.idempotency_key<>OLD.idempotency_key
    OR NEW.created_at<>OLD.created_at OR NEW.expires_at<>OLD.expires_at OR OLD.state<>'PREPARED'
    OR NEW.state NOT IN ('CANCELLED','EXPIRED') OR (NEW.state='EXPIRED' AND OLD.expires_at>clock_timestamp())
  THEN RAISE EXCEPTION 'package preparation identity/terms immutable'; END IF;
  NEW.updated_at:=clock_timestamp(); RETURN NEW;
 END IF;
 IF NOT apgic_lock_product_scope(NEW.product_id) THEN RAISE EXCEPTION 'inactive package product scope'; END IF;
 PERFORM 1 FROM products WHERE id=NEW.product_id FOR UPDATE;
 SELECT * INTO terms FROM consultation_package_terms WHERE id=NEW.terms_id AND product_id=NEW.product_id;
 IF NOT FOUND OR NEW.state<>'PREPARED' OR apgic_account_restricted(NEW.buyer_identity_id)
  OR EXISTS(SELECT 1 FROM delete_account_requests d WHERE d.identity_id=NEW.buyer_identity_id AND d.state<>'REQUESTED')
  OR EXISTS(SELECT 1 FROM consultation_package_terms newer WHERE newer.product_id=NEW.product_id AND newer.revision>terms.revision)
  OR NOT apgic_consultation_package_offer_eligible(NEW.product_id,terms.specialist_offer_id)
 THEN RAISE EXCEPTION 'package preparation requires current eligible exact terms and buyer'; END IF;
 SELECT specialist_identity_id INTO seller FROM specialist_bookable_offers WHERE id=terms.specialist_offer_id;
 IF seller=NEW.buyer_identity_id THEN RAISE EXCEPTION 'self purchase not permitted'; END IF;
 NEW.created_at:=clock_timestamp(); NEW.expires_at:=NEW.created_at+interval '10 minutes'; NEW.updated_at:=NEW.created_at;
 RETURN NEW;
END;
$$;
CREATE TRIGGER consultation_package_preparation_guard BEFORE INSERT OR UPDATE ON consultation_package_preparations
 FOR EACH ROW EXECUTE FUNCTION apgic_consultation_package_preparation_guard();
CREATE TRIGGER consultation_package_preparation_no_delete BEFORE DELETE ON consultation_package_preparations
 FOR EACH ROW EXECUTE FUNCTION apgic_reject_delete();
