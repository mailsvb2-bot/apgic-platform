CREATE TABLE platform_account_restrictions (
  identity_id uuid PRIMARY KEY REFERENCES identities(id),
  restricted_at timestamptz NOT NULL DEFAULT now(),
  restricted_by uuid NOT NULL REFERENCES identities(id),
  restored_at timestamptz,
  CHECK (restored_at IS NULL OR restored_at >= restricted_at)
);
