package commerce

import (
	"errors"
	"time"
)

// A package carries non-transferable service units, never money or a balance
// available for withdrawal. It is not a request to create a purchase.
type AIPackageHistory struct {
	Scope      string          `json:"scope"`
	ObservedAt time.Time       `json:"observed_at"`
	Items      []AIPackageItem `json:"items"`
	NextCursor string          `json:"next_cursor,omitempty"`
}
type AIPackageItem struct {
	EntitlementID  string    `json:"entitlement_id"`
	ProductID      string    `json:"product_id"`
	CapturedAt     time.Time `json:"captured_at"`
	ValidUntil     time.Time `json:"valid_until"`
	State          string    `json:"state"`
	PurchasedUnits int64     `json:"purchased_units"`
	ConsumedUnits  int64     `json:"consumed_units"`
	ReservedUnits  int64     `json:"reserved_units"`
	AvailableUnits int64     `json:"available_units"`
}

var ErrAIPackageHistoryInvalid = errors.New("invalid package page")
var ErrAIPackageHistoryCursor = errors.New("package page cursor not owned")
