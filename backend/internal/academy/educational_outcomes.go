package academy

import "time"

// EducationalOutcome is the existing immutable assessment decision or
// independent appeal outcome. No answer, learner identity, or author-only
// source work is projected into the receipt history.
type EducationalOutcome struct {
	ID             string    `json:"id"`
	AttemptID      string    `json:"attempt_id"`
	CourseTitle    string    `json:"course_title"`
	LessonTitle    string    `json:"lesson_title"`
	AttemptNo      int       `json:"attempt_no"`
	RubricVersion  string    `json:"rubric_version"`
	OriginalResult string    `json:"original_result"`
	OriginalScore  int       `json:"original_score"`
	Decision       string    `json:"decision"`
	DecidedAt      time.Time `json:"decided_at"`
	EvidenceRef    *string   `json:"evidence_ref,omitempty"`
}

type EducationalOutcomePage struct {
	IdentityID string               `json:"identity_id"`
	Kind       string               `json:"kind"`
	Items      []EducationalOutcome `json:"items"`
	NextCursor string               `json:"next_cursor,omitempty"`
}
