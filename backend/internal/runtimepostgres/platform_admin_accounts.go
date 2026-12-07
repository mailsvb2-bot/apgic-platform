package runtimepostgres

import (
	"context"
	"strings"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/persistentid"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/specialist"
)

// ClientIdentityRestricted is a session admission check, not an erasure status.
func (c *Checker) ClientIdentityRestricted(ctx context.Context, identity string) (bool, error) {
	var restricted bool
	err := c.db.QueryRowContext(ctx, `SELECT apgic_account_restricted($1::uuid)`, identity).Scan(&restricted)
	return restricted, err
}

// AdminSetAccountRestriction changes access, never the identity's financial or deletion state.
func (c *Checker) AdminSetAccountRestriction(ctx context.Context, actor, target, code, reason string, restrict bool, key [32]byte, now time.Time) error {
	if key == ([32]byte{}) || !financeUUIDPattern.MatchString(actor) || !financeUUIDPattern.MatchString(target) || actor == target || len(strings.TrimSpace(reason)) < 3 || len(reason) > 500 {
		return specialist.ErrOfferNotAuthorized
	}
	ctx, cancel := context.WithTimeout(ctx, specialistWriteTimeout)
	defer cancel()
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	first, second := actor, target
	if first > second {
		first, second = second, first
	}
	for _, identity := range []string{first, second} {
		if _, err = tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1, 7301))", identity); err != nil {
			return err
		}
	}
	var allowed bool
	err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM platform_admin_grants WHERE identity_id=$1::uuid
		AND revoked_at IS NULL AND granted_at<=now())
		AND NOT apgic_account_restricted($1::uuid)
		AND EXISTS(SELECT 1 FROM identities WHERE id=$2::uuid)
		AND NOT EXISTS(SELECT 1 FROM delete_account_requests WHERE identity_id IN ($1::uuid,$2::uuid) AND state<>'REQUESTED')`, actor, target).Scan(&allowed)
	if err != nil {
		return err
	}
	if !allowed {
		return specialist.ErrOfferNotAuthorized
	}
	if err = consumeModeratorProofTx(ctx, tx, actor, code, key, now); err != nil {
		return err
	}
	// Match the canonical hold admission lock; a new hold cannot race restriction.
	if _, err = tx.ExecContext(ctx, `SELECT id FROM identities WHERE id=$1::uuid FOR UPDATE`, target); err != nil {
		return err
	}
	var previous bool
	err = tx.QueryRowContext(ctx, `SELECT apgic_account_restricted($1::uuid)`, target).Scan(&previous)
	if err != nil {
		return err
	}
	if previous == restrict {
		return specialist.ErrSlotConflict
	}
	if restrict {
		_, err = tx.ExecContext(ctx, `INSERT INTO platform_account_restrictions(identity_id,restricted_by)
			VALUES($1::uuid,$2::uuid) ON CONFLICT(identity_id) DO UPDATE SET
			restricted_at=clock_timestamp(),restricted_by=EXCLUDED.restricted_by,restored_at=NULL`, target, actor)
	} else {
		_, err = tx.ExecContext(ctx, `UPDATE platform_account_restrictions SET restored_at=GREATEST(clock_timestamp(),restricted_at)
			WHERE identity_id=$1::uuid AND restored_at IS NULL`, target)
	}
	if err != nil {
		return err
	}
	if restrict {
		if _, err = tx.ExecContext(ctx, "UPDATE account_paired_sessions SET revoked_at=now() WHERE identity_id=$1::uuid AND revoked_at IS NULL", target); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "DELETE FROM account_device_pairings WHERE identity_id=$1::uuid", target); err != nil {
			return err
		}
	}
	id, err := persistentid.New()
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO audit_records
		(id,actor_id,action,scope,resource_ref,old_state,new_state,reason,policy_version,correlation_id)
		VALUES($1::uuid,$2,'platform.admin.account.restriction','apgic/platform-admin',$3,
		jsonb_build_object('restricted',$4::boolean),jsonb_build_object('restricted',$5::boolean),
		$6,'platform-admin-v1',$7)`, id, actor, target, previous, restrict, reason, "platform-admin:"+id); err != nil {
		return err
	}
	return tx.Commit()
}
