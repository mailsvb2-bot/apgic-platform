package commerce

import (
	"errors"
	"time"
)

// StoreSubscriptionHistory is a current projection of verified store rights.
// It does not expose an internal balance, initiate renewal, or cancel billing.
type StoreSubscriptionHistory struct {
	IdentityID string                  `json:"identity_id"`
	Scope      string                  `json:"scope"`
	ObservedAt time.Time               `json:"observed_at"`
	Items      []StoreSubscriptionItem `json:"items"`
	NextCursor string                  `json:"next_cursor,omitempty"`
}
type StoreSubscriptionItem struct {
	EntitlementID      string                               `json:"entitlement_id"`
	ProductRef         string                               `json:"product_ref"`
	AccessState        string                               `json:"access_state"`
	AccessAllowed      bool                                 `json:"access_allowed"`
	PurchaseRecordedAt time.Time                            `json:"purchase_recorded_at"`
	ProviderObservedAt *time.Time                           `json:"provider_observed_at,omitempty"`
	PeriodEndKnown     bool                                 `json:"period_end_known"`
	Management         SubscriptionExitInstruction          `json:"management"`
	LifecycleNotice    *StoreSubscriptionNotice             `json:"lifecycle_notice,omitempty"`
	ObservationHistory *StoreSubscriptionObservationHistory `json:"observation_history,omitempty"`
}

// Only internal intent creation is reported; no external send/read claim.
type StoreSubscriptionNotice struct {
	Purpose   string    `json:"purpose"`
	CreatedAt time.Time `json:"created_at"`
	State     string    `json:"state"`
}

// Historical signed, applied nonfinancial observations are not current
// authorization, a completed renewal, or a store payment receipt.
type StoreSubscriptionObservationHistory struct {
	Items     []StoreSubscriptionObservationItem `json:"items"`
	Truncated bool                               `json:"truncated"`
}
type StoreSubscriptionObservationItem struct {
	EventID    string    `json:"event_id"`
	OccurredAt time.Time `json:"occurred_at"`
	StateAfter string    `json:"state_after"`
	Current    bool      `json:"current"`
}

var ErrSubscriptionHistoryInvalid = errors.New("invalid subscription history request")
var ErrSubscriptionHistoryCursor = errors.New("subscription history cursor not owned")

// Exact bounded page of this entitlement's authenticated historical access
// observations. A cursor is the immutable event ID, never a provider string.
type StoreSubscriptionObservationPage struct {
	IdentityID    string                             `json:"identity_id"`
	EntitlementID string                             `json:"entitlement_id"`
	AccessState   string                             `json:"access_state"`
	ObservedAt    time.Time                          `json:"observed_at"`
	Items         []StoreSubscriptionObservationItem `json:"items"`
	NextCursor    string                             `json:"next_cursor,omitempty"`
}

var ErrSubscriptionHistoryForbidden = errors.New("subscription history owner restricted")
