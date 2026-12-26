package finance

import (
	"errors"
	"time"
)

// SpecialistHistory is a bounded consultation-order projection, not a balance
// or a substitute for provider statements. It includes no buyer identity.
type SpecialistHistory struct {
	IdentityID string                  `json:"identity_id"`
	Scope      string                  `json:"scope"`
	ObservedAt time.Time               `json:"observed_at"`
	Items      []SpecialistHistoryItem `json:"items"`
	NextCursor string                  `json:"next_cursor,omitempty"`
}

type SpecialistHistoryItem struct {
	Status                *OrderStatus `json:"status"`
	OrderSnapshotAt       time.Time    `json:"order_snapshot_at"`
	OrderCommissionMinor  string       `json:"order_commission_minor"`
	OrderCommissionPolicy string       `json:"order_commission_policy"`
	PaymentState          string       `json:"payment_state"`
	PaymentCapturedAt     *time.Time   `json:"payment_captured_at,omitempty"`
	RefundState           string       `json:"refund_state"`
	SettlementConfirmedAt *time.Time   `json:"settlement_confirmed_at,omitempty"`
	PayoutConfirmedAt     *time.Time   `json:"payout_confirmed_at,omitempty"`
	ConfirmedRefundMinor  string       `json:"confirmed_refund_minor"`
}

var ErrHistoryInvalid = errors.New("invalid finance history page")
var ErrHistoryCursorNotOwned = errors.New("finance history cursor not owned")

var ErrHistoryDenied = errors.New("finance history account restricted")
