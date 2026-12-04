-- Permit physical erasure of the optional biography only during a confirmed
-- account deletion. All other deletes keep the existing protection.
CREATE FUNCTION apgic_specialist_biography_erasure_guard()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF NOT EXISTS (
    SELECT 1 FROM specialist_profiles p
    JOIN delete_account_requests r ON r.identity_id=p.identity_id
    WHERE p.id=OLD.specialist_id AND r.state='IDENTITY_RECONFIRMED'
      AND NOT p.profile_complete AND p.review_state='REJECTED'
  ) THEN
    RAISE EXCEPTION 'specialist biography deletion requires confirmed account withdrawal';
  END IF;
  RETURN OLD;
END;
$$;

DROP TRIGGER specialist_public_details_no_delete ON specialist_public_details;
CREATE TRIGGER specialist_public_details_no_delete
BEFORE DELETE ON specialist_public_details
FOR EACH ROW EXECUTE FUNCTION apgic_specialist_biography_erasure_guard();
