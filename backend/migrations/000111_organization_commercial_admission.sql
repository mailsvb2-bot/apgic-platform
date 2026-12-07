-- New commercial activity must respect the organization and direction lifecycle.
-- Historical product status, payments and entitlements are deliberately unchanged.
CREATE FUNCTION apgic_product_scope_active(p_product uuid)
RETURNS boolean LANGUAGE sql STABLE AS $$
 SELECT EXISTS(SELECT 1 FROM products p WHERE p.id=p_product AND
   (p.owner_type='IDENTITY' OR (p.owner_type='ORGANIZATION'
     AND EXISTS(SELECT 1 FROM organizations o WHERE o.id=p.owner_id AND o.status='ACTIVE')
     AND (p.organization_direction_id IS NULL OR EXISTS(
       SELECT 1 FROM organization_directions d WHERE d.id=p.organization_direction_id
       AND d.organization_id=p.owner_id AND d.status='ACTIVE')))))
$$;

-- Serialize admission of new work with the existing organization archive owner.
CREATE FUNCTION apgic_lock_product_scope(p_product uuid)
RETURNS boolean LANGUAGE plpgsql VOLATILE AS $$
DECLARE kind text; owner uuid; direction uuid;
BEGIN
 SELECT owner_type,owner_id,organization_direction_id INTO kind,owner,direction
 FROM products WHERE id=p_product;
 IF NOT FOUND THEN RETURN false; END IF;
 IF kind='ORGANIZATION' THEN
   PERFORM 1 FROM organizations WHERE id=owner FOR SHARE;
   IF direction IS NOT NULL THEN
     PERFORM 1 FROM organization_directions WHERE id=direction FOR SHARE;
   END IF;
 END IF;
 RETURN apgic_product_scope_active(p_product);
END;
$$;
