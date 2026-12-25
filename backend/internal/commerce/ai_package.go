package commerce

import (
	"errors"
	"time"
)

// A package carries non-transferable service units, never money or a balance
// available for withdrawal. It is not a request to create a purchase.
// The immutable original order amount is historical, not a balance, refund or
// current offer price.
type AIPackageHistory struct {
	Scope         string          `json:"scope"`
	ObservedAt    time.Time       `json:"observed_at"`
	IdentityID    string          `json:"identity_id"`
	CheckoutState string          `json:"checkout_state"`
	Items         []AIPackageItem `json:"items"`
	NextCursor    string          `json:"next_cursor,omitempty"`
}
type AIPackageItem struct {
	EntitlementID  string    `json:"entitlement_id"`
	ProductID      string    `json:"product_id"`
	OrderID        string    `json:"order_id"`
	AmountMinor    int64     `json:"amount_minor"`
	Currency       string    `json:"currency"`
	StoreMethod    string    `json:"store_method"`
	VerifiedAt     time.Time `json:"verified_at"`
	CapturedAt     time.Time `json:"captured_at"`
	ValidUntil     time.Time `json:"valid_until"`
	State          string    `json:"state"`
	PurchasedUnits int64     `json:"purchased_units"`
	ConsumedUnits  int64     `json:"consumed_units"`
	ReservedUnits  int64     `json:"reserved_units"`
	AvailableUnits int64     `json:"available_units"`
}

const AIPackageCheckoutUnavailable = "STORE_CHECKOUT_UNAVAILABLE"

var ErrAIPackageHistoryInvalid = errors.New("invalid package page")
var ErrAIPackageHistoryCursor = errors.New("package page cursor not owned")
