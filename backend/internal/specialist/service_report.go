package specialist

import "time"

// BookingServiceReport is the participant's own report receipt. It contains neither
// internal moderator evidence nor a conclusion about payment or medical care.
type BookingServiceReport struct {
	ID        string     `json:"id"`
	Kind      string     `json:"kind"`
	State     string     `json:"state"`
	CreatedAt time.Time  `json:"created_at"`
	DecidedAt *time.Time `json:"decided_at,omitempty"`
}
type BookingServiceReportView struct {
	ReporterRole             string                 `json:"reporter_role"`
	IdentityID               string                 `json:"identity_id"`
	TechnicalFailureEligible bool                   `json:"technical_failure_eligible"`
	BookingID                string                 `json:"booking_id"`
	Reports                  []BookingServiceReport `json:"reports"`
}
