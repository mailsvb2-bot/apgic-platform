package runtimepostgres

import (
	"context"
	"database/sql"
	"errors"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/commerce"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/payments"
)

// The original verified store route is the only source of billing
// management links. The effective access status comes from the same
// canonical owner's function used for learning access, not device platform.
func (c *Checker) ReadStoreSubscriptionHistory(ctx context.Context, owner, after string, limit int) (commerce.StoreSubscriptionHistory, error) {
	if ctx == nil || !financeUUIDPattern.MatchString(owner) || limit < 1 || limit > 50 || (after != "" && !financeUUIDPattern.MatchString(after)) {
		return commerce.StoreSubscriptionHistory{}, commerce.ErrSubscriptionHistoryInvalid
	}
	if c == nil || c.db == nil {
		return commerce.StoreSubscriptionHistory{}, errors.New("postgres checker unavailable")
	}
	request, cancel := context.WithTimeout(ctx, financeTimeout)
	defer cancel()
	tx, err := c.db.BeginTx(request, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return commerce.StoreSubscriptionHistory{}, err
	}
	defer tx.Rollback()
	result, err := readStoreSubscriptionHistoryTx(request, tx, owner, after, limit)
	if err != nil {
		return commerce.StoreSubscriptionHistory{}, err
	}
	if err = tx.Commit(); err != nil {
		return commerce.StoreSubscriptionHistory{}, err
	}
	return result, nil
}

func readStoreSubscriptionHistoryTx(ctx context.Context, tx *sql.Tx, owner, after string, limit int) (commerce.StoreSubscriptionHistory, error) {
	out := commerce.StoreSubscriptionHistory{IdentityID: owner, Scope: "EXTERNAL_STORE_SUBSCRIPTIONS", Items: []commerce.StoreSubscriptionItem{}}
	if after != "" {
		var exists bool
		err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM store_entitlements e JOIN store_transaction_verifications v ON v.id=e.verification_id
  AND v.identity_id=e.identity_id AND v.entitlement_kind='SUBSCRIPTION' AND v.product_ref=e.product_ref
  WHERE e.id=$1::uuid AND e.identity_id=$2::uuid AND e.kind='SUBSCRIPTION')`, after, owner).Scan(&exists)
		if err != nil {
			return out, err
		}
		if !exists {
			return out, commerce.ErrSubscriptionHistoryCursor
		}
	}
	if err := tx.QueryRowContext(ctx, "SELECT transaction_timestamp()").Scan(&out.ObservedAt); err != nil {
		return out, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT e.id::text,e.product_ref,apgic_store_subscription_access_status(e.id),
 v.verified_at,r.selected_method_code,observed.updated_at,notice.purpose,notice.created_at
 FROM store_entitlements e JOIN store_transaction_verifications v ON v.id=e.verification_id
 AND v.identity_id=e.identity_id AND v.product_ref=e.product_ref AND v.entitlement_kind=e.kind
 JOIN payment_attempts pa ON pa.id=v.payment_attempt_id
 JOIN payment_routing_decisions r ON r.id=pa.routing_decision_id
 LEFT JOIN LATERAL(SELECT max(p.updated_at) AS updated_at FROM store_subscription_projections p WHERE p.entitlement_id=e.id) observed ON true
 LEFT JOIN LATERAL(SELECT n.purpose,n.created_at FROM store_subscription_projections p JOIN notification_intents n ON n.store_lifecycle_event_id=p.last_event_id AND n.recipient_identity_id=e.identity_id
 WHERE p.entitlement_id=e.id AND (SELECT count(*) FROM store_subscription_projections check_p WHERE check_p.entitlement_id=e.id)=1 AND n.channel_preferences='{"PUSH":false,"EMAIL":false,"SMS":false}'::jsonb) notice ON true
 WHERE e.identity_id=$1::uuid AND e.kind='SUBSCRIPTION' AND (NULLIF($2,'') IS NULL OR e.id>NULLIF($2,'')::uuid)
 ORDER BY e.id LIMIT $3`, owner, after, limit+1)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var item commerce.StoreSubscriptionItem
		var method payments.MethodCode
		var observed sql.NullTime
		var noticeAt sql.NullTime
		var noticePurpose sql.NullString
		if err = rows.Scan(&item.EntitlementID, &item.ProductRef, &item.AccessState, &item.PurchaseRecordedAt, &method, &observed, &noticePurpose, &noticeAt); err != nil {
			return out, err
		}
		if item.AccessState == "UNVERIFIED" || item.AccessState == "REVIEW_REQUIRED" {
			item.Management = commerce.SubscriptionExit(item.EntitlementID, "")
		} else {
			item.Management = commerce.SubscriptionExit(item.EntitlementID, method)
			if item.Management.Action == "MANAGE_EXTERNALLY" {
				item.Management.ReasonCode = "EXTERNAL_STORE_MANAGEMENT_AVAILABLE"
			}
			if observed.Valid {
				item.ProviderObservedAt = &observed.Time
			}
		}
		if noticePurpose.Valid && noticeAt.Valid && ((item.AccessState == "GRACE" && noticePurpose.String == "STORE_SUBSCRIPTION_GRACE") || (item.AccessState == "HOLD" && noticePurpose.String == "STORE_SUBSCRIPTION_HOLD") || (item.AccessState == "EXPIRED" && noticePurpose.String == "STORE_SUBSCRIPTION_EXPIRED")) {
			item.LifecycleNotice = &commerce.StoreSubscriptionNotice{Purpose: noticePurpose.String, CreatedAt: noticeAt.Time, State: "TRANSPORT_NOT_CONFIGURED"}
		}
		item.AccessAllowed = item.AccessState == "INITIAL_PURCHASE" || item.AccessState == "ACTIVE" || item.AccessState == "GRACE"
		// No authoritative expiry field exists in the current provider facts. Never
		// infer the next charge or expiry from purchase date, interval or sequence.
		item.PeriodEndKnown = false
		out.Items = append(out.Items, item)
	}
	if err = rows.Err(); err != nil {
		return out, err
	}
	if len(out.Items) > limit {
		out.NextCursor = out.Items[limit-1].EntitlementID
		out.Items = out.Items[:limit]
	}
	return out, nil
}
