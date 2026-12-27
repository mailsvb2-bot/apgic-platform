package finance

import (
	"errors"
	"time"
)

const StoreSubscriptionReadbackAction = "finance.store_subscription.readback"

var ErrStoreSubscriptionNotFound = errors.New("store subscription not found")

// This is an exact local support diagnosis, not a store billing instruction.
type StoreSubscriptionReadback struct {
	OperatorIdentityID            string     `json:"operator_identity_id"`
	EntitlementID                 string     `json:"entitlement_id"`
	OriginalOrderID               string     `json:"original_order_id"`
	StoreMethod                   string     `json:"store_method"`
	ObservedAt                    time.Time  `json:"observed_at"`
	OriginalCaptureProof          string     `json:"original_capture_proof"`
	OriginalCapturedMinor         *int64     `json:"original_captured_minor,omitempty"`
	OriginalCurrency              *string    `json:"original_currency,omitempty"`
	OriginalVerifiedAt            *time.Time `json:"original_verified_at,omitempty"`
	EffectiveAccessState          string     `json:"effective_access_state"`
	SubjectRestricted             bool       `json:"subject_restricted"`
	LatestEvidence                string     `json:"latest_evidence"`
	LatestEventType               *string    `json:"latest_event_type,omitempty"`
	LatestEventAt                 *time.Time `json:"latest_event_at,omitempty"`
	LastDomainSequence            *string    `json:"last_domain_sequence,omitempty"`
	LastTransportSequence         string     `json:"last_transport_sequence"`
	NextExpectedTransportSequence string     `json:"next_expected_transport_sequence"`
	SignedAppliedObservations     int        `json:"signed_applied_observations"`
	SignedStaleObservations       int        `json:"signed_stale_observations"`
	DeferredReceipts              int        `json:"deferred_receipts"`
	RenewalEvidence               string     `json:"renewal_evidence"`
	PeriodEndKnown                bool       `json:"period_end_known"`
}
