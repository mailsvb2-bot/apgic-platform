-- Restrict physical removal to withdrawn profiles with a confirmed request.
-- Do not remove historical publications, evaluations, offers or bookings.
CREATE FUNCTION apgic_guard_unreferenced_specialist_erasure()
RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
  subject uuid;
BEGIN
  IF TG_TABLE_NAME='specialist_profiles' THEN
    subject := OLD.id;
  ELSE
    subject := OLD.specialist_id;
  END IF;
  IF NOT EXISTS (
    SELECT 1 FROM specialist_profiles p
    JOIN delete_account_requests r ON r.identity_id=p.identity_id
    WHERE p.id=subject AND r.state='IDENTITY_RECONFIRMED'
      AND NOT p.profile_complete AND p.review_state='REJECTED'
  ) OR EXISTS (SELECT 1 FROM specialist_publications WHERE specialist_id=subject)
    OR EXISTS (SELECT 1 FROM qualification_evaluations WHERE specialist_id=subject)
    OR EXISTS (SELECT 1 FROM specialist_bookable_offers WHERE specialist_id=subject)
    OR EXISTS (SELECT 1 FROM specialist_verified_feedback WHERE specialist_id=subject)
  THEN
    RAISE EXCEPTION 'specialist erasure requires confirmed withdrawal without historical dependencies';
  END IF;
  RETURN OLD;
END;
$$;

DROP TRIGGER specialist_profiles_no_delete ON specialist_profiles;
CREATE TRIGGER specialist_profiles_no_delete BEFORE DELETE ON specialist_profiles
FOR EACH ROW EXECUTE FUNCTION apgic_guard_unreferenced_specialist_erasure();
DROP TRIGGER specialist_capabilities_no_delete ON specialist_capabilities;
CREATE TRIGGER specialist_capabilities_no_delete BEFORE DELETE ON specialist_capabilities
FOR EACH ROW EXECUTE FUNCTION apgic_guard_unreferenced_specialist_erasure();
DROP TRIGGER specialist_evidence_no_delete ON specialist_evidence;
CREATE TRIGGER specialist_evidence_no_delete BEFORE DELETE ON specialist_evidence
FOR EACH ROW EXECUTE FUNCTION apgic_guard_unreferenced_specialist_erasure();

CREATE FUNCTION apgic_erase_unreferenced_specialist(p_owner uuid)
RETURNS boolean LANGUAGE plpgsql AS $$
DECLARE
  subject uuid;
BEGIN
  SELECT p.id INTO subject FROM specialist_profiles p
    WHERE p.identity_id=p_owner FOR UPDATE;
  IF NOT FOUND THEN RETURN true; END IF;
  DELETE FROM specialist_public_details WHERE specialist_id=subject;
  IF EXISTS (SELECT 1 FROM specialist_publications WHERE specialist_id=subject)
    OR EXISTS (SELECT 1 FROM qualification_evaluations WHERE specialist_id=subject)
    OR EXISTS (SELECT 1 FROM specialist_bookable_offers WHERE specialist_id=subject)
    OR EXISTS (SELECT 1 FROM specialist_verified_feedback WHERE specialist_id=subject)
  THEN RETURN false; END IF;
  BEGIN
    DELETE FROM specialist_evidence WHERE specialist_id=subject;
    DELETE FROM specialist_capabilities WHERE specialist_id=subject;
    DELETE FROM specialist_profiles WHERE id=subject;
  EXCEPTION WHEN foreign_key_violation THEN
    -- Unknown historical foreign keys retain the entire specialist graph.
    RETURN false;
  END;
  RETURN true;
END;
$$;
