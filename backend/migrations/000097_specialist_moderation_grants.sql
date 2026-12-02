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
