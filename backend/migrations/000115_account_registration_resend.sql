-- Extend the canonical email challenge; no additional account/session owner.
ALTER TABLE account_email_challenges
 ADD COLUMN browser_digest text CHECK(browser_digest IS NULL OR length(browser_digest)=64),
 ADD COLUMN last_sent_at timestamptz NOT NULL DEFAULT now(),
 ADD COLUMN resend_count integer NOT NULL DEFAULT 0 CHECK(resend_count BETWEEN 0 AND 4);
CREATE UNIQUE INDEX account_email_challenges_browser_digest ON account_email_challenges(browser_digest) WHERE browser_digest IS NOT NULL;
