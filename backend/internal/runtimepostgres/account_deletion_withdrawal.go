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
	// Unconsumed reservations must not outlive either participant's withdrawal.
	// Consumed holds and paid bookings remain with the canonical booking owner.
	if _, err = tx.ExecContext(ctx, `UPDATE booking_holds h
	 SET state='RELEASED',updated_at=GREATEST(h.updated_at,now())
	 WHERE h.state='ACTIVE' AND (h.client_identity_id=$1::uuid OR EXISTS
	 (SELECT 1 FROM booking_slots s WHERE s.id=h.slot_id AND s.specialist_identity_id=$1::uuid))`, owner); err != nil {
		return fmt.Errorf("release deleting identity reservations: %w", err)
	}
	// Revoke delivery and paired login credentials immediately, even when
	// legal retention or outstanding obligations delay physical erasure.
	if _, err = tx.ExecContext(ctx, `UPDATE client_installations
	 SET state='REVOKED',push_endpoint=NULL,push_generation=push_generation+1,updated_at=now()
	 WHERE identity_id=$1::uuid AND (state<>'REVOKED' OR push_endpoint IS NOT NULL)`, owner); err != nil {
		return fmt.Errorf("withdraw deleting identity push credentials: %w", err)
	}
	if _, err = tx.ExecContext(ctx, `UPDATE account_paired_sessions SET revoked_at=now()
	 WHERE identity_id=$1::uuid AND revoked_at IS NULL`, owner); err != nil {
		return fmt.Errorf("withdraw deleting identity paired sessions: %w", err)
	}
	return nil
}
