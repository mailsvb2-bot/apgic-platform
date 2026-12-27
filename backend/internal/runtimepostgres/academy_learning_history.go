package runtimepostgres

import (
	"context"
	"database/sql"
	"errors"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/academy"
)

// AcademyLearningHistoryExport uses the same enrollment/access and learner
// attempt projections as the cabinet, but no list caps or N+1 queries. Bounded
// deterministic reads share one repeatable-read MVCC snapshot. The
// result is complete or fails closed without a partial downloadable file.
func (c *Checker) AcademyLearningHistoryExport(ctx context.Context, actor string) (academy.LearningHistoryExport, error) {
	out := academy.LearningHistoryExport{SchemaVersion: academy.LearningHistoryVersion, IdentityID: actor, Enrollments: []academy.LearningHistoryRecord{}}
	if c == nil || c.db == nil || ctx == nil {
		return out, academy.ErrUnavailable
	}
	if !academyMediaUUID(actor) {
		return out, academy.ErrDenied
	}
	ctx, cancel := context.WithTimeout(ctx, academyTimeout)
	defer cancel()
	tx, err := c.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	err = tx.QueryRowContext(ctx, `SELECT transaction_timestamp() FROM identities i WHERE i.id=$1::uuid AND NOT apgic_account_restricted(i.id)
 AND NOT EXISTS(SELECT 1 FROM delete_account_requests d WHERE d.identity_id=i.id AND d.state<>'REQUESTED')`, actor).Scan(&out.GeneratedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return out, academy.ErrDenied
	}
	if err != nil {
		return out, err
	}
	// Count bounded row sets and conservative encoded text budget before
	// transferring rows. The exact JSON byte ceiling is checked again by HTTP;
	// never fetch an arbitrarily large historical rubric string into Go memory.
	var enrollments, attempts, titleBytes, rubricBytes int64
	err = tx.QueryRowContext(ctx, `WITH enrollment_cost AS (
  SELECT octet_length(COALESCE(v.title_snapshot,c.title)) AS n FROM academy_enrollments e
  JOIN academy_course_versions v ON v.id=e.version_id JOIN academy_courses c ON c.id=v.course_id
  WHERE e.identity_id=$1::uuid LIMIT $2),attempt_cost AS (
  SELECT octet_length(a.rubric_version) AS n FROM academy_attempts a JOIN academy_enrollments e ON e.id=a.enrollment_id
  WHERE e.identity_id=$1::uuid LIMIT $3)
  SELECT (SELECT count(*) FROM enrollment_cost),(SELECT count(*) FROM attempt_cost),
  COALESCE((SELECT sum(n) FROM enrollment_cost),0),COALESCE((SELECT sum(n) FROM attempt_cost),0)`, actor, academy.LearningHistoryMaxEnrollments+1, academy.LearningHistoryMaxAttempts+1).
		Scan(&enrollments, &attempts, &titleBytes, &rubricBytes)
	if err != nil {
		return out, err
	}
	if enrollments > academy.LearningHistoryMaxEnrollments || attempts > academy.LearningHistoryMaxAttempts || 6*(titleBytes+rubricBytes)+768*enrollments+512*attempts > academy.LearningHistoryMaxBytes {
		return out, academy.ErrLearningHistoryTooLarge
	}
	rows, err := tx.QueryContext(ctx, academyEnrollmentProjectionSQL+` ORDER BY e.enrolled_at DESC,e.id DESC LIMIT $2`, actor, academy.LearningHistoryMaxEnrollments+1)
	if err != nil {
		return out, err
	}
	indexes := map[string]int{}
	for rows.Next() {
		var en academy.Enrollment
		if err = rows.Scan(&en.ID, &en.VersionID, &en.State, &en.EnrolledAt, &en.CompletedAt, &en.AccessState, &en.CourseID, &en.CourseTitle, &en.VersionNo); err != nil {
			rows.Close()
			return out, err
		}
		if len(out.Enrollments) >= academy.LearningHistoryMaxEnrollments {
			rows.Close()
			return out, academy.ErrLearningHistoryTooLarge
		}
		indexes[en.ID] = len(out.Enrollments)
		out.Enrollments = append(out.Enrollments, academy.LearningHistoryRecord{Enrollment: en, Attempts: []academy.Attempt{}})
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return out, err
	}
	rows.Close()
	rows, err = tx.QueryContext(ctx, academyAttemptProjectionSQL+` JOIN academy_enrollments e ON e.id=a.enrollment_id WHERE e.identity_id=$1::uuid
 ORDER BY a.enrollment_id,a.submitted_at DESC,a.id DESC LIMIT $2`, actor, academy.LearningHistoryMaxAttempts+1)
	if err != nil {
		return out, err
	}
	count := 0
	for rows.Next() {
		a, scanErr := scanAcademyLearnerAttempt(rows)
		if scanErr != nil {
			rows.Close()
			return out, scanErr
		}
		count++
		if count > academy.LearningHistoryMaxAttempts {
			rows.Close()
			return out, academy.ErrLearningHistoryTooLarge
		}
		idx, ok := indexes[a.EnrollmentID]
		if !ok {
			rows.Close()
			return out, academy.ErrUnavailable
		}
		out.Enrollments[idx].Attempts = append(out.Enrollments[idx].Attempts, a)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return out, err
	}
	rows.Close()
	if int64(len(out.Enrollments)) != enrollments || int64(count) != attempts {
		return out, academy.ErrUnavailable
	}
	if err = tx.Commit(); err != nil {
		return out, err
	}
	out.Complete = true
	return out, nil
}
