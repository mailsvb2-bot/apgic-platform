package runtimepostgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/organization"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/persistentid"
)

const organizationWriteTimeout = 3 * time.Second

func (c *Checker) CreateOrganization(identityID, name string) (organization.Snapshot, error) {
	if c == nil || c.db == nil {
		return organization.Snapshot{}, errors.New("postgres checker is not initialized")
	}
	name, err := organization.NormalizeOrganizationName(name)
	if err != nil {
		return organization.Snapshot{}, err
	}
	orgID, err := persistentid.New()
	if err != nil {
		return organization.Snapshot{}, err
	}

	ctx, cancel := context.WithTimeout(context.Background(), organizationWriteTimeout)
	defer cancel()
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return organization.Snapshot{}, fmt.Errorf("begin organization create: %w", err)
	}
	defer tx.Rollback()

	if _, err := tx.ExecContext(ctx,
		`INSERT INTO identities (id) VALUES ($1::uuid) ON CONFLICT (id) DO NOTHING`,
		identityID,
	); err != nil {
		return organization.Snapshot{}, fmt.Errorf("ensure organization owner identity: %w", err)
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO organizations (id, name, status) VALUES ($1::uuid, $2, 'ACTIVE')`,
		orgID, name,
	); err != nil {
		return organization.Snapshot{}, fmt.Errorf("create organization: %w", err)
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO organization_memberships (organization_id, identity_id, status)
		 VALUES ($1::uuid, $2::uuid, 'ACTIVE')`,
		orgID, identityID,
	); err != nil {
		return organization.Snapshot{}, fmt.Errorf("create organization owner membership: %w", err)
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO organization_ownerships (organization_id, identity_id, status)
		 VALUES ($1::uuid, $2::uuid, 'ACTIVE')`,
		orgID, identityID,
	); err != nil {
		return organization.Snapshot{}, fmt.Errorf("create organization ownership: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return organization.Snapshot{}, fmt.Errorf("commit organization create: %w", err)
	}
	return c.Organization(identityID, orgID)
}

func (c *Checker) Organizations(identityID string) ([]organization.Snapshot, error) {
	if c == nil || c.db == nil {
		return nil, errors.New("postgres checker is not initialized")
	}
	ctx, cancel := context.WithTimeout(context.Background(), organizationWriteTimeout)
	defer cancel()

	rows, err := c.db.QueryContext(ctx,
		`SELECT o.id::text
		   FROM organizations o
		   JOIN organization_memberships m
		     ON m.organization_id = o.id
		    AND m.identity_id = $1::uuid
		    AND m.status = 'ACTIVE'
		  ORDER BY o.created_at, o.id`,
		identityID,
	)
	if err != nil {
		return nil, fmt.Errorf("list organizations: %w", err)
	}
	defer rows.Close()

	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scan organization id: %w", err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate organizations: %w", err)
	}

	snapshots := make([]organization.Snapshot, 0, len(ids))
	for _, id := range ids {
		snapshot, err := c.Organization(identityID, id)
		if err != nil {
			return nil, err
		}
		snapshots = append(snapshots, snapshot)
	}
	return snapshots, nil
}

func (c *Checker) Organization(identityID, organizationID string) (organization.Snapshot, error) {
	if c == nil || c.db == nil {
		return organization.Snapshot{}, errors.New("postgres checker is not initialized")
	}
	ctx, cancel := context.WithTimeout(context.Background(), organizationWriteTimeout)
	defer cancel()
	tx, err := c.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return organization.Snapshot{}, fmt.Errorf("begin organization snapshot: %w", err)
	}
	defer tx.Rollback()

	var record organization.Snapshot
	if err := tx.QueryRowContext(ctx,
		`SELECT o.id::text, o.name, o.status
		   FROM organizations o
		   JOIN organization_memberships m
		     ON m.organization_id = o.id
		    AND m.identity_id = $1::uuid
		    AND m.status = 'ACTIVE'
		  WHERE o.id = $2::uuid`,
		identityID, organizationID,
	).Scan(&record.ID, &record.Name, &record.Status); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return organization.Snapshot{}, organization.ErrOrganizationNotFound
		}
		return organization.Snapshot{}, fmt.Errorf("read organization: %w", err)
	}

	rows, err := tx.QueryContext(ctx,
		`SELECT id::text, organization_id::text, name, direction_type, status
		   FROM organization_directions
		  WHERE organization_id = $1::uuid
		  ORDER BY created_at, id`,
		organizationID,
	)
	if err != nil {
		return organization.Snapshot{}, fmt.Errorf("read organization directions: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var direction organization.DirectionSnapshot
		if err := rows.Scan(
			&direction.ID,
			&direction.OrganizationID,
			&direction.Name,
			&direction.Type,
			&direction.Status,
		); err != nil {
			return organization.Snapshot{}, fmt.Errorf("scan organization direction: %w", err)
		}
		record.Directions = append(record.Directions, direction)
	}
	if err := rows.Err(); err != nil {
		return organization.Snapshot{}, fmt.Errorf("iterate organization directions: %w", err)
	}
	if record.Directions == nil {
		record.Directions = []organization.DirectionSnapshot{}
	}
	if err := tx.Commit(); err != nil {
		return organization.Snapshot{}, fmt.Errorf("commit organization snapshot: %w", err)
	}
	return record, nil
}

func (c *Checker) CreateOrganizationDirection(identityID, organizationID, name, directionType string) (organization.Snapshot, error) {
	if c == nil || c.db == nil {
		return organization.Snapshot{}, errors.New("postgres checker is not initialized")
	}
	name, directionType, err := organization.NormalizeDirection(name, directionType)
	if err != nil {
		return organization.Snapshot{}, err
	}
	directionID, err := persistentid.New()
	if err != nil {
		return organization.Snapshot{}, err
	}

	ctx, cancel := context.WithTimeout(context.Background(), organizationWriteTimeout)
	defer cancel()
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return organization.Snapshot{}, fmt.Errorf("begin organization direction create: %w", err)
	}
	defer tx.Rollback()

	owner, err := activeOrganizationOwner(ctx, tx, identityID, organizationID)
	if err != nil {
		return organization.Snapshot{}, err
	}
	if !owner {
		return organization.Snapshot{}, organization.ErrOwnerRequired
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO organization_directions (
			id, organization_id, name, status, direction_type
		 ) VALUES ($1::uuid, $2::uuid, $3, 'ACTIVE', $4)`,
		directionID, organizationID, name, directionType,
	); err != nil {
		return organization.Snapshot{}, fmt.Errorf("create organization direction: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return organization.Snapshot{}, fmt.Errorf("commit organization direction create: %w", err)
	}
	return c.Organization(identityID, organizationID)
}

func (c *Checker) ArchiveOrganizationDirection(identityID, organizationID, directionID string) (organization.Snapshot, error) {
	if c == nil || c.db == nil {
		return organization.Snapshot{}, errors.New("postgres checker is not initialized")
	}
	ctx, cancel := context.WithTimeout(context.Background(), organizationWriteTimeout)
	defer cancel()
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return organization.Snapshot{}, fmt.Errorf("begin organization direction archive: %w", err)
	}
	defer tx.Rollback()

	owner, err := activeOrganizationOwner(ctx, tx, identityID, organizationID)
	if err != nil {
		return organization.Snapshot{}, err
	}
	if !owner {
		return organization.Snapshot{}, organization.ErrOwnerRequired
	}
	if err := archiveOrganizationDirectionTx(ctx, tx, organizationID, directionID); err != nil {
		return organization.Snapshot{}, err
	}
	if err := tx.Commit(); err != nil {
		return organization.Snapshot{}, fmt.Errorf("commit organization direction archive: %w", err)
	}
	return c.Organization(identityID, organizationID)
}

func activeOrganizationOwner(ctx context.Context, tx *sql.Tx, identityID, organizationID string) (bool, error) {
	// Serialize owner writes with organization archival before reading authority.
	var status string
	if err := tx.QueryRowContext(ctx, `SELECT status FROM organizations WHERE id=$1::uuid FOR UPDATE`, organizationID).Scan(&status); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return false, nil
		}
		return false, err
	}
	if status != "ACTIVE" {
		return false, nil
	}
	var active bool
	if err := tx.QueryRowContext(ctx,
		`SELECT EXISTS (
			SELECT 1
			  FROM organization_ownerships ownership
			  JOIN organizations organization
			    ON organization.id = ownership.organization_id
			   AND organization.status = 'ACTIVE'
			 WHERE ownership.organization_id = $1::uuid
			   AND ownership.identity_id = $2::uuid
			   AND ownership.status = 'ACTIVE'
			   AND NOT apgic_account_restricted(ownership.identity_id)
			   AND NOT EXISTS(SELECT 1 FROM delete_account_requests d WHERE d.identity_id=ownership.identity_id AND d.state<>'REQUESTED')
		)`,
		organizationID, identityID,
	).Scan(&active); err != nil {
		return false, fmt.Errorf("read organization ownership: %w", err)
	}
	return active, nil
}

// archiveOrganizationDirectionTx is shared by the organization owner and platform administrator.
func archiveOrganizationDirectionTx(ctx context.Context, tx *sql.Tx, organizationID, directionID string) error {
	result, err := tx.ExecContext(ctx,
		`UPDATE organization_directions
		    SET status = 'ARCHIVED',
		        archived_at = COALESCE(archived_at, now())
		  WHERE id = $1::uuid
		    AND organization_id = $2::uuid`,
		directionID, organizationID,
	)
	if err != nil {
		return fmt.Errorf("archive organization direction: %w", err)
	}
	affected, _ := result.RowsAffected()
	if affected == 0 {
		return organization.ErrDirectionNotFound
	}
	return nil
}
