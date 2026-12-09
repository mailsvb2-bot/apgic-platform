package runtimepostgres

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/specialist"
)

// SubmitEvidenceDocument reuses the existing qualification intake transaction.
// The digest is an idempotency reference, not a public download capability.
func (c *Checker) SubmitEvidenceDocument(actor, topic, kind string, payload []byte) (specialist.Profile, error) {
	media, err := specialist.EvidenceDocumentType(payload)
	if err != nil {
		return specialist.Profile{}, err
	}
	ref := fmt.Sprintf("private-document:%x", sha256.Sum256(payload))
	return c.submitEvidence(actor, topic, kind, ref, media, payload)
}

// ReadEvidenceDocument authorizes within the transaction, before reading bytes.
// Moderator grant revocation and account deletion share the identity lock.
func (c *Checker) ReadEvidenceDocument(ctx context.Context, actor, evidenceID string, moderator bool) (string, []byte, error) {
	if !financeUUIDPattern.MatchString(actor) || !financeUUIDPattern.MatchString(evidenceID) {
		return "", nil, specialist.ErrOfferNotAuthorized
	}
	ctx, cancel := context.WithTimeout(ctx, specialistWriteTimeout)
	defer cancel()
	tx, err := c.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return "", nil, err
	}
	defer tx.Rollback()
	// Resolve ownership without reading document bytes, then serialize both
	// identities in the same order used by the moderation decision owner.
	var owner string
	err = tx.QueryRowContext(ctx, `SELECT p.identity_id::text
	FROM specialist_evidence e JOIN specialist_profiles p ON p.id=e.specialist_id
	WHERE e.id=$1::uuid`, evidenceID).Scan(&owner)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil, specialist.ErrOfferNotAuthorized
	}
	if err != nil {
		return "", nil, err
	}
	if (!moderator && owner != actor) || (moderator && owner == actor) {
		return "", nil, specialist.ErrOfferNotAuthorized
	}
	first, second := actor, owner
	if first > second {
		first, second = second, first
	}
	if err = lockActiveSpecialistIdentityTx(ctx, tx, first); err != nil {
		return "", nil, err
	}
	if second != first {
		if err = lockActiveSpecialistIdentityTx(ctx, tx, second); err != nil {
			return "", nil, err
		}
	}
	var media string
	var payload []byte
	err = tx.QueryRowContext(ctx, `SELECT d.media_type,d.payload
	FROM specialist_evidence_documents d JOIN specialist_evidence e ON e.id=d.evidence_id
	JOIN specialist_profiles p ON p.id=e.specialist_id
	WHERE e.id=$2::uuid AND NOT apgic_account_restricted($1::uuid)
	AND NOT EXISTS(SELECT 1 FROM delete_account_requests x WHERE x.identity_id=p.identity_id AND x.state<>'REQUESTED')
	AND ((NOT $3::boolean AND p.identity_id=$1::uuid)
	OR ($3::boolean AND p.identity_id<>$1::uuid AND EXISTS(
	SELECT 1 FROM specialist_moderator_grants g WHERE g.identity_id=$1::uuid
	AND g.revoked_at IS NULL AND g.granted_at<=now())))`, actor, evidenceID, moderator).Scan(&media, &payload)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil, specialist.ErrOfferNotAuthorized
	}
	if err != nil {
		return "", nil, err
	}
	if err = tx.Commit(); err != nil {
		return "", nil, err
	}
	return media, payload, nil
}
