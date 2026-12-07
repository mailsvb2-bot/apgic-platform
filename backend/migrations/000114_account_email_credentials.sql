-- Permanent credentials extend the canonical identity, not a second account.
CREATE TABLE account_email_credentials (
 identity_id uuid PRIMARY KEY REFERENCES identities(id),
 email text NOT NULL UNIQUE CHECK(length(email) BETWEEN 3 AND 254 AND email=lower(email)),
 password_hash text NOT NULL,
 verified_at timestamptz NOT NULL,
 created_at timestamptz NOT NULL DEFAULT now(),
 updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE account_email_challenges (
 token_digest text PRIMARY KEY CHECK(length(token_digest)=64),
 email text NOT NULL,
 identity_id uuid REFERENCES identities(id),
 password_hash text NOT NULL,
 purpose text NOT NULL CHECK(purpose IN ('REGISTER','RESET')),
 expires_at timestamptz NOT NULL,
 created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX account_email_challenges_expiry ON account_email_challenges(expires_at);
CREATE INDEX account_email_challenges_email ON account_email_challenges(email,created_at);
CREATE TABLE account_email_rate_limits (
 subject_digest text PRIMARY KEY CHECK(length(subject_digest)=64),
 window_start timestamptz NOT NULL,
 attempts integer NOT NULL CHECK(attempts>0)
);
REVOKE ALL ON account_email_credentials,account_email_challenges,account_email_rate_limits FROM PUBLIC;

ALTER TABLE account_paired_sessions ADD COLUMN email_mfa_verified boolean NOT NULL DEFAULT false;
CREATE FUNCTION apgic_revoke_sessions_on_privileged_grant() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF NEW.revoked_at IS NULL THEN
  UPDATE account_paired_sessions SET revoked_at=now() WHERE identity_id=NEW.identity_id AND revoked_at IS NULL;
  DELETE FROM account_device_pairings WHERE identity_id=NEW.identity_id;
 END IF;
 RETURN NEW;
END;
$$;
CREATE TRIGGER platform_admin_email_session_guard AFTER INSERT ON platform_admin_grants
 FOR EACH ROW EXECUTE FUNCTION apgic_revoke_sessions_on_privileged_grant();
CREATE TRIGGER moderator_email_session_guard AFTER INSERT ON specialist_moderator_grants
 FOR EACH ROW EXECUTE FUNCTION apgic_revoke_sessions_on_privileged_grant();
