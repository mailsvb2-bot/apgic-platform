package academy

import "time"

// Cohort is an educational grouping, not a payment, booking, or identity owner.
// Its capacity and membership are enforced transactionally by PostgreSQL.
type Cohort struct {
	ID                 string                `json:"id"`
	VersionID          string                `json:"version_id"`
	Label              string                `json:"label"`
	Capacity           int                   `json:"capacity"`
	Members            int                   `json:"members"`
	IsMember           bool                  `json:"is_member,omitempty"`
	CanJoin            *bool                 `json:"can_join,omitempty"`
	UnmetPrerequisites []VersionPrerequisite `json:"unmet_prerequisites,omitempty"`
	StartsAt           *time.Time            `json:"starts_at,omitempty"`
	EnrollmentClosesAt *time.Time            `json:"enrollment_closes_at,omitempty"`
}

// LearnerCohortPage names the exact enrollment and current owner for bounded readback.
type LearnerCohortPage struct {
	IdentityID   string   `json:"identity_id"`
	EnrollmentID string   `json:"enrollment_id"`
	VersionID    string   `json:"version_id"`
	Cohorts      []Cohort `json:"cohorts"`
	NextCursor   string   `json:"next_cursor,omitempty"`
}
