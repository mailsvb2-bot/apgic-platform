package runtimepostgres

import (
	"context"
	"database/sql"
)

// deletionPersonalResidueTx is the single local and terminal erasure invariant.
// A receipt is not a substitute for re-reading current durable state.
func deletionPersonalResidueTx(ctx context.Context, tx *sql.Tx, owner string) (bool, error) {
	var residue bool
	err := tx.QueryRowContext(ctx, `SELECT
		EXISTS(SELECT 1 FROM specialist_profiles WHERE identity_id=$1::uuid)
		OR EXISTS(SELECT 1 FROM specialist_evidence_documents d JOIN specialist_evidence e ON e.id=d.evidence_id JOIN specialist_profiles p ON p.id=e.specialist_id WHERE p.identity_id=$1::uuid)
		OR EXISTS(SELECT 1 FROM organization_memberships WHERE identity_id=$1::uuid AND status='ACTIVE')
		OR EXISTS(SELECT 1 FROM organization_ownerships WHERE identity_id=$1::uuid AND status='ACTIVE')
		OR EXISTS(SELECT 1 FROM client_personal_preferences WHERE identity_id=$1::uuid)
		OR EXISTS(SELECT 1 FROM finance_operator_mfa_factors WHERE identity_id=$1::uuid)
		OR EXISTS(SELECT 1 FROM client_deletion_mfa_factors WHERE identity_id=$1::uuid)
		OR EXISTS(SELECT 1 FROM client_installations WHERE identity_id=$1::uuid
			AND (state<>'REVOKED' OR push_endpoint IS NOT NULL))
		OR EXISTS(SELECT 1 FROM client_waitlist WHERE identity_id=$1::uuid)
		OR EXISTS(SELECT 1 FROM help_intents WHERE identity_id=$1::uuid)
		OR EXISTS(SELECT 1 FROM account_email_credentials WHERE identity_id=$1::uuid)
		OR EXISTS(SELECT 1 FROM account_email_challenges WHERE identity_id=$1::uuid)
		OR EXISTS(SELECT 1 FROM account_device_pairings WHERE identity_id=$1::uuid)
		OR EXISTS(SELECT 1 FROM account_paired_sessions WHERE identity_id=$1::uuid AND revoked_at IS NULL)`, owner).Scan(&residue)
	return residue, err
}
