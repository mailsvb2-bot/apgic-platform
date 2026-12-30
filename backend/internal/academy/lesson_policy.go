package academy

import "time"

// AuthorLessonPolicy is the complete current policy of one canonical lesson.
// A nil MaxAttempts identifies a non-assessment; 1 is the effective default.
type AuthorLessonPolicy struct {
	IdentityID         string     `json:"identity_id"`
	CourseID           string     `json:"course_id"`
	VersionID          string     `json:"version_id"`
	LessonID           string     `json:"lesson_id"`
	State              string     `json:"state"`
	Kind               LessonKind `json:"kind"`
	Revision           string     `json:"revision"`
	ReleaseAt          *time.Time `json:"release_at"`
	DeadlineAt         *time.Time `json:"deadline_at"`
	MaxAttempts        *int       `json:"max_attempts"`
	SubmissionDeadline *time.Time `json:"submission_deadline"`
}

type AuthorLessonPolicyChange struct {
	ExpectedRevision   string     `json:"expected_revision"`
	ReleaseAt          *time.Time `json:"release_at"`
	DeadlineAt         *time.Time `json:"deadline_at"`
	MaxAttempts        *int       `json:"max_attempts"`
	SubmissionDeadline *time.Time `json:"submission_deadline"`
}
