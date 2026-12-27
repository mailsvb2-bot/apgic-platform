package runtimepostgres

import (
	"database/sql"
	"errors"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/academy"
)

const academyAttemptProjectionSQL = `SELECT a.id::text,a.enrollment_id::text,a.lesson_id::text,
 a.attempt_no,a.result,a.score,a.rubric_version,a.submitted_at,a.evaluated_at FROM academy_attempts a`

func scanAcademyLearnerAttempt(row interface{ Scan(...any) error }) (academy.Attempt, error) {
	var attempt academy.Attempt
	var score sql.NullInt64
	var evaluated sql.NullTime
	if err := row.Scan(&attempt.ID, &attempt.EnrollmentID, &attempt.LessonID, &attempt.AttemptNo, &attempt.Result, &score, &attempt.RubricVersion, &attempt.SubmittedAt, &evaluated); err != nil {
		return attempt, err
	}
	if score.Valid {
		value := int(score.Int64)
		attempt.Score = &value
	}
	if evaluated.Valid {
		attempt.EvaluatedAt = &evaluated.Time
	}
	return attempt, nil
}

// AcademyLearnerAttempts projects only grading outcomes. Never return the raw
// response or instructor-only review evidence to a learner list endpoint.
func (c *Checker) AcademyLearnerAttempts(actor, enrollmentID string) ([]academy.Attempt, error) {
	if c == nil || c.db == nil {
		return nil, academy.ErrUnavailable
	}
	ctx, cancel := academyContext()
	defer cancel()
	var owner string
	err := c.db.QueryRowContext(ctx, `SELECT identity_id::text FROM academy_enrollments
 WHERE id=$1::uuid`, enrollmentID).Scan(&owner)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, academy.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if owner != actor {
		return nil, academy.ErrDenied
	}
	rows, err := c.db.QueryContext(ctx, academyAttemptProjectionSQL+` WHERE a.enrollment_id=$1::uuid
 ORDER BY a.submitted_at DESC,a.id DESC LIMIT 200`, enrollmentID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []academy.Attempt{}
	for rows.Next() {
		attempt, err := scanAcademyLearnerAttempt(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, attempt)
	}
	return result, rows.Err()
}

func (c *Checker) AcademyAssessmentReadback(actor, enrollmentID, lessonID string) (academy.AssessmentReadback, error) {
	out := academy.AssessmentReadback{IdentityID: actor, EnrollmentID: enrollmentID, LessonID: lessonID, Attempts: []academy.Attempt{}, Appeals: []academy.Appeal{}}
	if c == nil || c.db == nil {
		return out, academy.ErrUnavailable
	}
	ctx, cancel := academyContext()
	defer cancel()
	tx, err := c.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	var submissionOpen bool
	var limit int
	err = tx.QueryRowContext(ctx, `SELECT e.state='ACTIVE' AND academy_entitlement_is_active(e.entitlement_id) AND (`+academyAssessmentOpenSQL+`),
	 COALESCE(limits.max_attempts,1) FROM academy_enrollments e JOIN academy_modules m ON m.version_id=e.version_id
	 JOIN academy_lessons l ON l.module_id=m.id JOIN academy_assessments a ON a.lesson_id=l.id
	 LEFT JOIN academy_lesson_schedules sc ON sc.lesson_id=l.id
	 LEFT JOIN academy_assessment_limits limits ON limits.lesson_id=l.id
	 WHERE e.id=$1::uuid AND e.identity_id=$2::uuid AND l.id=$3::uuid
	 AND NOT apgic_account_restricted(e.identity_id)
	 AND NOT EXISTS(SELECT 1 FROM delete_account_requests d WHERE d.identity_id=e.identity_id AND d.state<>'REQUESTED')`, enrollmentID, actor, lessonID).Scan(&submissionOpen, &limit)
	if errors.Is(err, sql.ErrNoRows) {
		return out, academy.ErrNotFound
	}
	if err != nil {
		return out, err
	}
	rows, err := tx.QueryContext(ctx, academyAttemptProjectionSQL+` WHERE a.enrollment_id=$1::uuid AND a.lesson_id=$2::uuid ORDER BY a.attempt_no LIMIT 101`, enrollmentID, lessonID)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		a, e := scanAcademyLearnerAttempt(rows)
		if e != nil {
			rows.Close()
			return out, e
		}
		if len(out.Attempts) >= 100 || a.AttemptNo != len(out.Attempts)+1 {
			rows.Close()
			return out, academy.ErrUnavailable
		}
		out.Attempts = append(out.Attempts, a)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return out, err
	}
	out.CanSubmit = submissionOpen && len(out.Attempts) < limit
	for _, a := range out.Attempts {
		if a.Result != "FAILED" {
			out.CanSubmit = false
		}
	}
	if out.CanSubmit {
		out.NextAttemptNo = len(out.Attempts) + 1
	}
	rows, err = tx.QueryContext(ctx, `SELECT ap.id::text,ap.attempt_id::text,ap.state,ap.reason,ap.submitted_at,ap.resolved_at
	 FROM academy_assessment_appeals ap JOIN academy_attempts a ON a.id=ap.attempt_id
	 WHERE a.enrollment_id=$1::uuid AND a.lesson_id=$2::uuid ORDER BY a.attempt_no`, enrollmentID, lessonID)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var item academy.Appeal
		var resolved sql.NullTime
		if err = rows.Scan(&item.ID, &item.AttemptID, &item.State, &item.Reason, &item.SubmittedAt, &resolved); err != nil {
			return out, err
		}
		if resolved.Valid {
			item.ResolvedAt = &resolved.Time
		}
		out.Appeals = append(out.Appeals, item)
	}
	return out, rows.Err()
}
