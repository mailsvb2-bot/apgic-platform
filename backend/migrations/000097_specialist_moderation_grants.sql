CREATE TABLE specialist_moderator_grants (
 id uuid PRIMARY KEY,
 identity_id uuid NOT NULL REFERENCES identities(id),
 granted_by text NOT NULL CHECK (btrim(granted_by)<>''),
 approval_ref text NOT NULL CHECK (btrim(approval_ref)<>''),
 granted_at timestamptz NOT NULL DEFAULT now(),
 revoked_at timestamptz,
 CHECK (revoked_at IS NULL OR revoked_at > granted_at)
);
CREATE UNIQUE INDEX specialist_moderator_active_grant
 ON specialist_moderator_grants(identity_id) WHERE revoked_at IS NULL;

-- Each grant has a distinct server-provisioned possession factor.
ALTER TABLE specialist_moderator_grants ADD COLUMN encrypted_factor bytea;
ALTER TABLE specialist_moderator_grants ADD COLUMN last_accepted_step bigint NOT NULL DEFAULT -1;
ALTER TABLE specialist_moderator_grants ADD COLUMN failure_count integer NOT NULL DEFAULT 0 CHECK (failure_count BETWEEN 0 AND 5);
ALTER TABLE specialist_moderator_grants ADD COLUMN locked_until timestamptz;

-- Confirmation of account deletion revokes the specialist moderator grant
-- and destroys its possession factor in the same canonical transaction.
CREATE FUNCTION apgic_revoke_moderation_on_account_deletion()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF NEW.state <> 'REQUESTED' THEN
    UPDATE specialist_moderator_grants
      SET revoked_at=GREATEST(clock_timestamp(),granted_at+interval '1 microsecond'),
          encrypted_factor=NULL, failure_count=0, locked_until=NULL
      WHERE identity_id=NEW.identity_id AND revoked_at IS NULL;
  END IF;
  RETURN NEW;
END;
$$;
CREATE TRIGGER specialist_moderation_account_deletion
AFTER UPDATE OF state ON delete_account_requests
FOR EACH ROW EXECUTE FUNCTION apgic_revoke_moderation_on_account_deletion();
