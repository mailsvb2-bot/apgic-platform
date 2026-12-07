-- Platform-wide aggregate access is independent of specialist moderation.
CREATE TABLE platform_admin_grants (
  id uuid PRIMARY KEY,
  identity_id uuid NOT NULL REFERENCES identities(id),
  granted_by text NOT NULL CHECK (btrim(granted_by)<>''),
  approval_ref text NOT NULL CHECK (btrim(approval_ref)<>''),
  granted_at timestamptz NOT NULL DEFAULT now(),
  revoked_at timestamptz,
  CHECK (revoked_at IS NULL OR revoked_at > granted_at)
);
CREATE UNIQUE INDEX platform_admin_active_grant
  ON platform_admin_grants(identity_id) WHERE revoked_at IS NULL;
-- The platform has exactly one active owner; transfer requires explicit revocation.
CREATE UNIQUE INDEX platform_admin_single_owner
  ON platform_admin_grants ((true)) WHERE revoked_at IS NULL;

CREATE FUNCTION apgic_revoke_platform_admin_on_deletion()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF NEW.state <> 'REQUESTED' THEN
    UPDATE platform_admin_grants
      SET revoked_at=GREATEST(clock_timestamp(),granted_at+interval '1 microsecond')
      WHERE identity_id=NEW.identity_id AND revoked_at IS NULL;
  END IF;
  RETURN NEW;
END;
$$;
CREATE TRIGGER platform_admin_account_deletion
AFTER UPDATE OF state ON delete_account_requests
FOR EACH ROW EXECUTE FUNCTION apgic_revoke_platform_admin_on_deletion();
