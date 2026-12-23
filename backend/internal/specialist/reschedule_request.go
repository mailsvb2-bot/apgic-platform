package specialist

import "time"

// RescheduleRequest is a participant-only view; proposal creation never
// changes the booking. Times are absolute RFC3339 instants, minute precision.
type RescheduleRequest struct {
	ID            string    `json:"id"`
	BookingID     string    `json:"booking_id"`
	ProposedStart time.Time `json:"proposed_start"`
	OriginalStart time.Time `json:"original_start"`
	OriginalEnd   time.Time `json:"original_end"`
	State         string    `json:"state"`
	Mine          bool      `json:"mine"`
	CreatedAt     time.Time `json:"created_at"`
}
