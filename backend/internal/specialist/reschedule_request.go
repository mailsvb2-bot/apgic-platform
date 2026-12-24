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

// RescheduleSnapshot reads the canonical appointment and its proposals in one
// signed database snapshot. Historical ACCEPTED requests do not define the
// current appointment, since it may already have moved again.
type RescheduleSnapshot struct {
	Booking  RescheduleAppointment `json:"booking"`
	Requests []RescheduleRequest   `json:"requests"`
}
type RescheduleAppointment struct {
	BookingID string    `json:"booking_id"`
	State     string    `json:"state"`
	StartsAt  time.Time `json:"starts_at"`
	EndsAt    time.Time `json:"ends_at"`
}
