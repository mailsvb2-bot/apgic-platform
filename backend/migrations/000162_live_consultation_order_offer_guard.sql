-- Preserve the existing order owner while admitting the actual priced specialist slot.
-- No historical orders or slot rows are rewritten.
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
