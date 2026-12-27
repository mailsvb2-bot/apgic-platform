package runtimepostgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/commerce"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/connector"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/persistentid"
)

// Normalized, nonfinancial store observation. The source connector is
// separately configured; APGIC does not impersonate App Store/Play receipts.
type storeSubscriptionObservation struct {
	EntitlementID         string                           `json:"entitlement_id"`
	OriginalTransactionID string                           `json:"original_transaction_id"`
	ExternalTransactionID string                           `json:"external_transaction_id"`
	SubscriptionRef       string                           `json:"subscription_ref"`
	ProviderSequence      int64                            `json:"provider_sequence"`
	EventType             commerce.StoreLifecycleEventType `json:"event_type"`
	ProviderEvidenceRef   string                           `json:"provider_evidence_ref"`
	OccurredAt            time.Time                        `json:"occurred_at"`
}

func (c *Checker) ApplyStoreSubscriptionWebhook(ctx context.Context, envelope connector.WebhookEnvelope, keys connector.WebhookPublicKeyResolver, now time.Time) (commerce.StoreSubscriptionIngressResult, error) {
	if c == nil || c.db == nil || ctx == nil || now.IsZero() {
		return commerce.StoreSubscriptionIngressResult{}, connector.ErrInvalidWebhook
	}
	var fact storeSubscriptionObservation
	if err := connector.DecodeWebhookObject(envelope.Payload, &fact); err != nil {
		return commerce.StoreSubscriptionIngressResult{}, err
	}
	bounded := func(value string) bool {
		return len(value) <= 512 && strings.TrimSpace(value) != "" && value == strings.TrimSpace(value)
	}
	if !financeUUIDPattern.MatchString(envelope.ConnectorInstanceID) || !financeUUIDPattern.MatchString(fact.EntitlementID) ||
		envelope.StreamID != "store-subscription/"+fact.EntitlementID || !bounded(envelope.ExternalEventID) || envelope.Sequence == 0 || envelope.Sequence > uint64(1<<63-1) ||
		!bounded(fact.OriginalTransactionID) || !bounded(fact.ExternalTransactionID) || !bounded(fact.SubscriptionRef) || !bounded(fact.ProviderEvidenceRef) ||
		fact.ProviderSequence <= 0 || fact.OccurredAt.IsZero() || !fact.OccurredAt.Equal(envelope.OccurredAt) || fact.OccurredAt.After(now.Add(time.Minute)) {
		return commerce.StoreSubscriptionIngressResult{}, connector.ErrInvalidWebhook
	}
	switch fact.EventType {
	case commerce.StoreEventGraceStarted, commerce.StoreEventHoldStarted, commerce.StoreEventExpired, commerce.StoreEventRevocation:
	default:
		return commerce.StoreSubscriptionIngressResult{}, connector.ErrInvalidWebhook
	}
	request, cancel := context.WithTimeout(ctx, financeTimeout)
	defer cancel()
	var result commerce.StoreSubscriptionIngressResult
	delivery, err := c.processConnectorWebhook(request, envelope, keys, func(ctx context.Context, tx *sql.Tx, _ json.RawMessage) error {
		// Match the existing lifecycle owner's advisory-lock then entitlement
		// row-lock ordering, including writers outside this connector ingress.
		if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('store-lifecycle/'||$1::uuid::text||'/'||$2,0))`, envelope.ConnectorInstanceID, fact.SubscriptionRef); err != nil {
			return err
		}
		var owner string
		err := tx.QueryRowContext(ctx, `SELECT t.identity_id::text FROM store_entitlements t
 JOIN store_transaction_verifications v ON v.id=t.verification_id AND v.identity_id=t.identity_id AND v.product_ref=t.product_ref AND v.entitlement_kind=t.kind
 JOIN orders o ON o.id=v.order_id
 JOIN payment_attempts pa ON pa.id=v.payment_attempt_id AND pa.order_id=o.id AND pa.state='SUCCEEDED'
 JOIN payment_routing_decisions r ON r.id=pa.routing_decision_id AND r.selected_rail_code='STORE_BILLING' AND r.selected_method_code IN ('APPLE_IAP','GOOGLE_PLAY_BILLING')
 JOIN payment_provider_config_versions cfg ON cfg.id=r.provider_config_id AND cfg.provider_instance_id=v.provider_instance_id AND cfg.status='ACTIVE'
 JOIN connector_instances ci ON ci.id=cfg.provider_instance_id AND ci.capability_class='PAYMENT_PROVIDER' AND ci.status='ACTIVE'
 JOIN payment_effects pe ON pe.id=v.payment_effect_id AND pe.attempt_id=pa.id AND pe.effect_kind='CAPTURED' AND pe.ledger_entry_id=v.ledger_entry_id
 JOIN payment_webhook_receipts w ON w.id=pe.receipt_id AND w.provider_instance_id=ci.id AND w.signature_verified
 WHERE t.id=$1::uuid AND t.kind='SUBSCRIPTION' AND v.provider_instance_id=$2::uuid AND v.external_transaction_id=$3
 AND v.verified_at<=$4 AND cardinality(cfg.certification_evidence_refs)>0
 AND apgic_store_subscription_access_status(t.id) NOT IN ('UNVERIFIED','REVIEW_REQUIRED')
 AND NOT EXISTS(SELECT 1 FROM store_subscription_projections p WHERE p.entitlement_id=t.id AND (p.subscription_ref<>$5 OR p.provider_instance_id<>v.provider_instance_id))
 FOR UPDATE OF t`, fact.EntitlementID, envelope.ConnectorInstanceID, fact.OriginalTransactionID, fact.OccurredAt, fact.SubscriptionRef).Scan(&owner)
		if err != nil {
			return commerce.ErrInvalidStoreLifecycleEvent
		}
		eventID, err := persistentid.New()
		if err != nil {
			return err
		}
		effectID, err := persistentid.New()
		if err != nil {
			return err
		}
		var applied bool
		var reason string
		if err = tx.QueryRowContext(ctx, `SELECT applied,reason_code FROM apgic_apply_store_lifecycle_event(
 $1::uuid,$2::uuid,$3::uuid,$4,$5,$6,$7::uuid,$8::uuid,$9,$10,NULL,NULL,$11,NULL,$12)`,
			eventID, effectID, envelope.ConnectorInstanceID, envelope.ExternalEventID, fact.ExternalTransactionID, fact.SubscriptionRef, owner, fact.EntitlementID, fact.ProviderSequence, fact.EventType, fact.ProviderEvidenceRef, fact.OccurredAt).Scan(&applied, &reason); err != nil {
			return err
		}
		// A stale upstream observation is acknowledged only as a signed receipt;
		// no projection, financial entry, or notice is manufactured.
		if !applied {
			if reason == "STORE_EVENT_STALE" {
				result.ReasonCode = reason
				return nil
			}
			return commerce.ErrInvalidStoreLifecycleEvent
		}
		result.LifecycleApplied = true
		result.ReasonCode = reason
		return nil
	}, true)
	if err != nil {
		return commerce.StoreSubscriptionIngressResult{}, err
	}
	result.DeliveryDecision = string(delivery)
	if delivery == connector.DeliveryDuplicate {
		result.ReasonCode = "STORE_EVENT_DUPLICATE"
	}
	return result, nil
}
