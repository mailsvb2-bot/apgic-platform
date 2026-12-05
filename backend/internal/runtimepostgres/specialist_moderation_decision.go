package runtimepostgres

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base32"
	"errors"
	"strings"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/persistentid"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/specialist"
)

// ProvisionSpecialistModerator is a restricted server operation, never an HTTP grant.
func (c *Checker) ProvisionSpecialistModerator(ctx context.Context, actor, approver, approval string, key [32]byte) (string, error) {
	if key == ([32]byte{}) || !financeUUIDPattern.MatchString(actor) || strings.TrimSpace(approver) == "" || strings.TrimSpace(approval) == "" {
		return "", specialist.ErrOfferNotAuthorized
	}
	id, err := persistentid.New()
	if err != nil {
		return "", err
	}
	secret := make([]byte, 20)
	if _, err = rand.Read(secret); err != nil {
		return "", err
	}
	ciphertext, err := financeMFAEncrypt(key, "specialist-moderation:"+id, secret)
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, specialistWriteTimeout)
	defer cancel()
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1, 7301))", actor); err != nil {
		return "", err
	}
	result, err := tx.ExecContext(ctx, `INSERT INTO specialist_moderator_grants
 (id,identity_id,granted_by,approval_ref,encrypted_factor)
 SELECT $1::uuid,i.id,$3,$4,$5 FROM identities i WHERE i.id=$2::uuid
 AND NOT EXISTS (SELECT 1 FROM delete_account_requests d WHERE d.identity_id=i.id AND d.state<>'REQUESTED')`, id, actor, approver, approval, ciphertext)
	if err != nil {
		return "", err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return "", err
	}
	if count != 1 {
		return "", specialist.ErrOfferNotAuthorized
	}
	if err = tx.Commit(); err != nil {
		return "", err
	}
	return base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(secret), nil
}

// ModerateSpecialist consumes a fresh possession proof and executes the original
// review owner inside the same transaction as the locked, revocable grant.
func (c *Checker) ModerateSpecialist(ctx context.Context, actor, subject, kind string, approved bool, code string, key [32]byte, now time.Time) error {
	if key == ([32]byte{}) || !financeUUIDPattern.MatchString(actor) || !financeUUIDPattern.MatchString(subject) || (kind != "profile" && kind != "evidence") {
		return specialist.ErrOfferNotAuthorized
	}
	ctx, cancel := context.WithTimeout(ctx, specialistWriteTimeout)
	defer cancel()
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Serialize account withdrawal and moderation of either participant in a
	// stable order. Resolve evidence ownership before acquiring identity locks.
	var targetOwner string
	if kind == "profile" {
		targetOwner = subject
	} else {
		err = tx.QueryRowContext(ctx, `SELECT p.identity_id::text FROM specialist_evidence e
 JOIN specialist_profiles p ON p.id=e.specialist_id WHERE e.id=$1::uuid`, subject).Scan(&targetOwner)
		if errors.Is(err, sql.ErrNoRows) {
			return specialist.ErrEvidenceInvalid
		}
		if err != nil {
			return err
		}
	}
	if targetOwner == actor {
		return specialist.ErrOfferNotAuthorized
	}
	first, second := actor, targetOwner
	if first > second {
		first, second = second, first
	}
	for _, identity := range []string{first, second} {
		if _, err = tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1, 7301))", identity); err != nil {
			return err
		}
	}
	var grant string
	var ciphertext []byte
	var last int64
	var failures int
	var locked sql.NullTime
	err = tx.QueryRowContext(ctx, `SELECT id::text,encrypted_factor,last_accepted_step,failure_count,locked_until
 FROM specialist_moderator_grants WHERE identity_id=$1::uuid AND revoked_at IS NULL
 AND granted_at<=$2 AND NOT EXISTS (SELECT 1 FROM delete_account_requests d WHERE d.identity_id=$1::uuid AND d.state<>'REQUESTED') FOR UPDATE`, actor, now.UTC()).Scan(&grant, &ciphertext, &last, &failures, &locked)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && (len(ciphertext) == 0 || (locked.Valid && locked.Time.After(now)))) {
		return specialist.ErrOfferNotAuthorized
	}
	if err != nil {
		return err
	}
	secret, err := financeMFADecrypt(key, "specialist-moderation:"+grant, ciphertext)
	if err != nil {
		return specialist.ErrOfferNotAuthorized
	}
	if locked.Valid {
		failures = 0
	}
	step := financeMFAMatch(secret, code, now, last)
	if step < 0 {
		failures++
		var until any
		if failures >= 5 {
			failures = 5
			until = now.Add(15 * time.Minute).UTC()
		}
		if _, err = tx.ExecContext(ctx, `UPDATE specialist_moderator_grants SET failure_count=$2,locked_until=$3 WHERE id=$1::uuid`, grant, failures, until); err != nil {
			return err
		}
		if err = tx.Commit(); err != nil {
			return err
		}
		return specialist.ErrOfferNotAuthorized
	}
	var deleting bool
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM delete_account_requests WHERE identity_id=$1::uuid AND state<>'REQUESTED')`, targetOwner).Scan(&deleting); err != nil {
		return err
	}
	if targetOwner == actor || deleting {
		return specialist.ErrOfferNotAuthorized
	}
	if _, err = tx.ExecContext(ctx, `UPDATE specialist_moderator_grants SET last_accepted_step=$2,failure_count=0,locked_until=NULL WHERE id=$1::uuid`, grant, step); err != nil {
		return err
	}
	if kind == "profile" {
		var state string
		if err = tx.QueryRowContext(ctx, `SELECT review_state FROM specialist_profiles WHERE identity_id=$1::uuid FOR UPDATE`, subject).Scan(&state); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return specialist.ErrProfileNotFound
			}
			return err
		}
		if state != "PENDING" && state != "MANUAL_REVIEW" {
			return specialist.ErrProfileInvalid
		}
		err = reviewSpecialistProfileTx(ctx, tx, subject, approved, actor)
	} else {
		// The admin decision endpoint is a one-shot transition, not a way
		// to replay an old document decision using a new possession code.
		var state string
		if err = tx.QueryRowContext(ctx, `SELECT state FROM specialist_evidence WHERE id=$1::uuid FOR UPDATE`, subject).Scan(&state); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return specialist.ErrEvidenceInvalid
			}
			return err
		}
		if state != specialist.EvidenceSubmitted {
			return specialist.ErrEvidenceInvalid
		}
		err = reviewSpecialistEvidenceTx(ctx, tx, subject, approved, actor)
	}
	if err != nil {
		return err
	}
	return tx.Commit()
}

// RevokeSpecialistModerator removes authority and its possession secret atomically.
// Historical grant metadata is retained for audit; a revoked factor cannot be used.
func (c *Checker) RevokeSpecialistModerator(ctx context.Context, actor string) error {
	if !financeUUIDPattern.MatchString(actor) {
		return specialist.ErrOfferNotAuthorized
	}
	ctx, cancel := context.WithTimeout(ctx, specialistWriteTimeout)
	defer cancel()
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1, 7301))", actor); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE specialist_moderator_grants
 SET revoked_at=GREATEST(clock_timestamp(),granted_at+interval '1 microsecond'),
 encrypted_factor=NULL, failure_count=0, locked_until=NULL
 WHERE identity_id=$1::uuid AND revoked_at IS NULL`, actor)
	if err != nil {
		return err
	}
	return tx.Commit()
}
