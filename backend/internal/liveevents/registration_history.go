package liveevents

import "time"

// FreeRegistrationHistory is a bounded signed view of existing registration
// records. No media capability, new entitlement or financial operation.
type FreeRegistrationHistory struct {
	IdentityID string                 `json:"identity_id"`
	ObservedAt time.Time              `json:"observed_at"`
	Items      []FreeRegistrationItem `json:"items"`
	NextCursor string                 `json:"next_cursor,omitempty"`
}
type FreeRegistrationItem struct {
	ID                string    `json:"id"`
	EventID           string    `json:"event_id"`
	Title             string    `json:"title"`
	StartsAt          time.Time `json:"starts_at"`
	EndsAt            time.Time `json:"ends_at"`
	EventState        State     `json:"event_state"`
	RegistrationState string    `json:"registration_state"`
	RegisteredAt      time.Time `json:"registered_at"`
	Notices           []Notice  `json:"notices,omitempty"`
	Attendance        string    `json:"attendance,omitempty"`
}
