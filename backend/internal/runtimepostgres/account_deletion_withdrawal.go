package runtimepostgres

import (
	"context"
	"database/sql"
	"fmt"
)

// withdrawDeletingIdentityTx removes discoverability and new specialist supply,
// but never fabricates erasure or destroys historical financial evidence.
func withdrawDeletingIdentityTx(ctx context.Context, tx *sql.Tx, owner string) error {
	rows, err := tx.QueryContext(ctx, `SELECT id::text FROM specialist_bookable_offers
 WHERE specialist_identity_id=$1::uuid ORDER BY id FOR UPDATE`, owner)
	if err != nil {
		return err
	}
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	// The canonical profile trigger suspends all current publications.
	if _, err = tx.ExecContext(ctx, `UPDATE specialist_profiles
 SET profile_complete=false,review_state='REJECTED',updated_at=now()
 WHERE identity_id=$1::uuid AND (profile_complete OR review_state<>'REJECTED')`, owner); err != nil {
		return fmt.Errorf("withdraw deleting specialist profile: %w", err)
	}
	if _, err = tx.ExecContext(ctx, `UPDATE specialist_bookable_offers
 SET state='PAUSED',paused_at=now() WHERE specialist_identity_id=$1::uuid AND state='ACTIVE'`, owner); err != nil {
		return fmt.Errorf("withdraw deleting specialist supply: %w", err)
	}
	return nil
}
