package academy

// EnrollmentPage preserves the existing enrollment owner and read boundary.
// Progress is present only for the exact selected enrollment; no lesson body,
// test response, entitlement token or certificate is embedded here.
type EnrollmentPage struct {
	IdentityID  string              `json:"identity_id"`
	Enrollments []Enrollment        `json:"enrollments"`
	NextCursor  string              `json:"next_cursor,omitempty"`
	Progress    *EnrollmentProgress `json:"progress,omitempty"`
}

type EnrollmentProgress struct {
	Action       string `json:"action"`
	Total        int    `json:"total"`
	Completed    int    `json:"completed"`
	NextLessonID string `json:"next_lesson_id,omitempty"`
}
