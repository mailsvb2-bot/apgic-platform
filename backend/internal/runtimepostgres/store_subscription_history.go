package runtimepostgres

import (
	"context"
	"database/sql"
	"encoding/json"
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

// The exact signed, applied nonfinancial observation projection is shared by
// the bounded preview, paginated owner timeline and finance diagnosis.
const storeSubscriptionObservationColumns = `ev.id AS event_id,ev.occurred_at,ev.provider_sequence,
 CASE ev.event_type WHEN 'GRACE_STARTED' THEN 'GRACE' WHEN 'HOLD_STARTED' THEN 'HOLD' WHEN 'EXPIRED' THEN 'EXPIRED' ELSE 'REVOKED' END AS state_after,
 (p.last_event_id=ev.id AND apgic_store_subscription_access_status(e.id)=CASE ev.event_type WHEN 'GRACE_STARTED' THEN 'GRACE' WHEN 'HOLD_STARTED' THEN 'HOLD' WHEN 'EXPIRED' THEN 'EXPIRED' ELSE 'REVOKED' END) AS is_current
`
const storeSubscriptionObservationJoins = ` FROM store_subscription_projections p
 JOIN store_subscription_lifecycle_events ev ON ev.entitlement_id=p.entitlement_id AND ev.identity_id=p.identity_id AND ev.provider_instance_id=p.provider_instance_id AND ev.subscription_ref=p.subscription_ref
 JOIN store_lifecycle_effects effect ON effect.lifecycle_event_id=ev.id AND effect.applied_at=ev.occurred_at AND effect.ledger_effect='NONE' AND effect.ledger_entry_id IS NULL
 JOIN notification_intents n ON n.store_lifecycle_event_id=ev.id AND n.recipient_identity_id=e.identity_id
  AND n.idempotency_key='store-subscription-notice:'||ev.id::text AND n.channel_preferences='{"PUSH":false,"EMAIL":false,"SMS":false}'::jsonb
  AND n.purpose=CASE ev.event_type WHEN 'GRACE_STARTED' THEN 'STORE_SUBSCRIPTION_GRACE' WHEN 'HOLD_STARTED' THEN 'STORE_SUBSCRIPTION_HOLD' WHEN 'EXPIRED' THEN 'STORE_SUBSCRIPTION_EXPIRED' ELSE 'STORE_SUBSCRIPTION_REVOKED' END
 JOIN connector_delivery_receipts receipt ON receipt.connector_instance_id=ev.provider_instance_id AND receipt.external_event_id=ev.provider_event_id
  AND receipt.stream_id='store-subscription/'||e.id::text AND receipt.state='APPLIED'
  AND receipt.payload->>'entitlement_id'=e.id::text AND receipt.payload->>'original_transaction_id'=v.external_transaction_id
  AND receipt.payload->>'external_transaction_id'=ev.external_transaction_id AND receipt.payload->>'subscription_ref'=ev.subscription_ref
  AND receipt.payload->>'provider_sequence'=ev.provider_sequence::text AND receipt.payload->>'event_type'=ev.event_type
  AND receipt.payload->>'provider_evidence_ref'=ev.provider_evidence_ref
 WHERE p.entitlement_id=e.id AND p.identity_id=e.identity_id AND p.provider_instance_id=v.provider_instance_id
  AND (SELECT count(*) FROM store_subscription_projections one_p WHERE one_p.entitlement_id=e.id)=1
  AND ev.event_type IN ('GRACE_STARTED','HOLD_STARTED','EXPIRED','REVOCATION')
  AND ev.amount_minor IS NULL AND ev.currency IS NULL AND ev.ledger_entry_id IS NULL
  AND effect.entitlement_effect=CASE ev.event_type WHEN 'EXPIRED' THEN 'EXPIRE' WHEN 'REVOCATION' THEN 'REVOKE' ELSE 'KEEP' END
  AND ev.provider_sequence<=p.last_provider_sequence
`

func readStoreSubscriptionHistoryTx(ctx context.Context, tx *sql.Tx, owner, after string, limit int) (commerce.StoreSubscriptionHistory, error) {
	out := commerce.StoreSubscriptionHistory{IdentityID: owner, Scope: "EXTERNAL_STORE_SUBSCRIPTIONS", Items: []commerce.StoreSubscriptionItem{}}
	if err := requireStoreSubscriptionOwner(ctx, tx, owner); err != nil {
		return out, err
	}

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
 v.verified_at,r.selected_method_code,observed.updated_at,notice.purpose,notice.created_at,history.items
 FROM store_entitlements e JOIN store_transaction_verifications v ON v.id=e.verification_id
 AND v.identity_id=e.identity_id AND v.product_ref=e.product_ref AND v.entitlement_kind=e.kind
 JOIN payment_attempts pa ON pa.id=v.payment_attempt_id
 JOIN payment_routing_decisions r ON r.id=pa.routing_decision_id
 LEFT JOIN LATERAL(SELECT max(p.updated_at) AS updated_at FROM store_subscription_projections p WHERE p.entitlement_id=e.id) observed ON true
 LEFT JOIN LATERAL(SELECT n.purpose,n.created_at FROM store_subscription_projections p JOIN notification_intents n ON n.store_lifecycle_event_id=p.last_event_id AND n.recipient_identity_id=e.identity_id
 WHERE p.entitlement_id=e.id AND (SELECT count(*) FROM store_subscription_projections check_p WHERE check_p.entitlement_id=e.id)=1 AND n.channel_preferences='{"PUSH":false,"EMAIL":false,"SMS":false}'::jsonb) notice ON true
 LEFT JOIN LATERAL (
 SELECT COALESCE(jsonb_agg(jsonb_build_object('event_id',h.event_id,'occurred_at',h.occurred_at,'state_after',h.state_after,'current',h.is_current) ORDER BY h.provider_sequence DESC),'[]'::jsonb) AS items
 FROM (
 SELECT `+storeSubscriptionObservationColumns+storeSubscriptionObservationJoins+` ORDER BY ev.provider_sequence DESC LIMIT 11
 ) h
 ) history ON true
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
		var historyJSON []byte
		if err = rows.Scan(&item.EntitlementID, &item.ProductRef, &item.AccessState, &item.PurchaseRecordedAt, &method, &observed, &noticePurpose, &noticeAt, &historyJSON); err != nil {
			return out, err
		}
		if item.AccessState == "UNVERIFIED" || item.AccessState == "REVIEW_REQUIRED" {
			item.Management = commerce.SubscriptionExit(item.EntitlementID, "")
		} else {
			item.Management = commerce.SubscriptionExit(item.EntitlementID, method)
			if item.Management.Action == "MANAGE_EXTERNALLY" {
				item.Management.ReasonCode = "EXTERNAL_STORE_MANAGEMENT_AVAILABLE"
			}
			history := commerce.StoreSubscriptionObservationHistory{Items: []commerce.StoreSubscriptionObservationItem{}}
			if err = json.Unmarshal(historyJSON, &history.Items); err != nil {
				return out, err
			}
			if len(history.Items) > 10 {
				history.Truncated = true
				history.Items = history.Items[:10]
			}
			item.ObservationHistory = &history
			if observed.Valid {
				item.ProviderObservedAt = &observed.Time
			}
		}
		if noticePurpose.Valid && noticeAt.Valid && ((item.AccessState == "GRACE" && noticePurpose.String == "STORE_SUBSCRIPTION_GRACE") || (item.AccessState == "HOLD" && noticePurpose.String == "STORE_SUBSCRIPTION_HOLD") || (item.AccessState == "EXPIRED" && noticePurpose.String == "STORE_SUBSCRIPTION_EXPIRED") || (item.AccessState == "REVOKED" && noticePurpose.String == "STORE_SUBSCRIPTION_REVOKED")) {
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
