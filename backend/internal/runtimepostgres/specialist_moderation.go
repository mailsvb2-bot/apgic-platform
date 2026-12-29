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

// ModerationQueue retains the legacy first-page signature.
func (c *Checker) ModerationQueue(ctx context.Context, actor string) ([]specialist.Profile, error) {
	page, err := c.ModerationQueuePage(ctx, actor, "")
	return page.Profiles, err
}

const moderationEligible = `p.identity_id<>$1::uuid
 AND NOT EXISTS (SELECT 1 FROM delete_account_requests d WHERE d.identity_id=p.identity_id AND d.state<>'REQUESTED')
 AND (p.review_state IN ('PENDING','MANUAL_REVIEW') OR EXISTS(
 SELECT 1 FROM specialist_evidence e WHERE e.specialist_id=p.id AND e.state='SUBMITTED'))`

// ModerationQueuePage uses the existing actor identity lock and fresh grant
// check on every page. The timestamp-bound anchor must still be eligible in
// the same statement snapshot as the next rows.
func (c *Checker) ModerationQueuePage(ctx context.Context, actor, after string) (specialist.ModerationPage, error) {
	page := specialist.ModerationPage{Profiles: []specialist.Profile{}}
	if c == nil || c.db == nil {
		return page, specialist.ErrOfferNotAuthorized
	}
	ctx, cancel := context.WithTimeout(ctx, specialistWriteTimeout)
	defer cancel()
	id, stamp, err := specialist.ParseModerationCursor(after)
	if err != nil {
		return page, err
	}
	tx, err := c.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return page, err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1, 7301))", actor); err != nil {
		return page, err
	}
	var allowed bool
	err = tx.QueryRowContext(ctx, `SELECT EXISTS (
 SELECT 1 FROM specialist_moderator_grants WHERE identity_id=$1::uuid
 AND revoked_at IS NULL AND granted_at<=now()
 AND NOT apgic_account_restricted(identity_id)
 AND NOT EXISTS (SELECT 1 FROM delete_account_requests d WHERE d.identity_id=$1::uuid AND d.state<>'REQUESTED'))`, actor).Scan(&allowed)
	if err != nil {
		return page, err
	}
	if !allowed {
		return page, specialist.ErrOfferNotAuthorized
	}
	var rows *sql.Rows
	if after == "" {
		rows, err = tx.QueryContext(ctx, `SELECT true,p.id::text,p.identity_id::text,(extract(epoch from p.updated_at)*1000000)::bigint FROM specialist_profiles p
 WHERE `+moderationEligible+` ORDER BY p.updated_at,p.id LIMIT $2`, actor, specialist.ModerationPageSize+1)
	} else {
		rows, err = tx.QueryContext(ctx, `WITH anchor AS (
 SELECT p.id,p.updated_at FROM specialist_profiles p WHERE p.id=$2::uuid AND (extract(epoch from p.updated_at)*1000000)::bigint=$3 AND `+moderationEligible+`
 )
 SELECT EXISTS(SELECT 1 FROM anchor),q.id::text,q.identity_id::text,(extract(epoch from q.updated_at)*1000000)::bigint
 FROM (SELECT 1) marker LEFT JOIN LATERAL (
 SELECT p.id,p.identity_id,p.updated_at FROM specialist_profiles p CROSS JOIN anchor a
 WHERE `+moderationEligible+` AND (p.updated_at,p.id)>(a.updated_at,a.id)
 ORDER BY p.updated_at,p.id LIMIT $4
 ) q ON true ORDER BY q.updated_at,q.id`, actor, id, stamp, specialist.ModerationPageSize+1)
	}
	if err != nil {
		return page, err
	}
	defer rows.Close()
	type key struct {
		profile, identity string
		stamp             int64
	}
	keys := make([]key, 0, specialist.ModerationPageSize+1)
	for rows.Next() {
		var valid bool
		var pid, iid sql.NullString
		var ts sql.NullInt64
		if err = rows.Scan(&valid, &pid, &iid, &ts); err != nil {
			return page, err
		}
		if !valid {
			return page, specialist.ErrModerationCursorStale
		}
		if !pid.Valid {
			continue
		}
		if !iid.Valid || !ts.Valid {
			return page, specialist.ErrModerationCursorStale
		}
		keys = append(keys, key{pid.String, iid.String, ts.Int64})
	}
	if err = rows.Err(); err != nil {
		return page, err
	}
	if err = rows.Close(); err != nil {
		return page, err
	}
	if len(keys) > specialist.ModerationPageSize {
		keys = keys[:specialist.ModerationPageSize]
		tail := keys[len(keys)-1]
		page.NextCursor = specialist.ModerationCursor(tail.profile, tail.stamp)
	}
	for _, k := range keys {
		profile, err := loadSpecialistProfileTx(ctx, tx, k.identity)
		if err != nil {
			return specialist.ModerationPage{}, err
		}
		if profile.ID != k.profile {
			return specialist.ModerationPage{}, specialist.ErrModerationCursorStale
		}
		page.Profiles = append(page.Profiles, profile)
	}
	if err = tx.Commit(); err != nil {
		return specialist.ModerationPage{}, err
	}
	return page, nil
}
