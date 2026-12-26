package academy

import (
	"errors"
	"time"
)

const (
	LearningHistoryVersion        = "academy-learning-export-v1"
	LearningHistoryMaxEnrollments = 1000
	LearningHistoryMaxAttempts    = 20000
	LearningHistoryMaxBytes       = 16 << 20
)

var ErrLearningHistoryTooLarge = errors.New("academy learning history exceeds complete export bound")

type LearningHistoryRecord struct {
	Enrollment Enrollment `json:"enrollment"`
	Attempts   []Attempt  `json:"attempts"`
}

// Additive v1 envelope: the existing export keeps canonical records, now with
// exact signed owner, consistent observed time and explicit completeness.
type LearningHistoryExport struct {
	SchemaVersion string                  `json:"schema_version"`
	IdentityID    string                  `json:"identity_id"`
	GeneratedAt   time.Time               `json:"generated_at"`
	Complete      bool                    `json:"complete"`
	Enrollments   []LearningHistoryRecord `json:"enrollments"`
}
