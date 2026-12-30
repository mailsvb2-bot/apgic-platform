package runtimepostgres

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/academy"
)

const lessonPolicySQL = `SELECT c.id::text,v.id::text,l.id::text,v.state,l.kind,s.release_at,s.deadline_at,
 CASE WHEN a.lesson_id IS NOT NULL THEN COALESCE(limits.max_attempts,1) END,
 limits.submission_deadline
 FROM academy_lessons l
 JOIN academy_modules m ON m.id=l.module_id
 JOIN academy_course_versions v ON v.id=m.version_id
 JOIN academy_courses c ON c.id=v.course_id
 LEFT JOIN academy_lesson_schedules s ON s.lesson_id=l.id
 LEFT JOIN academy_assessments a ON a.lesson_id=l.id
 LEFT JOIN academy_assessment_limits limits ON limits.lesson_id=a.lesson_id
 WHERE l.id=$1::uuid AND c.author_id=$2::uuid
 AND NOT apgic_account_restricted(c.author_id)
 AND NOT EXISTS(SELECT 1 FROM delete_account_requests d WHERE d.identity_id=c.author_id AND d.state<>'REQUESTED')`

func normalizePolicyTime(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	v := t.UTC().Truncate(time.Microsecond)
	return &v
}

func sealLessonPolicy(p academy.AuthorLessonPolicy) (academy.AuthorLessonPolicy, error) {
	p.Revision = ""
	raw, err := json.Marshal(p)
	if err != nil {
		return p, err
	}
	hash := sha256.Sum256(raw)
	p.Revision = hex.EncodeToString(hash[:])
	return p, nil
}
func readLessonPolicy(row interface{ Scan(...any) error }, actor string) (academy.AuthorLessonPolicy, error) {
	p := academy.AuthorLessonPolicy{IdentityID: actor}
	var release, due, submission sql.NullTime
	var max sql.NullInt64
	err := row.Scan(&p.CourseID, &p.VersionID, &p.LessonID, &p.State, &p.Kind, &release, &due, &max, &submission)
	if errors.Is(err, sql.ErrNoRows) {
		return p, academy.ErrNotFound
	}
	if err != nil {
		return p, err
	}
	if release.Valid {
		p.ReleaseAt = normalizePolicyTime(&release.Time)
	}
	if due.Valid {
		p.DeadlineAt = normalizePolicyTime(&due.Time)
	}
	if submission.Valid {
		p.SubmissionDeadline = normalizePolicyTime(&submission.Time)
	}
	if max.Valid {
		n := int(max.Int64)
		p.MaxAttempts = &n
	}
	if (p.Kind == academy.Assessment) != (p.MaxAttempts != nil) {
		return p, academy.ErrUnavailable
	}
	return sealLessonPolicy(p)
}
func (c *Checker) AcademyAuthorLessonPolicy(actor, lessonID string) (academy.AuthorLessonPolicy, error) {
	if c == nil || c.db == nil {
		return academy.AuthorLessonPolicy{}, academy.ErrUnavailable
	}
	if !academyMediaUUID(actor) || !academyMediaUUID(lessonID) {
		return academy.AuthorLessonPolicy{}, academy.ErrInvalid
	}
	ctx, cancel := academyContext()
	defer cancel()
	return readLessonPolicy(c.db.QueryRowContext(ctx, lessonPolicySQL, lessonID, actor), actor)
}

func academyPolicyTimesEqual(a, b *time.Time) bool {
	return a == nil && b == nil || a != nil && b != nil && a.Equal(*b)
}
func academyScheduleValid(releaseAt, deadlineAt *time.Time) bool {
	return (releaseAt != nil || deadlineAt != nil) && (releaseAt == nil || deadlineAt == nil || deadlineAt.After(*releaseAt))
}

// Legacy routes retain their input contract, but use the same locked owner.
func (c *Checker) AcademySetLessonSchedule(actor, lessonID string, releaseAt, deadlineAt *time.Time) error {
	if !academyScheduleValid(releaseAt, deadlineAt) {
		return academy.ErrInvalid
	}
	_, err := c.updateAuthorLessonPolicy(actor, lessonID, academy.AuthorLessonPolicyChange{ReleaseAt: releaseAt, DeadlineAt: deadlineAt}, true, false)
	return err
}
func (c *Checker) AcademySetAssessmentLimits(actor, lessonID string, maxAttempts int, deadlineAt *time.Time) error {
	if maxAttempts < 1 || maxAttempts > 100 {
		return academy.ErrInvalid
	}
	_, err := c.updateAuthorLessonPolicy(actor, lessonID, academy.AuthorLessonPolicyChange{MaxAttempts: &maxAttempts, SubmissionDeadline: deadlineAt}, false, true)
	return err
}
func (c *Checker) AcademySaveAuthorLessonPolicy(actor, lessonID string, change academy.AuthorLessonPolicyChange) (academy.AuthorLessonPolicy, error) {
	if len(change.ExpectedRevision) != 64 {
		return academy.AuthorLessonPolicy{}, academy.ErrInvalid
	}
	if _, err := hex.DecodeString(change.ExpectedRevision); err != nil {
		return academy.AuthorLessonPolicy{}, academy.ErrInvalid
	}
	return c.updateAuthorLessonPolicy(actor, lessonID, change, true, true)
}

// Lock the actual draft version first, then read the current policy in a fresh
// READ COMMITTED statement. Legacy writers and strict CAS share this lock.
// No policy delete, no separate owner, immutable published rules unchanged.
func (c *Checker) updateAuthorLessonPolicy(actor, lessonID string, change academy.AuthorLessonPolicyChange, schedule, limits bool) (academy.AuthorLessonPolicy, error) {
	if !academyMediaUUID(actor) || !academyMediaUUID(lessonID) {
		return academy.AuthorLessonPolicy{}, academy.ErrInvalid
	}
	change.ReleaseAt = normalizePolicyTime(change.ReleaseAt)
	change.DeadlineAt = normalizePolicyTime(change.DeadlineAt)
	change.SubmissionDeadline = normalizePolicyTime(change.SubmissionDeadline)
	if schedule && change.ReleaseAt != nil && change.DeadlineAt != nil && !change.DeadlineAt.After(*change.ReleaseAt) {
		return academy.AuthorLessonPolicy{}, academy.ErrInvalid
	}
	if limits && change.MaxAttempts != nil && (*change.MaxAttempts < 1 || *change.MaxAttempts > 100) {
		return academy.AuthorLessonPolicy{}, academy.ErrInvalid
	}
	ctx, cancel, tx, err := academyBegin(c)
	defer cancel()
	if err != nil {
		return academy.AuthorLessonPolicy{}, err
	}
	defer tx.Rollback()
	var state string
	err = tx.QueryRowContext(ctx, `SELECT v.state FROM academy_lessons l JOIN academy_modules m ON m.id=l.module_id
 JOIN academy_course_versions v ON v.id=m.version_id JOIN academy_courses c ON c.id=v.course_id
 WHERE l.id=$1::uuid AND c.author_id=$2::uuid AND NOT apgic_account_restricted(c.author_id)
 AND NOT EXISTS(SELECT 1 FROM delete_account_requests d WHERE d.identity_id=c.author_id AND d.state<>'REQUESTED') FOR UPDATE OF v`, lessonID, actor).Scan(&state)
	if errors.Is(err, sql.ErrNoRows) {
		return academy.AuthorLessonPolicy{}, academy.ErrNotFound
	}
	if err != nil {
		return academy.AuthorLessonPolicy{}, err
	}
	if state != "DRAFT" {
		return academy.AuthorLessonPolicy{}, academy.ErrState
	}
	p, err := readLessonPolicy(tx.QueryRowContext(ctx, lessonPolicySQL, lessonID, actor), actor)
	if err != nil {
		return p, err
	}
	strict := change.ExpectedRevision != ""
	if strict && p.Revision != change.ExpectedRevision {
		return p, academy.ErrConflict
	}
	if limits {
		if p.Kind != academy.Assessment {
			if !strict {
				return p, academy.ErrNotFound
			}
			if change.MaxAttempts != nil || change.SubmissionDeadline != nil {
				return p, academy.ErrInvalid
			}
			limits = false
		} else if change.MaxAttempts == nil {
			return p, academy.ErrInvalid
		}
	}
	scheduleChanged := schedule && (!academyPolicyTimesEqual(p.ReleaseAt, change.ReleaseAt) || !academyPolicyTimesEqual(p.DeadlineAt, change.DeadlineAt))
	limitsChanged := limits && (*p.MaxAttempts != *change.MaxAttempts || !academyPolicyTimesEqual(p.SubmissionDeadline, change.SubmissionDeadline))
	if scheduleChanged {
		if _, err = tx.ExecContext(ctx, `INSERT INTO academy_lesson_schedules(lesson_id,release_at,deadline_at)
 VALUES($1::uuid,$2,$3) ON CONFLICT(lesson_id) DO UPDATE SET release_at=EXCLUDED.release_at,deadline_at=EXCLUDED.deadline_at`, lessonID, change.ReleaseAt, change.DeadlineAt); err != nil {
			return p, err
		}
		if err = academyEvent(ctx, tx, actor, "academy/lesson/"+lessonID, "academy.lesson.schedule.updated", map[string]any{"lesson_id": lessonID}); err != nil {
			return p, err
		}
	}
	if limitsChanged {
		if _, err = tx.ExecContext(ctx, `INSERT INTO academy_assessment_limits(lesson_id,max_attempts,submission_deadline)
 VALUES($1::uuid,$2,$3) ON CONFLICT(lesson_id) DO UPDATE SET max_attempts=EXCLUDED.max_attempts,submission_deadline=EXCLUDED.submission_deadline`, lessonID, *change.MaxAttempts, change.SubmissionDeadline); err != nil {
			return p, err
		}
		if err = academyEvent(ctx, tx, actor, "academy/lesson/"+lessonID, "academy.assessment.limits.updated", map[string]any{"lesson_id": lessonID, "max_attempts": *change.MaxAttempts}); err != nil {
			return p, err
		}
	}
	result, err := readLessonPolicy(tx.QueryRowContext(ctx, lessonPolicySQL, lessonID, actor), actor)
	if err != nil {
		return result, err
	}
	if err = tx.Commit(); err != nil {
		return result, err
	}
	return result, nil
}
