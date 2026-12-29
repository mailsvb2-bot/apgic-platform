package runtimepostgres

import (
	"context"
	"database/sql"
	"errors"
)

// One live-organizer predicate for private reads, room admission, and
// mutations. Parameters are fixed SQL expressions supplied by each query,
// never caller input. Public event visibility remains a separate policy.
func liveOrganizerPredicate(org, actor string) string {
	return `EXISTS(SELECT 1 FROM organization_ownerships owner
 JOIN organization_memberships member ON member.organization_id=owner.organization_id AND member.identity_id=owner.identity_id AND member.status='ACTIVE'
 JOIN organizations organization ON organization.id=owner.organization_id AND organization.status='ACTIVE'
 WHERE owner.organization_id=` + org + ` AND owner.identity_id=` + actor + ` AND owner.status='ACTIVE'
 AND NOT apgic_account_restricted(owner.identity_id)
 AND NOT EXISTS(SELECT 1 FROM delete_account_requests d WHERE d.identity_id=owner.identity_id AND d.state<>'REQUESTED'))`
}

// Existing organization write lock plus the identity restriction lock. The
// active membership is checked while both are held, before local mutations.
func activeLiveOrganizer(ctx context.Context, tx *sql.Tx, actor, org string) (bool, error) {
	var identity string
	err := tx.QueryRowContext(ctx, `SELECT id::text FROM identities WHERE id=$1::uuid FOR SHARE`, actor).Scan(&identity)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	allowed, err := activeOrganizationOwner(ctx, tx, actor, org)
	if err != nil || !allowed {
		return allowed, err
	}
	err = tx.QueryRowContext(ctx, `SELECT `+liveOrganizerPredicate("$1::uuid", "$2::uuid"), org, actor).Scan(&allowed)
	return allowed, err
}
