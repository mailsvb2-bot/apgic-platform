-- Commercial product identity belongs to Commerce; Live Events owns the
-- immutable seat quote and schedule. Until a canonical paid order type,
-- reservation and verified capture/refund integration exists, a paid offer
-- is a private draft, never public inventory or free registration.
ALTER TABLE live_events DROP CONSTRAINT live_events_price_minor_check;
ALTER TABLE live_events ADD COLUMN product_id uuid REFERENCES products(id),
 ADD CONSTRAINT live_event_commercial_draft_basis CHECK (
   (price_minor=0 AND product_id IS NULL) OR
   (price_minor BETWEEN 1 AND 10000000000 AND product_id IS NOT NULL
    AND state IN ('DRAFT','CANCELLED')
    AND provider_instance_id IS NULL AND ucr_conference_id IS NULL AND ucr_integration_id IS NULL)
 );
CREATE UNIQUE INDEX live_events_distinct_commercial_product ON live_events(product_id)
 WHERE product_id IS NOT NULL AND state<>'CANCELLED';

CREATE FUNCTION apgic_live_event_commercial_guard()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF TG_OP='UPDATE' AND NEW.product_id IS DISTINCT FROM OLD.product_id THEN
  RAISE EXCEPTION 'live event commercial product is immutable';
 END IF;
 IF TG_OP='INSERT' AND NEW.price_minor>0 THEN
  IF NOT EXISTS (
   SELECT 1 FROM products p
   JOIN organizations g ON g.id=p.owner_id AND g.status='ACTIVE'
   JOIN organization_memberships m ON m.organization_id=g.id
     AND m.identity_id=NEW.organizer_identity_id AND m.status='ACTIVE'
   JOIN organization_ownerships o ON o.organization_id=g.id
     AND o.identity_id=m.identity_id AND o.status='ACTIVE'
   WHERE p.id=NEW.product_id AND p.owner_type='ORGANIZATION'
     AND p.owner_id=NEW.organization_id AND p.status='PUBLISHED'
     AND apgic_lock_product_scope(p.id)
     AND NOT apgic_account_restricted(m.identity_id)
     AND NOT EXISTS(SELECT 1 FROM academy_courses course WHERE course.product_id=p.id)
     AND NOT EXISTS(SELECT 1 FROM specialist_bookable_offers offer WHERE offer.product_id=p.id)
  ) THEN RAISE EXCEPTION 'live event paid draft requires its own published organization product'; END IF;
 END IF;
 IF NEW.price_minor>0 AND (NEW.state NOT IN ('DRAFT','CANCELLED') OR
    NEW.provider_instance_id IS NOT NULL OR NEW.ucr_conference_id IS NOT NULL OR NEW.ucr_integration_id IS NOT NULL) THEN
  RAISE EXCEPTION 'live event paid checkout not configured';
 END IF;
 RETURN NEW;
END;
$$;
CREATE TRIGGER live_event_commercial_guard BEFORE INSERT OR UPDATE ON live_events
 FOR EACH ROW EXECUTE FUNCTION apgic_live_event_commercial_guard();

-- Independent SQL admission guard; do not rely on draft state alone.
CREATE FUNCTION apgic_live_event_no_free_paid_registration()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF NEW.state='REGISTERED' AND EXISTS(
  SELECT 1 FROM live_events WHERE id=NEW.event_id AND price_minor>0
 ) THEN RAISE EXCEPTION 'live event paid checkout required before registration'; END IF;
 RETURN NEW;
END;
$$;
CREATE TRIGGER live_event_no_free_paid_registration BEFORE INSERT OR UPDATE ON live_event_registrations
 FOR EACH ROW EXECUTE FUNCTION apgic_live_event_no_free_paid_registration();
