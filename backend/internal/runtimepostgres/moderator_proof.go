package runtimepostgres

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/specialist"
)

// consumeModeratorProofTx shares the moderator factor, replay counter and lockout.
// Caller must hold the identity advisory lock. Invalid codes persist the failure
// counter and close the transaction; successful proofs remain transactional.
func consumeModeratorProofTx(ctx context.Context, tx *sql.Tx, actor, code string, key [32]byte, now time.Time) error {
	var grant string
	var ciphertext []byte
	var last int64
	var failures int
	var locked sql.NullTime
	err := tx.QueryRowContext(ctx, `SELECT id::text,encrypted_factor,last_accepted_step,failure_count,locked_until
		FROM specialist_moderator_grants WHERE identity_id=$1::uuid AND revoked_at IS NULL AND granted_at<=now()
		AND NOT EXISTS(SELECT 1 FROM delete_account_requests d WHERE d.identity_id=$1::uuid AND d.state<>'REQUESTED')
		AND NOT apgic_account_restricted(identity_id) FOR UPDATE`, actor).Scan(&grant, &ciphertext, &last, &failures, &locked)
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
	if _, err = tx.ExecContext(ctx, `UPDATE specialist_moderator_grants SET last_accepted_step=$2,failure_count=0,locked_until=NULL WHERE id=$1::uuid`, grant, step); err != nil {
		return err
	}
	return nil
}
