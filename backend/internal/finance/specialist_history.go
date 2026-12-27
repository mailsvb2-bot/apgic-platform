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
	Status                *OrderStatus              `json:"status"`
	OrderSnapshotAt       time.Time                 `json:"order_snapshot_at"`
	OrderCommissionMinor  string                    `json:"order_commission_minor"`
	OrderCommissionPolicy string                    `json:"order_commission_policy"`
	PaymentState          string                    `json:"payment_state"`
	PaymentCapturedAt     *time.Time                `json:"payment_captured_at,omitempty"`
	RefundState           string                    `json:"refund_state"`
	SettlementConfirmedAt *time.Time                `json:"settlement_confirmed_at,omitempty"`
	PayoutConfirmedAt     *time.Time                `json:"payout_confirmed_at,omitempty"`
	ConfirmedRefundMinor  string                    `json:"confirmed_refund_minor"`
	Notices               []SpecialistFinanceNotice `json:"notices,omitempty"`
}

// SpecialistFinanceNotice is a committed internal notification, never
// a receipt of external delivery or financial execution authority.
type SpecialistFinanceNotice struct {
	ID             string    `json:"notice_id"`
	Purpose        string    `json:"purpose"`
	CreatedAt      time.Time `json:"created_at"`
	DeliveryStatus string    `json:"delivery_status"`
}

var ErrHistoryInvalid = errors.New("invalid finance history page")
var ErrHistoryCursorNotOwned = errors.New("finance history cursor not owned")

var ErrHistoryDenied = errors.New("finance history account restricted")

// SpecialistReport is an all-or-nothing UTC order-snapshot date-window export.
// It contains the same canonical rows as SpecialistHistory and no buyer PII.
type SpecialistReport struct {
	IdentityID string                  `json:"identity_id"`
	Scope      string                  `json:"scope"`
	ObservedAt time.Time               `json:"observed_at"`
	FromDate   string                  `json:"from_date"`
	UntilDate  string                  `json:"until_date"`
	Items      []SpecialistHistoryItem `json:"items"`
}

const SpecialistReportMaxRows = 100
const SpecialistReportMaxDays = 366

var ErrReportInvalid = errors.New("invalid finance report date range")
var ErrReportTooLarge = errors.New("finance report exceeds row limit")

// ParseSpecialistReportPeriod validates UTC calendar days, inclusive from and
// exclusive until. Explicit bounded dates avoid client-timezone ambiguity.
func ParseSpecialistReportPeriod(from, until string) (time.Time, time.Time, error) {
	if len(from) != 10 || len(until) != 10 {
		return time.Time{}, time.Time{}, ErrReportInvalid
	}
	start, err := time.Parse(time.DateOnly, from)
	if err != nil || start.Format(time.DateOnly) != from || start.Year() < 1900 || start.Year() > 2199 {
		return time.Time{}, time.Time{}, ErrReportInvalid
	}
	end, err := time.Parse(time.DateOnly, until)
	if err != nil || end.Format(time.DateOnly) != until || end.Year() < 1900 || end.Year() > 2200 || !end.After(start) || end.Sub(start) > SpecialistReportMaxDays*24*time.Hour {
		return time.Time{}, time.Time{}, ErrReportInvalid
	}
	return start, end, nil
}
