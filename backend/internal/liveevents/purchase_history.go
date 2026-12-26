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
}
