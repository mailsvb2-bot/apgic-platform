package runtimepostgres

import (
	"context"
	"database/sql"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/specialist"
)

func (c *Checker) ActiveSpecialistModerator(ctx context.Context, identityID string) (bool, error) {
	var granted bool
	err := c.db.QueryRowContext(ctx, `SELECT EXISTS (
 SELECT 1 FROM specialist_moderator_grants WHERE identity_id=$1::uuid
 AND revoked_at IS NULL AND granted_at<=now()
 AND NOT apgic_account_restricted(identity_id)
 AND NOT EXISTS (SELECT 1 FROM delete_account_requests d WHERE d.identity_id=$1::uuid AND d.state<>'REQUESTED'))`, identityID).Scan(&granted)
	return granted, err
}

// ModerationQueue reads canonical profiles and evidence in a bounded authorization-serialized transaction.
func (c *Checker) ModerationQueue(ctx context.Context, actor string) ([]specialist.Profile, error) {
	ctx, cancel := context.WithTimeout(ctx, specialistWriteTimeout)
	defer cancel()
	tx, err := c.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	// The same identity lock is used by grant revocation and account deletion.
	// Take it before reading private evidence so a completed revocation cannot
	// be bypassed by a stale repeatable-read authorization snapshot.
	if _, err = tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1, 7301))", actor); err != nil {
		return nil, err
	}
	var allowed bool
	err = tx.QueryRowContext(ctx, `SELECT EXISTS (
 SELECT 1 FROM specialist_moderator_grants WHERE identity_id=$1::uuid
 AND revoked_at IS NULL AND granted_at<=now()
 AND NOT apgic_account_restricted(identity_id)
 AND NOT EXISTS (SELECT 1 FROM delete_account_requests d WHERE d.identity_id=$1::uuid AND d.state<>'REQUESTED'))`, actor).Scan(&allowed)
	if err != nil {
		return nil, err
	}
	if !allowed {
		return nil, specialist.ErrOfferNotAuthorized
	}
	rows, err := tx.QueryContext(ctx, `SELECT identity_id::text FROM specialist_profiles p
 WHERE identity_id<>$1::uuid AND NOT EXISTS (SELECT 1 FROM delete_account_requests d WHERE d.identity_id=p.identity_id AND d.state<>'REQUESTED') AND (review_state IN ('PENDING','MANUAL_REVIEW')
 OR EXISTS(SELECT 1 FROM specialist_evidence e WHERE e.specialist_id=p.id AND e.state='SUBMITTED'))
 ORDER BY updated_at,id LIMIT 50`, actor)
	if err != nil {
		return nil, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	profiles := make([]specialist.Profile, 0, len(ids))
	for _, id := range ids {
		profile, err := loadSpecialistProfileTx(ctx, tx, id)
		if err != nil {
			return nil, err
		}
		profiles = append(profiles, profile)
	}
	return profiles, tx.Commit()
}
