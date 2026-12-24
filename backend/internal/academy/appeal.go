package academy

import "time"

// Appeal is owned by the graded learner and may be resolved only by an
// independently authorized reviewer, not by the course author or learner.
type Appeal struct {
	ID          string     `json:"id"`
	AttemptID   string     `json:"attempt_id"`
	State       string     `json:"state"`
	Reason      string     `json:"reason"`
	SubmittedAt time.Time  `json:"submitted_at"`
	ResolvedAt  *time.Time `json:"resolved_at,omitempty"`
}

// AppealReviewWork is a minimal, grant-scoped queue. Sensitive assessment
// content is revealed only to the reviewer who has already claimed the appeal.
type AppealReviewWork struct {
	ID                  string    `json:"id"`
	AttemptID           string    `json:"attempt_id"`
	State               string    `json:"state"`
	CourseTitle         string    `json:"course_title"`
	LessonTitle         string    `json:"lesson_title"`
	OriginalResult      string    `json:"original_result"`
	OriginalScore       int       `json:"original_score"`
	RubricVersion       string    `json:"rubric_version"`
	SubmittedAt         time.Time `json:"submitted_at"`
	Reason              string    `json:"reason,omitempty"`
	ResponseText        string    `json:"response_text,omitempty"`
	OriginalEvidenceRef string    `json:"original_evidence_ref,omitempty"`
}

// AppealReviewReceipt describes the persisted review layer; it never
// replaces the assessment's original evaluation.
type AppealReviewReceipt struct {
	ID          string     `json:"id"`
	AttemptID   string     `json:"attempt_id"`
	State       string     `json:"state"`
	EvidenceRef string     `json:"evidence_ref,omitempty"`
	ResolvedAt  *time.Time `json:"resolved_at,omitempty"`
}
