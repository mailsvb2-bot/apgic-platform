package academy

import "time"

type LearningNotice struct {
	ID           string    `json:"id"`
	Purpose      string    `json:"purpose"`
	EnrollmentID string    `json:"enrollment_id"`
	CourseTitle  string    `json:"course_title"`
	CreatedAt    time.Time `json:"created_at"`
	State        string    `json:"state"`
}
type LearningNoticePage struct {
	IdentityID string           `json:"identity_id"`
	ObservedAt time.Time        `json:"observed_at"`
	Enabled    bool             `json:"enabled"`
	Items      []LearningNotice `json:"items"`
	NextCursor string           `json:"next_cursor,omitempty"`
}
