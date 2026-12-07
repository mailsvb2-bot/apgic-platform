package runtimepostgres

import (
	"context"
	"database/sql"
	"strings"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/persistentid"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/specialist"
)

// AdminArchiveOrganizationDirection preserves products and historical references.
// It is not a deletion of the organization or a cancellation of existing orders.
func (c *Checker) AdminArchiveOrganizationDirection(ctx context.Context, actor, organizationID, directionID, code, reason string, key [32]byte, now time.Time) error {
	if key == ([32]byte{}) || !financeUUIDPattern.MatchString(actor) || !financeUUIDPattern.MatchString(organizationID) || !financeUUIDPattern.MatchString(directionID) || len(strings.TrimSpace(reason)) < 3 || len(reason) > 500 {
		return specialist.ErrOfferNotAuthorized
	}
	ctx, cancel := context.WithTimeout(ctx, organizationWriteTimeout)
	defer cancel()
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1, 7301))", actor); err != nil {
		return err
	}
	var allowed bool
	err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM platform_admin_grants
		WHERE identity_id=$1::uuid AND revoked_at IS NULL AND granted_at<=now())
		AND NOT apgic_account_restricted($1::uuid)
		AND NOT EXISTS(SELECT 1 FROM delete_account_requests WHERE identity_id=$1::uuid AND state<>'REQUESTED')`, actor).Scan(&allowed)
	if err != nil {
		return err
	}
	if !allowed {
		return specialist.ErrOfferNotAuthorized
	}
	if err = consumeModeratorProofTx(ctx, tx, actor, code, key, now); err != nil {
		return err
	}
	var status string
	err = tx.QueryRowContext(ctx, `SELECT d.status FROM organization_directions d
		JOIN organizations o ON o.id=d.organization_id
		WHERE d.id=$1::uuid AND o.id=$2::uuid AND o.status='ACTIVE' FOR UPDATE OF o,d`, directionID, organizationID).Scan(&status)
	if err == sql.ErrNoRows || (err == nil && status != "ACTIVE") {
		return specialist.ErrSlotConflict
	}
	if err != nil {
		return err
	}
	if err = archiveOrganizationDirectionTx(ctx, tx, organizationID, directionID); err != nil {
		return err
	}
	id, err := persistentid.New()
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO audit_records
		(id,actor_id,action,scope,resource_ref,old_state,new_state,reason,policy_version,correlation_id)
		VALUES($1::uuid,$2,'platform.admin.organization.direction.archive','apgic/platform-admin',$3,
		'{"status":"ACTIVE"}'::jsonb,'{"status":"ARCHIVED"}'::jsonb,$4,'platform-admin-v1',$5)`,
		id, actor, directionID, reason, "platform-admin:"+id); err != nil {
		return err
	}
	return tx.Commit()
}

// AdminArchiveOrganization withdraws an organization from new owner-managed
// activity without destroying memberships, products or financial history.
func (c *Checker) AdminArchiveOrganization(ctx context.Context, actor, organizationID, code, reason string, key [32]byte, now time.Time) error {
	reason = strings.TrimSpace(reason)
	if key == ([32]byte{}) || !financeUUIDPattern.MatchString(actor) || !financeUUIDPattern.MatchString(organizationID) || len(reason) < 3 || len(reason) > 500 {
		return specialist.ErrOfferNotAuthorized
	}
	ctx, cancel := context.WithTimeout(ctx, organizationWriteTimeout)
	defer cancel()
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1, 7301))", actor); err != nil {
		return err
	}
	var allowed bool
	err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM platform_admin_grants
		WHERE identity_id=$1::uuid AND revoked_at IS NULL AND granted_at<=now())
		AND NOT apgic_account_restricted($1::uuid)
		AND NOT EXISTS(SELECT 1 FROM delete_account_requests WHERE identity_id=$1::uuid AND state<>'REQUESTED')`, actor).Scan(&allowed)
	if err != nil {
		return err
	}
	if !allowed {
		return specialist.ErrOfferNotAuthorized
	}
	if err = consumeModeratorProofTx(ctx, tx, actor, code, key, now); err != nil {
		return err
	}
	var status string
	err = tx.QueryRowContext(ctx, `SELECT status FROM organizations WHERE id=$1::uuid FOR UPDATE`, organizationID).Scan(&status)
	if err == sql.ErrNoRows || (err == nil && status != "ACTIVE") {
		return specialist.ErrSlotConflict
	}
	if err != nil {
		return err
	}
	if err = archiveOrganizationTx(ctx, tx, organizationID); err != nil {
		return err
	}
	id, err := persistentid.New()
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO audit_records
		(id,actor_id,action,scope,resource_ref,old_state,new_state,reason,policy_version,correlation_id)
		VALUES($1::uuid,$2,'platform.admin.organization.archive','apgic/platform-admin',$3,
		'{"status":"ACTIVE"}'::jsonb,'{"status":"ARCHIVED"}'::jsonb,$4,'platform-admin-v1',$5)`,
		id, actor, organizationID, reason, "platform-admin:"+id); err != nil {
		return err
	}
	return tx.Commit()
}
