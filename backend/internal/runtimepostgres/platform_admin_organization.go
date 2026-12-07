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

// AdminSetOrganizationMemberSuspended changes only membership access, never
// ownership or historical records. Owners require a separate succession policy.
func (c *Checker) AdminSetOrganizationMemberSuspended(ctx context.Context, actor, organizationID, member, code, reason string, suspended bool, key [32]byte, now time.Time) error {
	reason = strings.TrimSpace(reason)
	if key == ([32]byte{}) || !financeUUIDPattern.MatchString(actor) || !financeUUIDPattern.MatchString(organizationID) || !financeUUIDPattern.MatchString(member) || actor == member || len(reason) < 3 || len(reason) > 500 {
		return specialist.ErrOfferNotAuthorized
	}
	ctx, cancel := context.WithTimeout(ctx, organizationWriteTimeout)
	defer cancel()
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	first, second := actor, member
	if first > second {
		first, second = second, first
	}
	for _, identity := range []string{first, second} {
		if _, err = tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1, 7301))", identity); err != nil {
			return err
		}
	}
	var allowed bool
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM platform_admin_grants
		WHERE identity_id=$1::uuid AND revoked_at IS NULL AND granted_at<=now())
		AND NOT apgic_account_restricted($1::uuid)
		AND NOT EXISTS(SELECT 1 FROM delete_account_requests WHERE identity_id IN ($1::uuid,$2::uuid) AND state<>'REQUESTED')`, actor, member).Scan(&allowed); err != nil {
		return err
	}
	if !allowed {
		return specialist.ErrOfferNotAuthorized
	}
	if err = consumeModeratorProofTx(ctx, tx, actor, code, key, now); err != nil {
		return err
	}
	var status string
	if err = tx.QueryRowContext(ctx, "SELECT status FROM organizations WHERE id=$1::uuid FOR UPDATE", organizationID).Scan(&status); err != nil {
		if err == sql.ErrNoRows {
			return specialist.ErrSlotConflict
		}
		return err
	}
	if status != "ACTIVE" {
		return specialist.ErrSlotConflict
	}
	from, to := "ACTIVE", "SUSPENDED"
	if !suspended {
		from, to = to, from
	}
	result, err := tx.ExecContext(ctx, `UPDATE organization_memberships m SET status=$4
		WHERE m.organization_id=$1::uuid AND m.identity_id=$2::uuid AND m.status=$3
		AND NOT EXISTS(SELECT 1 FROM organization_ownerships w WHERE w.organization_id=m.organization_id
		AND w.identity_id=m.identity_id AND w.status='ACTIVE')
		AND ($4='SUSPENDED' OR NOT apgic_account_restricted(m.identity_id))`, organizationID, member, from, to)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count != 1 {
		return specialist.ErrSlotConflict
	}
	id, err := persistentid.New()
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO audit_records
		(id,actor_id,action,scope,resource_ref,old_state,new_state,reason,policy_version,correlation_id)
		VALUES($1::uuid,$2,'platform.admin.organization.member.access','apgic/platform-admin',$3,
		jsonb_build_object('status',$4::text),jsonb_build_object('status',$5::text),$6,'platform-admin-v1',$7)`,
		id, actor, organizationID+"/"+member, from, to, reason, "platform-admin:"+id); err != nil {
		return err
	}
	return tx.Commit()
}
