package runtimepostgres

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/commerce"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/payments"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/persistentid"
)

// Both receipt readback and erasure use the verified payment route, never
// the current device platform or a client-supplied external URL.
const deletionSubscriptionQuery = `SELECT e.id::text, r.selected_method_code
	FROM store_entitlements e
	JOIN store_transaction_verifications v ON v.id=e.verification_id
	JOIN payment_attempts p ON p.id=v.payment_attempt_id
	JOIN payment_routing_decisions r ON r.id=p.routing_decision_id
	WHERE e.identity_id=$1::uuid AND e.kind='SUBSCRIPTION'
	AND (e.state='ACTIVE' OR EXISTS (
		SELECT 1 FROM store_subscription_exit_actions a
		WHERE a.entitlement_id=e.id AND a.delete_request_id=$2::uuid
		AND a.action='MANAGE_EXTERNALLY'))
	ORDER BY e.id`

type subscriptionExitReader interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func readDeletionSubscriptionExits(ctx context.Context, db subscriptionExitReader, owner, request string) ([]commerce.SubscriptionExitInstruction, error) {
	rows, err := db.QueryContext(ctx, deletionSubscriptionQuery, owner, request)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]commerce.SubscriptionExitInstruction, 0)
	for rows.Next() {
		var entitlement string
		var method payments.MethodCode
		if err := rows.Scan(&entitlement, &method); err != nil {
			return nil, err
		}
		result = append(result, commerce.SubscriptionExit(entitlement, method))
	}
	return result, rows.Err()
}

// Preserve append-only exit evidence. Unknown routes are never represented
// as cancellation or assigned a fabricated management target.
func persistDeletionSubscriptionExits(ctx context.Context, tx *sql.Tx, owner, request string) (bool, error) {
	items, err := readDeletionSubscriptionExits(ctx, tx, owner, request)
	if err != nil {
		return false, err
	}
	configured := true
	for _, item := range items {
		if item.Action != "MANAGE_EXTERNALLY" {
			configured = false
			continue
		}
		id, err := persistentid.New()
		if err != nil {
			return false, err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO store_subscription_exit_actions
			(id,delete_request_id,entitlement_id,action,management_target,
			 billing_cancelled_by_apgic,reason_code,created_at)
			VALUES($1::uuid,$2::uuid,$3::uuid,$4,$5,false,$6,now())
			ON CONFLICT(delete_request_id,entitlement_id) DO NOTHING`,
			id, request, item.EntitlementID, item.Action, item.ManagementTarget, item.ReasonCode)
		if err != nil {
			return false, fmt.Errorf("persist subscription exit: %w", err)
		}
		var matches bool
		err = tx.QueryRowContext(ctx, `SELECT EXISTS(
			SELECT 1 FROM store_subscription_exit_actions
			WHERE delete_request_id=$1::uuid AND entitlement_id=$2::uuid
			AND action=$3 AND management_target=$4
			AND billing_cancelled_by_apgic=false AND reason_code=$5)`,
			request, item.EntitlementID, item.Action, item.ManagementTarget, item.ReasonCode).Scan(&matches)
		if err != nil {
			return false, fmt.Errorf("verify subscription exit: %w", err)
		}
		if !matches {
			configured = false
		}
	}
	return configured, nil
}
