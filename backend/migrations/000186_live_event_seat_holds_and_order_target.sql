-- Reservation-only stage, not PSP execution. Existing Commerce orders retain
-- their append-only legal and price snapshots; a live event is not a Booking
-- and cannot use the Academy entitlement writer.
ALTER TABLE live_events DROP CONSTRAINT live_event_commercial_draft_basis;
ALTER TABLE live_events ADD COLUMN paid_reservations_enabled boolean NOT NULL DEFAULT false,
 ADD CONSTRAINT live_event_commercial_reservation_basis CHECK (
 (price_minor=0 AND product_id IS NULL AND NOT paid_reservations_enabled) OR
 (price_minor BETWEEN 1 AND 10000000000 AND product_id IS NOT NULL AND
  ((state IN ('DRAFT','CANCELLED') AND NOT paid_reservations_enabled AND provider_instance_id IS NULL)
   OR paid_reservations_enabled))
 );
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

CREATE TABLE live_event_seat_holds (
 id uuid PRIMARY KEY,
 event_id uuid NOT NULL REFERENCES live_events(id),
 buyer_identity_id uuid NOT NULL REFERENCES identities(id),
 product_id uuid NOT NULL REFERENCES products(id),
 price_minor bigint NOT NULL CHECK(price_minor>0),
 currency char(3) NOT NULL CHECK(currency='RUB'),
 idempotency_key text NOT NULL CHECK(idempotency_key ~ '^[A-Za-z0-9._~-]{16,128}$'),
 state text NOT NULL CHECK(state IN ('ACTIVE','EXPIRED','CANCELLED')),
 created_at timestamptz NOT NULL,
 expires_at timestamptz NOT NULL,
 updated_at timestamptz NOT NULL,
 UNIQUE(event_id,buyer_identity_id,idempotency_key),
 CHECK(expires_at>created_at AND expires_at<=created_at+interval '10 minutes')
);
CREATE INDEX live_event_seat_holds_active ON live_event_seat_holds(event_id,expires_at) WHERE state='ACTIVE';
CREATE UNIQUE INDEX live_event_seat_holds_one_active_buyer ON live_event_seat_holds(event_id,buyer_identity_id) WHERE state='ACTIVE';
CREATE FUNCTION apgic_live_event_seat_hold_guard() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE event live_events%ROWTYPE; occupied integer; now_at timestamptz:=clock_timestamp();
BEGIN
 IF TG_OP='UPDATE' THEN
  IF (NEW.id,NEW.event_id,NEW.buyer_identity_id,NEW.product_id,NEW.price_minor,NEW.currency,NEW.idempotency_key,NEW.created_at,NEW.expires_at)
     IS DISTINCT FROM (OLD.id,OLD.event_id,OLD.buyer_identity_id,OLD.product_id,OLD.price_minor,OLD.currency,OLD.idempotency_key,OLD.created_at,OLD.expires_at)
     OR OLD.state<>'ACTIVE' OR NEW.state NOT IN ('EXPIRED','CANCELLED') OR NEW.updated_at<OLD.updated_at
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
CREATE TRIGGER live_event_seat_hold_guard BEFORE INSERT OR UPDATE ON live_event_seat_holds
 FOR EACH ROW EXECUTE FUNCTION apgic_live_event_seat_hold_guard();
CREATE TRIGGER live_event_seat_hold_no_delete BEFORE DELETE ON live_event_seat_holds
 FOR EACH ROW EXECUTE FUNCTION apgic_reject_mutation();
CREATE FUNCTION apgic_cancel_live_event_seat_holds() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF NEW.state='CANCELLED' AND OLD.state<>'CANCELLED' THEN
  UPDATE live_event_seat_holds SET state='CANCELLED',updated_at=clock_timestamp()
   WHERE event_id=NEW.id AND state='ACTIVE';
 END IF;
 RETURN NEW;
END;
$$;
CREATE TRIGGER live_event_cancellation_seat_holds AFTER UPDATE OF state ON live_events
 FOR EACH ROW EXECUTE FUNCTION apgic_cancel_live_event_seat_holds();


ALTER TABLE orders ADD COLUMN live_event_hold_id uuid REFERENCES live_event_seat_holds(id),
 ADD CONSTRAINT orders_live_event_direct_buyer CHECK(live_event_hold_id IS NULL OR (booking_id IS NULL AND direct_buyer_identity_id IS NOT NULL));
CREATE UNIQUE INDEX orders_live_event_hold_unique ON orders(live_event_hold_id) WHERE live_event_hold_id IS NOT NULL;
DROP INDEX orders_direct_once_per_buyer_product;
CREATE UNIQUE INDEX orders_direct_once_per_buyer_product ON orders(direct_buyer_identity_id,product_id)
 WHERE booking_id IS NULL AND live_event_hold_id IS NULL;

-- Fail closed at the shared payment admission boundary. No event order may
-- enter an Academy/consultation capture, even if a different caller tries
-- to create a route and attempt before the event refund/capture owner exists.
CREATE FUNCTION apgic_live_event_payment_attempt_closed() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF EXISTS(SELECT 1 FROM orders o WHERE o.id=NEW.order_id AND o.live_event_hold_id IS NOT NULL)
 THEN RAISE EXCEPTION 'live event payment execution not yet configured'; END IF;
 RETURN NEW;
END;
$$;
CREATE TRIGGER live_event_payment_attempt_closed BEFORE INSERT ON payment_attempts
 FOR EACH ROW EXECUTE FUNCTION apgic_live_event_payment_attempt_closed();

CREATE OR REPLACE FUNCTION apgic_order_snapshot_guard()
RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
 legal legal_transaction_snapshots%ROWTYPE;
 product_row products%ROWTYPE;
 author_ref text;
 expected_product_owner_ref text;
 current_price bigint;
 current_revision bigint;
 course_id uuid;
BEGIN
 SELECT * INTO legal FROM legal_transaction_snapshots
 WHERE id=NEW.legal_snapshot_id;
 IF NOT FOUND THEN RAISE EXCEPTION 'order legal snapshot not found'; END IF;

 IF NEW.booking_id IS NOT NULL AND
    ((NEW.product_id IS NULL) <> (NEW.organization_direction_id IS NULL))
 THEN RAISE EXCEPTION 'order product and organization direction snapshots must be present together'; END IF;
 IF NEW.product_id IS NULL AND NEW.organization_direction_id IS NOT NULL
 THEN RAISE EXCEPTION 'order organization direction requires product'; END IF;

 IF NEW.product_id IS NOT NULL THEN
   SELECT * INTO product_row FROM products WHERE id=NEW.product_id;
   IF NOT FOUND THEN RAISE EXCEPTION 'order product not found'; END IF;
   IF product_row.status<>'PUBLISHED' OR product_row.published_at IS NULL
   THEN RAISE EXCEPTION 'order requires a published product'; END IF;
   IF product_row.organization_direction_id IS DISTINCT FROM NEW.organization_direction_id
   THEN RAISE EXCEPTION 'order product/direction snapshot mismatch'; END IF;
   expected_product_owner_ref:=lower(product_row.owner_type)||'/'||product_row.owner_id::text;
   IF NEW.product_owner_ref IS DISTINCT FROM expected_product_owner_ref
      OR NEW.commercial_owner_ref IS DISTINCT FROM product_row.commercial_owner_ref
      OR NEW.payout_beneficiary_ref IS DISTINCT FROM product_row.revenue_beneficiary_ref
      OR NEW.author_refs IS DISTINCT FROM product_row.author_refs
   THEN RAISE EXCEPTION 'order product ownership snapshot mismatch'; END IF;
 END IF;

 IF NEW.product_owner_ref IS NULL OR btrim(NEW.product_owner_ref)=''
 THEN RAISE EXCEPTION 'order product owner snapshot is required'; END IF;
 IF NEW.author_refs IS NULL OR cardinality(NEW.author_refs)=0
 THEN RAISE EXCEPTION 'order author snapshot is required'; END IF;
 FOREACH author_ref IN ARRAY NEW.author_refs LOOP
   IF author_ref IS NULL OR btrim(author_ref)=''
   THEN RAISE EXCEPTION 'order author snapshot contains blank author'; END IF;
 END LOOP;
 IF (SELECT count(*)<>count(DISTINCT value)
     FROM unnest(NEW.author_refs) AS author(value))
 THEN RAISE EXCEPTION 'order author snapshot contains duplicate author'; END IF;

 IF legal.transaction_ref<>'order/'||NEW.id::text OR
    legal.seller_or_service_provider_id<>NEW.seller_ref OR
    legal.commercial_owner_id<>NEW.commercial_owner_ref OR
    legal.payment_recipient_id<>NEW.payment_recipient_ref OR
    legal.platform_role<>NEW.platform_role OR
    legal.fiscal_responsibility_id<>NEW.fiscal_responsibility_ref OR
    legal.refund_responsibility_id<>NEW.refund_responsibility_ref OR
    legal.payout_beneficiary_id<>NEW.payout_beneficiary_ref
 THEN RAISE EXCEPTION 'order/legal snapshot role mismatch'; END IF;

 IF NEW.booking_id IS NOT NULL THEN
   IF NOT EXISTS(SELECT 1 FROM bookings
       WHERE id=NEW.booking_id AND state IN ('HELD','PENDING_PAYMENT','CONFIRMED'))
   THEN RAISE EXCEPTION 'order requires a live booking'; END IF;
   -- Live slots intentionally carry the canonical priced offer, not a second
   -- product owner. Bind the order to that same offer, immutable price,
   -- held provenance and published product. Legacy/conformance slots keep
   -- their original direct-product check; the Academy branch is untouched.
   IF EXISTS(SELECT 1 FROM bookings b JOIN booking_slots s ON s.id=b.slot_id
      WHERE b.id=NEW.booking_id AND s.tenant_scope='specialist/live') THEN
     PERFORM 1 FROM bookings b JOIN booking_slots s ON s.id=b.slot_id
       JOIN booking_holds h ON h.id=b.hold_id AND h.slot_id=s.id
       JOIN specialist_bookable_offers offer ON offer.id=s.specialist_offer_id
       WHERE b.id=NEW.booking_id AND h.specialist_offer_id=offer.id
         AND h.client_identity_id=b.client_identity_id
         AND s.specialist_identity_id=offer.specialist_identity_id
         AND offer.product_id=NEW.product_id
         AND (s.product_id IS NULL OR s.product_id=offer.product_id)
         AND offer.price_minor=NEW.amount_minor AND offer.currency=NEW.currency
         AND NEW.offer_ref='offer/'||offer.id::text
         AND NEW.price_source_ref='specialist/bookable-offer/'||offer.id::text
         AND apgic_live_offer_valid(offer.id)
       FOR SHARE OF s,offer;
     IF NOT FOUND THEN RAISE EXCEPTION 'order must match canonical live consultation offer'; END IF;
   ELSIF NEW.product_id IS NOT NULL AND NOT EXISTS(
     SELECT 1 FROM bookings booking JOIN booking_slots slot ON slot.id=booking.slot_id
     WHERE booking.id=NEW.booking_id AND slot.product_id=NEW.product_id)
   THEN RAISE EXCEPTION 'order product must match booking slot product'; END IF;
 ELSIF NEW.live_event_hold_id IS NOT NULL THEN
   PERFORM 1 FROM live_event_seat_holds h JOIN live_events e ON e.id=h.event_id
    WHERE h.id=NEW.live_event_hold_id AND h.state='ACTIVE' AND h.expires_at>clock_timestamp()
      AND e.state='PUBLISHED' AND e.paid_reservations_enabled AND e.starts_at>clock_timestamp()
      AND h.buyer_identity_id=NEW.direct_buyer_identity_id
      AND h.product_id=NEW.product_id AND h.product_id=e.product_id
      AND h.price_minor=NEW.amount_minor AND h.price_minor=e.price_minor
      AND h.currency=NEW.currency AND h.currency=e.currency
      AND NEW.offer_ref='live-event/'||e.id::text
      AND NEW.price_source_ref='live-event/seat-hold/'||h.id::text
      AND NOT apgic_account_restricted(h.buyer_identity_id)
      AND apgic_lock_product_scope(h.product_id)
    FOR SHARE OF h,e;
   IF NOT FOUND THEN RAISE EXCEPTION 'live event order must preserve active seat hold and immutable quote'; END IF;
 ELSE
   -- Direct purchase must never be generated from an arbitrary product/price.
   IF NEW.product_id IS NULL OR NEW.direct_buyer_identity_id IS NULL
      OR NEW.currency<>'RUB'
   THEN RAISE EXCEPTION 'direct checkout requires published product, buyer and RUB'; END IF;
   SELECT course.id,terms.price_minor,terms.revision
     INTO course_id,current_price,current_revision
     FROM academy_courses course
     JOIN commerce_product_access_terms terms ON terms.product_id=course.product_id
     WHERE course.product_id=NEW.product_id AND course.state='PUBLISHED'
       AND terms.access_mode='PAID' AND terms.price_minor>0
       AND EXISTS(SELECT 1 FROM academy_course_versions v
         WHERE v.course_id=course.id AND v.state='PUBLISHED'
           AND v.version_no=(SELECT max(latest.version_no)
             FROM academy_course_versions latest
             WHERE latest.course_id=course.id AND latest.state='PUBLISHED')
           AND academy_video_learner_delivery_ready(v.id))
     FOR SHARE OF terms;
   IF course_id IS NULL OR NEW.amount_minor IS DISTINCT FROM current_price OR
      NEW.offer_ref IS DISTINCT FROM ('academy/course/'||course_id::text) OR
      NEW.price_source_ref IS DISTINCT FROM ('academy/offer/revision/'||current_revision::text)
   THEN RAISE EXCEPTION 'direct Academy order must preserve canonical published offer price and revision'; END IF;
 END IF;
 RETURN NEW;
END;
$$;
