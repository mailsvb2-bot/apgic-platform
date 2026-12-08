package runtimepostgres

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/identity"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/persistentid"
)

// AccountEmailBudget persists attempt limits across process restarts.
func (c *Checker) AccountEmailBudget(ctx context.Context, digest string, limit int) (bool, error) {
	var count int
	err := c.db.QueryRowContext(ctx, `INSERT INTO account_email_rate_limits(subject_digest,window_start,attempts)
		VALUES($1,clock_timestamp(),1) ON CONFLICT(subject_digest) DO UPDATE SET
		attempts=CASE WHEN account_email_rate_limits.window_start<clock_timestamp()-interval '15 minutes' THEN 1 ELSE least(account_email_rate_limits.attempts+1,100000) END,
		window_start=CASE WHEN account_email_rate_limits.window_start<clock_timestamp()-interval '15 minutes' THEN clock_timestamp() ELSE account_email_rate_limits.window_start END
		RETURNING attempts`, digest).Scan(&count)
	return count <= limit, err
}

func (c *Checker) AccountEmailStart(ctx context.Context, email, actor, digest, hash, purpose string) (bool, error) {
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1,7310))", email); err != nil {
		return false, err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM account_email_challenges WHERE token_digest IN
		(SELECT token_digest FROM account_email_challenges WHERE expires_at<now() ORDER BY expires_at LIMIT 64)`); err != nil {
		return false, err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM account_email_rate_limits WHERE subject_digest IN
		(SELECT subject_digest FROM account_email_rate_limits WHERE window_start<now()-interval '1 day' LIMIT 64)`); err != nil {
		return false, err
	}
	var existing string
	err = tx.QueryRowContext(ctx, "SELECT identity_id::text FROM account_email_credentials WHERE email=$1", email).Scan(&existing)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return false, err
	}
	if purpose == "RESET" {
		if existing == "" {
			return false, nil
		}
		actor = existing
		hash = ""
	} else if purpose != "REGISTER" || existing != "" {
		return false, nil
	}
	if actor != "" {
		if _, err = tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1,7301))", actor); err != nil {
			return false, err
		}
		var allowed bool
		err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM identities WHERE id=$1::uuid)
			AND NOT apgic_account_restricted($1::uuid)
			AND NOT EXISTS(SELECT 1 FROM delete_account_requests WHERE identity_id=$1::uuid AND state<>'REQUESTED')
			AND ($2='RESET' OR NOT EXISTS(SELECT 1 FROM account_email_credentials WHERE identity_id=$1::uuid))`, actor, purpose).Scan(&allowed)
		if err != nil || !allowed {
			return false, err
		}
	}
	// Retain older valid challenges: an unauthenticated request must not
	// invalidate a legitimate user's link before its natural expiry.
	_, err = tx.ExecContext(ctx, `INSERT INTO account_email_challenges(token_digest,email,identity_id,password_hash,purpose,expires_at)
		VALUES($1,$2,NULLIF($3,'')::uuid,$4,$5,now()+interval '20 minutes')`, digest, email, actor, hash, purpose)
	if err != nil {
		return false, err
	}
	return true, tx.Commit()
}

// AccountEmailComplete consumes an email proof exactly once, with the original
// browser identity binding for legacy registration. No account merge is allowed.
func (c *Checker) AccountEmailComplete(ctx context.Context, digest, actor, newHash string) (string, error) {
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	var email, bound, hash, purpose string
	err = tx.QueryRowContext(ctx, `SELECT email,coalesce(identity_id::text,''),password_hash,purpose
		FROM account_email_challenges WHERE token_digest=$1 AND expires_at>now()`, digest).Scan(&email, &bound, &hash, &purpose)
	if errors.Is(err, sql.ErrNoRows) {
		return "", identity.ErrEmailCredential
	}
	if err != nil {
		return "", err
	}
	if _, err = tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1,7310))", email); err != nil {
		return "", err
	}
	if purpose == "REGISTER" && bound != actor {
		return "", identity.ErrEmailCredential
	}
	if purpose == "REGISTER" && bound == "" {
		bound, err = persistentid.New()
		if err != nil {
			return "", err
		}
		if _, err = tx.ExecContext(ctx, "INSERT INTO identities(id) VALUES($1::uuid)", bound); err != nil {
			return "", err
		}
	}
	if _, err = tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1,7301))", bound); err != nil {
		return "", err
	}
	var allowed bool
	err = tx.QueryRowContext(ctx, `SELECT NOT apgic_account_restricted($1::uuid)
		AND NOT EXISTS(SELECT 1 FROM delete_account_requests WHERE identity_id=$1::uuid AND state<>'REQUESTED')
		AND NOT EXISTS(SELECT 1 FROM deletion_revoked_identities WHERE identity_id=$1::uuid)`, bound).Scan(&allowed)
	if err != nil {
		return "", err
	}
	if !allowed {
		return "", identity.ErrEmailCredential
	}
	result, err := tx.ExecContext(ctx, "DELETE FROM account_email_challenges WHERE token_digest=$1 AND expires_at>now()", digest)
	if err != nil {
		return "", err
	}
	n, err := result.RowsAffected()
	if err != nil || n != 1 {
		return "", identity.ErrEmailCredential
	}
	if purpose == "REGISTER" {
		if (hash == "") == (newHash == "") {
			return "", identity.ErrEmailCredential
		}
		if hash != "" {
			newHash = hash
		}
		result, err = tx.ExecContext(ctx, `INSERT INTO account_email_credentials(identity_id,email,password_hash,verified_at)
			VALUES($1::uuid,$2,$3,now()) ON CONFLICT DO NOTHING`, bound, email, newHash)
	} else if purpose == "RESET" && newHash != "" {
		result, err = tx.ExecContext(ctx, `UPDATE account_email_credentials SET password_hash=$3,updated_at=now()
			WHERE identity_id=$1::uuid AND email=$2`, bound, email, newHash)
	} else {
		return "", identity.ErrEmailCredential
	}
	if err != nil {
		return "", err
	}
	n, err = result.RowsAffected()
	if err != nil || n != 1 {
		return "", identity.ErrEmailCredential
	}
	if _, err = tx.ExecContext(ctx, "DELETE FROM account_email_challenges WHERE email=$1 OR identity_id=$2::uuid", email, bound); err != nil {
		return "", err
	}
	if _, err = tx.ExecContext(ctx, "UPDATE account_paired_sessions SET revoked_at=now() WHERE identity_id=$1::uuid AND revoked_at IS NULL", bound); err != nil {
		return "", err
	}
	if _, err = tx.ExecContext(ctx, "DELETE FROM account_device_pairings WHERE identity_id=$1::uuid", bound); err != nil {
		return "", err
	}
	if err = tx.Commit(); err != nil {
		return "", err
	}
	return bound, nil
}

func (c *Checker) AccountEmailLookup(ctx context.Context, email string) (string, string, error) {
	var actor, hash string
	err := c.db.QueryRowContext(ctx, `SELECT identity_id::text,password_hash FROM account_email_credentials
		WHERE email=$1 AND NOT apgic_account_restricted(identity_id)
		AND NOT EXISTS(SELECT 1 FROM delete_account_requests WHERE identity_id=account_email_credentials.identity_id AND state<>'REQUESTED')`, email).Scan(&actor, &hash)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", nil
	}
	return actor, hash, err
}

// Credential login issues the existing durable, revocable session format.
// Password revalidation and the privileged factor share the identity lock.
func (c *Checker) AccountEmailSession(ctx context.Context, actor, hash, code, id, digest string, expires time.Time, key [32]byte, now time.Time) error {
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1,7301))", actor); err != nil {
		return err
	}
	var privileged, allowed bool
	err = tx.QueryRowContext(ctx, `SELECT
		EXISTS(SELECT 1 FROM platform_admin_grants WHERE identity_id=$1::uuid AND revoked_at IS NULL)
		OR EXISTS(SELECT 1 FROM specialist_moderator_grants WHERE identity_id=$1::uuid AND revoked_at IS NULL),
		EXISTS(SELECT 1 FROM account_email_credentials WHERE identity_id=$1::uuid AND password_hash=$2)
		AND NOT apgic_account_restricted($1::uuid)
		AND NOT EXISTS(SELECT 1 FROM delete_account_requests WHERE identity_id=$1::uuid AND state<>'REQUESTED')
		AND NOT EXISTS(SELECT 1 FROM deletion_revoked_identities WHERE identity_id=$1::uuid)`, actor, hash).Scan(&privileged, &allowed)
	if err != nil {
		return err
	}
	if !allowed {
		return identity.ErrEmailCredential
	}
	if privileged {
		if key == ([32]byte{}) || len(code) != 6 {
			return identity.ErrEmailCredential
		}
		if err = consumeModeratorProofTx(ctx, tx, actor, code, key, now); err != nil {
			return identity.ErrEmailCredential
		}
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO account_paired_sessions(id,identity_id,cookie_digest,expires_at,email_mfa_verified)
		VALUES($1::uuid,$2::uuid,$3,$4,$5)`, id, actor, digest, expires, privileged); err != nil {
		return err
	}
	return tx.Commit()
}

func (c *Checker) AccountEmailLegacyBlocked(ctx context.Context, actor string) (bool, error) {
	if c == nil || c.db == nil {
		return false, errors.New("email storage unavailable")
	}
	var blocked bool
	err := c.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM account_email_credentials WHERE identity_id=$1::uuid)", actor).Scan(&blocked)
	return blocked, err
}

func (c *Checker) AccountEmailLogout(ctx context.Context, actor, digest string) error {
	_, err := c.db.ExecContext(ctx, "UPDATE account_paired_sessions SET revoked_at=now() WHERE identity_id=$1::uuid AND cookie_digest=$2 AND revoked_at IS NULL", actor, digest)
	return err
}

func (c *Checker) VerifiedAccountIdentity(ctx context.Context, email string) (string, error) {
	var actor string
	err := c.db.QueryRowContext(ctx, `SELECT identity_id::text FROM account_email_credentials
		WHERE email=$1 AND NOT apgic_account_restricted(identity_id)
		AND NOT EXISTS(SELECT 1 FROM delete_account_requests WHERE identity_id=account_email_credentials.identity_id AND state<>'REQUESTED')`, email).Scan(&actor)
	return actor, err
}

func (c *Checker) AccountEmailStatus(ctx context.Context, actor string) (string, bool, error) {
	var email string
	var privileged bool
	err := c.db.QueryRowContext(ctx, `SELECT COALESCE((SELECT email FROM account_email_credentials WHERE identity_id=$1::uuid),''),
		EXISTS(SELECT 1 FROM platform_admin_grants WHERE identity_id=$1::uuid AND revoked_at IS NULL)
		OR EXISTS(SELECT 1 FROM specialist_moderator_grants WHERE identity_id=$1::uuid AND revoked_at IS NULL)`, actor).Scan(&email, &privileged)
	return email, privileged, err
}

func (c *Checker) AccountEmailRegistrationHash(ctx context.Context, digest string) (string, error) {
	var hash string
	err := c.db.QueryRowContext(ctx, "SELECT password_hash FROM account_email_challenges WHERE token_digest=$1 AND purpose='REGISTER' AND expires_at>now()", digest).Scan(&hash)
	return hash, err
}

func (c *Checker) AccountEmailBindRegistration(ctx context.Context, digest, browser string) error {
	_, err := c.db.ExecContext(ctx, `UPDATE account_email_challenges SET browser_digest=$2 WHERE token_digest=$1 AND purpose='REGISTER' AND password_hash<>'' AND expires_at>now()`, digest, browser)
	return err
}

// AccountEmailResend reserves a bounded additional proof without invalidating
// the previous delivered proof. Completion consumes all sibling challenges.
func (c *Checker) AccountEmailResend(ctx context.Context, browser, digest, actor string) (string, error) {
	var email string
	err := c.db.QueryRowContext(ctx, `WITH reserved AS (
		UPDATE account_email_challenges
		SET last_sent_at=now(), resend_count=resend_count+1, expires_at=least(now()+interval '20 minutes',created_at+interval '1 hour')
		WHERE browser_digest=$1 AND purpose='REGISTER' AND password_hash<>''
			AND coalesce(identity_id::text,'')=$3 AND expires_at>now()
			AND created_at>now()-interval '1 hour'
			AND last_sent_at<=now()-interval '60 seconds' AND resend_count<4
		RETURNING email,identity_id,password_hash,created_at
	)
	INSERT INTO account_email_challenges(token_digest,email,identity_id,password_hash,purpose,expires_at,created_at)
	SELECT $2,email,identity_id,password_hash,'REGISTER',least(now()+interval '20 minutes',created_at+interval '1 hour'),created_at FROM reserved
	RETURNING email`, browser, digest, actor).Scan(&email)
	if errors.Is(err, sql.ErrNoRows) {
		return "", identity.ErrEmailCredential
	}
	return email, err
}

// AccountEmailPending returns only browser-bound registration state, never
// a recipient address, password hash or proof.
func (c *Checker) AccountEmailPending(ctx context.Context, browser, actor string) (bool, error) {
	var pending bool
	err := c.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM account_email_challenges
		WHERE browser_digest=$1 AND purpose='REGISTER' AND password_hash<>''
		AND coalesce(identity_id::text,'')=$2 AND expires_at>now())`, browser, actor).Scan(&pending)
	return pending, err
}

// RecordAccountEmailDelivery stores aggregate observations only. SMTP acceptance
// does not imply inbox delivery. Retention is bounded to 30 days on writes.
func (c *Checker) RecordAccountEmailDelivery(ctx context.Context, purpose string, accepted bool) error {
	if purpose != "REGISTER" && purpose != "RESET" && purpose != "RESEND" {
		return errors.New("invalid email delivery purpose")
	}
	if c == nil || c.db == nil {
		return errors.New("email storage unavailable")
	}
	_, err := c.db.ExecContext(ctx, `WITH cleanup AS (
		DELETE FROM account_email_delivery_observations WHERE bucket_hour<now()-interval '30 days'
	)
	INSERT INTO account_email_delivery_observations(bucket_hour,purpose,accepted,failed,last_attempt_at)
	VALUES(date_trunc('hour',clock_timestamp(),'UTC'),$1,CASE WHEN $2::boolean THEN 1 ELSE 0 END,
	CASE WHEN $2::boolean THEN 0 ELSE 1 END,clock_timestamp())
	ON CONFLICT(bucket_hour,purpose) DO UPDATE SET
	accepted=account_email_delivery_observations.accepted+EXCLUDED.accepted,
	failed=account_email_delivery_observations.failed+EXCLUDED.failed,
	last_attempt_at=greatest(account_email_delivery_observations.last_attempt_at,EXCLUDED.last_attempt_at)`, purpose, accepted)
	return err
}
