-- Authoring and servicing existing purchases are distinct from admission of
-- new commercial activity. An archived direction retains its published product
-- and its active organization owner may fulfill previously purchased services.
-- An archived organization, however, cannot initiate owner-managed authoring.
CREATE FUNCTION apgic_lock_product_author_scope(p_product uuid)
RETURNS boolean LANGUAGE plpgsql VOLATILE AS $$
DECLARE kind text; owner uuid; current_status text;
BEGIN
 SELECT owner_type,owner_id INTO kind,owner FROM products WHERE id=p_product;
 IF NOT FOUND THEN RETURN false; END IF;
 IF kind='IDENTITY' THEN RETURN true; END IF;
 IF kind<>'ORGANIZATION' THEN RETURN false; END IF;
 SELECT status INTO current_status FROM organizations WHERE id=owner FOR SHARE;
 RETURN COALESCE(current_status='ACTIVE',false);
END;
$$;
