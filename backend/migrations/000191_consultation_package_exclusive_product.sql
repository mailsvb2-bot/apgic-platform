-- Package preparation is an exclusive nonpayable Commerce product
-- classification. Serialize competing classification through the same
-- product-row lock used by terms publication (000190). Existing owners keep
-- their own scope locks; do not invert their lock order here.
-- This does not open a checkout, issue an entitlement or allocate payout.
CREATE FUNCTION apgic_consultation_package_exclusive_product() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF NEW.product_id IS NULL THEN RETURN NEW; END IF;
 IF TG_OP='UPDATE' AND NEW.product_id IS NOT DISTINCT FROM OLD.product_id THEN
  RETURN NEW;
 END IF;
 PERFORM 1 FROM products WHERE id=NEW.product_id FOR NO KEY UPDATE;
 IF EXISTS(SELECT 1 FROM consultation_package_terms WHERE product_id=NEW.product_id) THEN
  RAISE EXCEPTION 'consultation package product cannot be classified as another commercial product';
 END IF;
 RETURN NEW;
END;
$$;
CREATE TRIGGER aa_consultation_package_exclusive_product BEFORE INSERT OR UPDATE OF product_id ON specialist_bookable_offers
 FOR EACH ROW EXECUTE FUNCTION apgic_consultation_package_exclusive_product();
CREATE TRIGGER aa_consultation_package_exclusive_product BEFORE INSERT OR UPDATE OF product_id ON academy_courses
 FOR EACH ROW EXECUTE FUNCTION apgic_consultation_package_exclusive_product();
CREATE TRIGGER aa_consultation_package_exclusive_product BEFORE INSERT OR UPDATE OF product_id ON live_events
 FOR EACH ROW EXECUTE FUNCTION apgic_consultation_package_exclusive_product();
CREATE TRIGGER aa_consultation_package_exclusive_product BEFORE INSERT OR UPDATE OF product_id ON noncash_ai_package_terms
 FOR EACH ROW EXECUTE FUNCTION apgic_consultation_package_exclusive_product();
-- Older inconsistent records, if any, must not be silently reclassified.
-- The migration fails atomically so an operator can inspect the conflict.
DO $$
BEGIN
 IF EXISTS(SELECT 1 FROM consultation_package_terms t WHERE
    EXISTS(SELECT 1 FROM specialist_bookable_offers o WHERE o.product_id=t.product_id)
 OR EXISTS(SELECT 1 FROM academy_courses c WHERE c.product_id=t.product_id)
 OR EXISTS(SELECT 1 FROM live_events e WHERE e.product_id=t.product_id)
 OR EXISTS(SELECT 1 FROM noncash_ai_package_terms a WHERE a.product_id=t.product_id))
 THEN RAISE EXCEPTION 'historical consultation package product classification conflict'; END IF;
END;
$$;
