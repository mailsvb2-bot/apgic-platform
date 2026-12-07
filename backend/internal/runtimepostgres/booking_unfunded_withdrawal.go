package runtimepostgres

import (
	"context"
	"database/sql"
)

// cancelUnfundedBookingTx is the canonical no-order withdrawal transition.
// The caller owns authorization, booking row locking and the audit policy.
func cancelUnfundedBookingTx(ctx context.Context, tx *sql.Tx, bookingID string) (string, error) {
	var resulting string
	err := tx.QueryRowContext(ctx, `UPDATE bookings b SET
			state=CASE WHEN GREATEST(clock_timestamp(),b.updated_at)>=b.hold_expires_at THEN 'EXPIRED' ELSE 'CANCELLED' END,
			updated_at=GREATEST(clock_timestamp(),b.updated_at)
			WHERE b.id=$1::uuid AND b.state IN ('HELD','PENDING_PAYMENT')
			AND NOT EXISTS(SELECT 1 FROM orders o WHERE o.booking_id=b.id)
			RETURNING state`, bookingID).Scan(&resulting)
	return resulting, err
}
