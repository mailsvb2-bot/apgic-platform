package runtimepostgres

import (
	"context"
	"database/sql"
	"errors"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/commerce"
)

func requireStoreSubscriptionOwner(ctx context.Context, tx *sql.Tx, owner string) error {
	var allowed bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM identities i WHERE id=$1::uuid AND NOT apgic_account_restricted(i.id)
 AND NOT EXISTS(SELECT 1 FROM delete_account_requests d WHERE d.identity_id=i.id AND d.state<>'REQUESTED'))`, owner).Scan(&allowed)
	if err != nil {
		return err
	}
	if !allowed {
		return commerce.ErrSubscriptionHistoryForbidden
	}
	return nil
}

const storeSubscriptionOwnerJoins = ` FROM store_entitlements e JOIN store_transaction_verifications v ON v.id=e.verification_id AND v.identity_id=e.identity_id AND v.product_ref=e.product_ref AND v.entitlement_kind=e.kind
 WHERE e.identity_id=$1::uuid AND e.id=$2::uuid AND e.kind='SUBSCRIPTION'`

func (c *Checker) ReadStoreSubscriptionObservationPage(ctx context.Context, owner, entitlement, after string, limit int) (commerce.StoreSubscriptionObservationPage, error) {
	out := commerce.StoreSubscriptionObservationPage{IdentityID: owner, EntitlementID: entitlement, Items: []commerce.StoreSubscriptionObservationItem{}}
	if c == nil || c.db == nil || ctx == nil || !financeUUIDPattern.MatchString(owner) || !financeUUIDPattern.MatchString(entitlement) || (after != "" && !financeUUIDPattern.MatchString(after)) || limit < 1 || limit > 50 {
		return out, commerce.ErrSubscriptionHistoryInvalid
	}
	ctx, cancel := context.WithTimeout(ctx, financeTimeout)
	defer cancel()
	tx, err := c.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	if err = requireStoreSubscriptionOwner(ctx, tx, owner); err != nil {
		return out, err
	}
	err = tx.QueryRowContext(ctx, `SELECT transaction_timestamp(),apgic_store_subscription_access_status(e.id)`+storeSubscriptionOwnerJoins, owner, entitlement).Scan(&out.ObservedAt, &out.AccessState)
	if errors.Is(err, sql.ErrNoRows) {
		return out, commerce.ErrSubscriptionHistoryCursor
	}
	if err != nil {
		return out, err
	}
	if out.AccessState == "UNVERIFIED" || out.AccessState == "REVIEW_REQUIRED" {
		return out, commerce.ErrSubscriptionHistoryForbidden
	}
	// Cursors are resolved inside the same canonical signed observation set,
	// so neither untrusted provider IDs nor stale/unapplied events can page it.
	const eligible = `WITH eligible AS (SELECT h.event_id,h.occurred_at,h.provider_sequence,h.state_after,h.is_current
 FROM store_entitlements e JOIN store_transaction_verifications v ON v.id=e.verification_id AND v.identity_id=e.identity_id AND v.product_ref=e.product_ref AND v.entitlement_kind=e.kind
 CROSS JOIN LATERAL(SELECT ` + storeSubscriptionObservationColumns + storeSubscriptionObservationJoins + `) h
 WHERE e.identity_id=$1::uuid AND e.id=$2::uuid AND e.kind='SUBSCRIPTION') `
	if after != "" {
		var exists bool
		err = tx.QueryRowContext(ctx, eligible+`SELECT EXISTS(SELECT 1 FROM eligible WHERE event_id=$3::uuid)`, owner, entitlement, after).Scan(&exists)
		if err != nil {
			return out, err
		}
		if !exists {
			return out, commerce.ErrSubscriptionHistoryCursor
		}
	}
	rows, err := tx.QueryContext(ctx, eligible+`SELECT event_id::text,occurred_at,state_after,is_current FROM eligible
 WHERE (NULLIF($3,'') IS NULL OR provider_sequence<(SELECT provider_sequence FROM eligible WHERE event_id=NULLIF($3,'')::uuid))
 ORDER BY provider_sequence DESC LIMIT $4`, owner, entitlement, after, limit+1)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var item commerce.StoreSubscriptionObservationItem
		if err = rows.Scan(&item.EventID, &item.OccurredAt, &item.StateAfter, &item.Current); err != nil {
			return out, err
		}
		out.Items = append(out.Items, item)
	}
	if err = rows.Err(); err != nil {
		return out, err
	}
	rows.Close()
	if len(out.Items) > limit {
		out.NextCursor = out.Items[limit-1].EventID
		out.Items = out.Items[:limit]
	}
	if err = tx.Commit(); err != nil {
		return out, err
	}
	return out, nil
}
