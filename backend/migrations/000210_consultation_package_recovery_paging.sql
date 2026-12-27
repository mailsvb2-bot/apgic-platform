-- Both keysets use immutable creation times and IDs; current preparation
-- authority continues to rely on the existing per-buyer/product unique guard.
CREATE INDEX consultation_package_terms_recovery_page ON consultation_package_terms(created_at DESC,id DESC);
CREATE INDEX consultation_package_preparations_recovery_page ON consultation_package_preparations(buyer_identity_id,created_at DESC,id DESC);

-- Factor the existing package eligibility predicate into its exact two parts.
-- The write/trigger owner continues invoking the complete VOLATILE predicate.
-- A read-only MVCC snapshot can evaluate the expensive canonical qualification
-- once per distinct service offer rather than twice per offer/history row.
CREATE FUNCTION apgic_consultation_package_offer_scope_eligible(p_product uuid,p_offer uuid)
RETURNS boolean LANGUAGE sql VOLATILE AS $$
 SELECT EXISTS(
  SELECT 1 FROM products p JOIN specialist_bookable_offers offer ON offer.id=p_offer
  JOIN products service ON service.id=offer.product_id
  WHERE p.id=p_product AND p.id<>service.id AND p.status='PUBLISHED' AND p.published_at IS NOT NULL
   AND p.owner_type='ORGANIZATION' AND service.owner_type='ORGANIZATION' AND p.owner_id=service.owner_id
   AND p.commercial_owner_ref=service.commercial_owner_ref AND p.revenue_beneficiary_ref=service.revenue_beneficiary_ref
   AND p.author_refs=service.author_refs AND apgic_product_scope_active(p.id)
   AND NOT EXISTS(SELECT 1 FROM academy_courses c WHERE c.product_id=p.id)
   AND NOT EXISTS(SELECT 1 FROM live_events e WHERE e.product_id=p.id)
   AND NOT EXISTS(SELECT 1 FROM specialist_bookable_offers s WHERE s.product_id=p.id)
   AND NOT EXISTS(SELECT 1 FROM noncash_ai_package_terms ai WHERE ai.product_id=p.id)
   AND NOT EXISTS(SELECT 1 FROM orders o WHERE o.product_id=p.id)
 );
$$;
CREATE OR REPLACE FUNCTION apgic_consultation_package_offer_eligible(p_product uuid,p_offer uuid)
RETURNS boolean LANGUAGE sql VOLATILE AS $$
 SELECT apgic_consultation_package_offer_scope_eligible(p_product,p_offer)
    AND apgic_live_offer_valid(p_offer);
$$;
