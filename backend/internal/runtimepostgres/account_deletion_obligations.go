package runtimepostgres

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/persistentid"
)

// No financial outcome is fabricated. A reservation without an order can be
// cancelled; a reservation with an order must use the existing payment owner.
func cancelUnfundedDeletionBookingsTx(ctx context.Context, tx *sql.Tx, owner string) error {
	rows, err := tx.QueryContext(ctx, `SELECT b.id::text FROM bookings b
		JOIN booking_slots s ON s.id=b.slot_id
		WHERE (b.client_identity_id=$1::uuid OR s.specialist_identity_id=$1::uuid)
		AND b.state IN ('HELD','PENDING_PAYMENT')
		ORDER BY b.id FOR UPDATE OF b`, owner)
	if err != nil {
		return err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, id := range ids {
		var state string
		err = tx.QueryRowContext(ctx, `UPDATE bookings b SET
			state=CASE WHEN GREATEST(clock_timestamp(),b.updated_at)>=b.hold_expires_at
				THEN 'EXPIRED' ELSE 'CANCELLED' END,
			updated_at=GREATEST(clock_timestamp(),b.updated_at)
			WHERE b.id=$1::uuid AND b.state IN ('HELD','PENDING_PAYMENT')
			AND NOT EXISTS(SELECT 1 FROM orders o WHERE o.booking_id=b.id)
			RETURNING state`, id).Scan(&state)
		if err == sql.ErrNoRows {
			continue
		}
		if err != nil {
			return err
		}
		auditID, err := persistentid.New()
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO audit_records
			(id,actor_id,action,scope,resource_ref,new_state,reason,policy_version,correlation_id)
			VALUES($1::uuid,$2,'BOOKING_WITHDRAWAL','BOOKING',$3,jsonb_build_object('state',$4::text),
			'CONFIRMED_ACCOUNT_DELETION_NO_ORDER','deletion-booking-v1',$5)`,
			auditID, owner, "booking:"+id, state, "deletion-booking:"+auditID); err != nil {
			return fmt.Errorf("audit booking withdrawal: %w", err)
		}
	}
	return nil
}

// Recheck the existing financial sources rather than equating a terminal
// booking with a terminal payment. Completed service revenue is not refunded
// merely because a participant deletes an account.
func deletionObligationReasonTx(ctx context.Context, tx *sql.Tx, owner string) (string, error) {
	var reason string
	err := tx.QueryRowContext(ctx, `WITH owned_orders AS (
		SELECT o.id,b.state AS booking_state FROM orders o
		LEFT JOIN bookings b ON b.id=o.booking_id
		LEFT JOIN booking_slots s ON s.id=b.slot_id
		WHERE b.client_identity_id=$1::uuid OR s.specialist_identity_id=$1::uuid
			OR o.direct_buyer_identity_id=$1::uuid
	)
	SELECT CASE
	WHEN EXISTS(SELECT 1 FROM owned_orders o JOIN payment_attempts p ON p.order_id=o.id
		WHERE p.state IN ('CREATED','SENT','PENDING','AMBIGUOUS')) THEN 'PAYMENT_OUTCOME_PENDING'
	WHEN EXISTS(SELECT 1 FROM owned_orders o JOIN refund_requests r ON r.order_id=o.id
		WHERE r.state IN ('REQUESTED','SENT','PENDING','AMBIGUOUS')
		OR (r.state='SUCCEEDED' AND NOT EXISTS(SELECT 1 FROM refund_effects e WHERE e.refund_request_id=r.id)))
		THEN 'REFUND_EVIDENCE_PENDING'
	WHEN EXISTS(SELECT 1 FROM owned_orders o JOIN payment_attempts p ON p.order_id=o.id
		WHERE o.booking_state IN ('CANCELLED','EXPIRED') AND p.state='SUCCEEDED'
		-- Verified store subscriptions have their own external management
		-- lifecycle, not the consultation cancellation refund contract.
		AND NOT EXISTS(SELECT 1 FROM store_transaction_verifications v
			JOIN store_entitlements e ON e.verification_id=v.id AND e.identity_id=v.identity_id
			JOIN payment_routing_decisions route ON route.id=p.routing_decision_id
			WHERE v.order_id=o.id AND v.payment_attempt_id=p.id
			AND v.entitlement_kind='SUBSCRIPTION' AND e.kind='SUBSCRIPTION'
			AND route.selected_rail_code='STORE_BILLING')
		AND p.amount_minor > COALESCE((SELECT sum(r.amount_minor) FROM refund_requests r
			WHERE r.original_payment_attempt_id=p.id AND r.state='SUCCEEDED'
			AND EXISTS(SELECT 1 FROM refund_effects e WHERE e.refund_request_id=r.id)),0))
		THEN 'REFUND_EVIDENCE_PENDING'
	WHEN EXISTS(SELECT 1 FROM organization_memberships WHERE identity_id=$1::uuid AND status='ACTIVE')
		OR EXISTS(SELECT 1 FROM bookings b JOIN booking_slots s ON s.id=b.slot_id
			WHERE (b.client_identity_id=$1::uuid OR s.specialist_identity_id=$1::uuid)
			AND b.state IN ('HELD','PENDING_PAYMENT','CONFIRMED')) THEN 'ACTIVE_OBLIGATION_REVIEW'
	ELSE '' END`, owner).Scan(&reason)
	return reason, err
}
