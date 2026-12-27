package liveevents

import "time"

// PurchaseHistory is an authenticated read model over the existing live seat,
// payment and registration owners. It is not a payment or media grant.
type PurchaseHistory struct {
	IdentityID string                `json:"identity_id"`
	ObservedAt time.Time             `json:"observed_at"`
	Items      []PurchaseHistoryItem `json:"items"`
	NextCursor string                `json:"next_cursor,omitempty"`
}

type PurchaseHistoryItem struct {
	SeatHold
	Title             string    `json:"title"`
	EventState        State     `json:"event_state"`
	StartsAt          time.Time `json:"starts_at"`
	RegistrationState string    `json:"registration_state"`
	PaymentVerified   bool      `json:"payment_verified"`
	Notices           []Notice  `json:"notices,omitempty"`
	Attendance        string    `json:"attendance,omitempty"`
}

// PurchaseDetail retains the exact original hold and order, not the latest
// reservation of this event. All financial fields are read-only evidence.
type PurchaseDetail struct {
	IdentityID          string              `json:"identity_id"`
	ObservedAt          time.Time           `json:"observed_at"`
	Item                PurchaseHistoryItem `json:"item"`
	HoldCreatedAt       time.Time           `json:"hold_created_at"`
	CurrentReservation  bool                `json:"current_reservation"`
	OrderID             *string             `json:"order_id,omitempty"`
	OrderRecordedAt     *time.Time          `json:"order_recorded_at,omitempty"`
	CapturedAmountMinor *int64              `json:"captured_amount_minor,omitempty"`
	RefundVerifiedMinor *int64              `json:"refund_verified_minor,omitempty"`
	RegistrationID      *string             `json:"registration_id,omitempty"`
	FiscalReceiptState  string              `json:"fiscal_receipt_state"`
	MediaEntryState     string              `json:"media_entry_state"`
}
