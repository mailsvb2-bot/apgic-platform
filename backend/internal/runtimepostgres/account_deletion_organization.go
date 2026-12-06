package runtimepostgres

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/persistentid"
)

// withdrawDeletionOrganizationRolesTx removes authority without deleting the
// organization, products, or historical ownership. Never invent a successor.
func withdrawDeletionOrganizationRolesTx(ctx context.Context, tx *sql.Tx, owner string) error {
	rows, err := tx.QueryContext(ctx, `SELECT o.id::text FROM organizations o
		JOIN organization_memberships m ON m.organization_id=o.id
		WHERE m.identity_id=$1::uuid AND m.status='ACTIVE'
		ORDER BY o.id FOR UPDATE OF o`, owner)
	if err != nil {
		return err
	}
	var organizations []string
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		organizations = append(organizations, id)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, id := range organizations {
		// Lock all existing owners before deciding whether succession exists.
		owners, err := tx.QueryContext(ctx, `SELECT identity_id::text FROM organization_ownerships
			WHERE organization_id=$1::uuid AND status='ACTIVE'
			ORDER BY identity_id FOR UPDATE`, id)
		if err != nil {
			return err
		}
		for owners.Next() {
			var identity string
			if err = owners.Scan(&identity); err != nil {
				owners.Close()
				return err
			}
		}
		err = owners.Err()
		owners.Close()
		if err != nil {
			return err
		}
		var sole bool
		if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM organization_ownerships
			WHERE organization_id=$1::uuid AND identity_id=$2::uuid AND status='ACTIVE')
			AND NOT EXISTS(SELECT 1 FROM organization_ownerships x
			JOIN organization_memberships m ON m.organization_id=x.organization_id AND m.identity_id=x.identity_id
			WHERE x.organization_id=$1::uuid AND x.identity_id<>$2::uuid AND x.status='ACTIVE' AND m.status='ACTIVE'
			AND NOT EXISTS(SELECT 1 FROM delete_account_requests d WHERE d.identity_id=x.identity_id AND d.state<>'REQUESTED'))`, id, owner).Scan(&sole); err != nil {
			return err
		}
		if sole {
			// A business with another active member must not be silently
			// dissolved. For a personal organization with no remaining
			// participant, stop new trade while retaining historical records.
			var shared bool
			if err = tx.QueryRowContext(ctx, `SELECT EXISTS(
				SELECT 1 FROM organization_memberships
				WHERE organization_id=$1::uuid AND identity_id<>$2::uuid
				AND status IN ('ACTIVE','INVITED','SUSPENDED'))`, id, owner).Scan(&shared); err != nil {
				return err
			}
			if shared {
				continue
			}
			if err = archiveOrganizationTx(ctx, tx, id); err != nil {
				return err
			}
			auditID, err := persistentid.New()
			if err != nil {
				return err
			}
			if _, err = tx.ExecContext(ctx, `INSERT INTO audit_records
				(id,actor_id,action,scope,resource_ref,old_state,new_state,reason,policy_version,correlation_id)
				VALUES($1::uuid,$2,'ORGANIZATION_ARCHIVED_ON_OWNER_DELETION','ORGANIZATION',$3,
				'{"status":"ACTIVE"}'::jsonb,'{"status":"ARCHIVED"}'::jsonb,
				'CONFIRMED_ACCOUNT_DELETION','deletion-organization-v1',$4)`,
				auditID, owner, "organization:"+id, "deletion-organization:"+auditID); err != nil {
				return err
			}
		}
		if _, err = tx.ExecContext(ctx, `UPDATE organization_ownerships SET status='REVOKED',revoked_at=now()
			WHERE organization_id=$1::uuid AND identity_id=$2::uuid AND status='ACTIVE'`, id, owner); err != nil {
			return err
		}
		result, err := tx.ExecContext(ctx, `UPDATE organization_memberships SET status='LEFT'
			WHERE organization_id=$1::uuid AND identity_id=$2::uuid AND status='ACTIVE'`, id, owner)
		if err != nil {
			return err
		}
		count, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if count != 1 {
			return fmt.Errorf("organization membership withdrawal did not update exactly one row")
		}
		auditID, err := persistentid.New()
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO audit_records
			(id,actor_id,action,scope,resource_ref,old_state,new_state,reason,policy_version,correlation_id)
			VALUES($1::uuid,$2,'ORGANIZATION_MEMBERSHIP_WITHDRAWAL','ORGANIZATION',$3,
			'{"membership":"ACTIVE"}'::jsonb,'{"membership":"LEFT"}'::jsonb,
			'CONFIRMED_ACCOUNT_DELETION','deletion-organization-v1',$4)`,
			auditID, owner, "organization:"+id, "deletion-organization:"+auditID); err != nil {
			return err
		}
	}
	return nil
}

// archiveOrganizationTx stops new trade while retaining ownership, products,
// historical bookings and financial obligations. Caller locks the organization.
func archiveOrganizationTx(ctx context.Context, tx *sql.Tx, id string) error {
	if _, err := tx.ExecContext(ctx, `UPDATE organizations SET status='ARCHIVED',updated_at=now()
		WHERE id=$1::uuid AND status='ACTIVE'`, id); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `UPDATE organization_directions SET status='ARCHIVED',archived_at=COALESCE(archived_at,now())
		WHERE organization_id=$1::uuid AND status='ACTIVE'`, id)
	return err
}
