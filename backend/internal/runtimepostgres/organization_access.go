package runtimepostgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/audit"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/authz"
)

func (c *Checker) ActiveOrganizationMembership(identityID, organizationID string) (bool, error) {
	if c == nil || c.db == nil {
		return false, errors.New("postgres checker is not initialized")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	var active bool
	if err := c.db.QueryRowContext(ctx,
		`SELECT EXISTS (
			SELECT 1
			  FROM organization_memberships
			 WHERE identity_id = $1::uuid
			   AND organization_id = $2::uuid
			   AND status = 'ACTIVE'
		)`,
		identityID, organizationID,
	).Scan(&active); err != nil {
		return false, fmt.Errorf("read organization membership: %w", err)
	}
	return active, nil
}

func (c *Checker) OrganizationPrivateName(organizationID string) (string, bool, error) {
	if c == nil || c.db == nil {
		return "", false, errors.New("postgres checker is not initialized")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	var name string
	if err := c.db.QueryRowContext(ctx,
		`SELECT name
		   FROM organizations
		  WHERE id = $1::uuid
		    AND status = 'ACTIVE'`,
		organizationID,
	).Scan(&name); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", false, nil
		}
		return "", false, fmt.Errorf("read private organization profile: %w", err)
	}
	return name, true, nil
}

// organizationProfileAudit uses the same canonical audit writer inside the
// authorization transaction instead of opening a second database transaction.
type organizationProfileAudit struct {
	ctx context.Context
	tx  *sql.Tx
}

func (a organizationProfileAudit) Append(record audit.Record) error {
	return appendAuditRecord(a.ctx, a.tx, record)
}

// AuthorizeOrganizationProfile serializes the authorization decision, audit
// evidence and private read with membership revocation. No private name is
// returned before the transaction commits.
func (c *Checker) AuthorizeOrganizationProfile(ctx context.Context, input authz.Input) (authz.Result, string, bool, error) {
	if c == nil || c.db == nil {
		return authz.Result{}, "", false, errors.New("postgres checker is not initialized")
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return authz.Result{}, "", false, err
	}
	defer tx.Rollback()
	var member int
	err = tx.QueryRowContext(ctx, `SELECT 1 FROM organization_memberships
		WHERE identity_id=$1::uuid AND organization_id=$2::uuid AND status='ACTIVE'
		FOR SHARE`, input.Principal.ID, input.Principal.TenantID).Scan(&member)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return authz.Result{}, "", false, err
	}
	input.TenantContextDenied = errors.Is(err, sql.ErrNoRows)
	result, err := (authz.Evaluator{
		PolicyVersion: "authz-policy-v1",
		Appender:      organizationProfileAudit{ctx: ctx, tx: tx},
	}).Authorize(input)
	if err != nil {
		return result, "", false, err
	}
	var name string
	var found bool
	if result.Decision == authz.Allow {
		err = tx.QueryRowContext(ctx, `SELECT name FROM organizations WHERE id=$1::uuid AND status='ACTIVE' FOR SHARE`,
			input.Resource.TenantID).Scan(&name)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return result, "", false, err
		}
		found = err == nil
	}
	if err = tx.Commit(); err != nil {
		return result, "", false, err
	}
	return result, name, found, nil
}
