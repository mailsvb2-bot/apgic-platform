package academy

// AssessmentReadback is the complete history for one immutable lesson in one
// enrollment (published assessment limits cap this at 100). It carries no
// answer or reviewer-only evidence. The owner can recover prior appeals even
// when the general learner history is bounded.
type AssessmentReadback struct {
	IdentityID    string    `json:"identity_id"`
	EnrollmentID  string    `json:"enrollment_id"`
	LessonID      string    `json:"lesson_id"`
	CanSubmit     bool      `json:"can_submit"`
	NextAttemptNo int       `json:"next_attempt_no,omitempty"`
	Attempts      []Attempt `json:"attempts"`
	Appeals       []Appeal  `json:"appeals"`
}
