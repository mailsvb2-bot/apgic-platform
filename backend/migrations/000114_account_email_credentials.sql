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
