-- Aggregate actual SMTP attempts; no addresses, account identifiers or proof material.
CREATE TABLE account_email_delivery_observations (
 bucket_hour timestamptz NOT NULL,
 purpose text NOT NULL CHECK (purpose IN ('REGISTER','RESET','RESEND')),
 accepted bigint NOT NULL DEFAULT 0 CHECK (accepted >= 0),
 failed bigint NOT NULL DEFAULT 0 CHECK (failed >= 0),
 last_attempt_at timestamptz NOT NULL,
 PRIMARY KEY (bucket_hour,purpose)
);
REVOKE ALL ON account_email_delivery_observations FROM PUBLIC;
