package specialist

import "time"

// ReservationWithdrawal is the owner's canonical hold and optional booking.
type ReservationWithdrawal struct {
	HoldID              string    `json:"hold_id"`
	BookingID           string    `json:"booking_id"`
	BookingMaterialized bool      `json:"booking_materialized"`
	State               string    `json:"state"`
	StartsAt            time.Time `json:"starts_at"`
	ExpiresAt           time.Time `json:"expires_at"`
	CanWithdraw         bool      `json:"can_withdraw"`
	Reason              string    `json:"reason"`
	Revision            string    `json:"revision"`
}

// ReservationPage is a bounded current-owner projection. The cursor is a
// read continuation only, never permission to withdraw or reopen a hold.
type ReservationPage struct {
	Items      []ReservationWithdrawal `json:"items"`
	NextCursor string                  `json:"next_cursor"`
}
