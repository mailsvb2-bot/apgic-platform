package runtimepostgres

import (
	"database/sql"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/academy"
)

// AcademyEnrollmentPage is the existing enrollment projection with bounded
// keyset traversal or exact selection. All owner/cursor/lesson evidence is
// evaluated in the same read-only snapshot, and no content is returned here.
func (c *Checker) AcademyEnrollmentPage(actor, after, selected string, limit int) (academy.EnrollmentPage, error) {
	out := academy.EnrollmentPage{IdentityID: actor, Enrollments: []academy.Enrollment{}}
	if c == nil || c.db == nil {
		return out, academy.ErrUnavailable
	}
	if !academyMediaUUID(actor) || (after != "" && !academyMediaUUID(after)) || (selected != "" && !academyMediaUUID(selected)) || (after != "" && selected != "") || limit < 1 || limit > 100 {
		return out, academy.ErrInvalid
	}
	ctx, cancel := academyContext()
	defer cancel()
	tx, err := c.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	var allowed bool
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM identities i WHERE id=$1::uuid AND NOT apgic_account_restricted(i.id) AND NOT EXISTS(SELECT 1 FROM delete_account_requests d WHERE d.identity_id=i.id AND d.state<>'REQUESTED'))`, actor).Scan(&allowed); err != nil {
		return out, err
	}
	if !allowed {
		return out, academy.ErrDenied
	}
	if after != "" {
		var valid bool
		if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM academy_enrollments WHERE id=$2::uuid AND identity_id=$1::uuid)`, actor, after).Scan(&valid); err != nil {
			return out, err
		}
		if !valid {
			return out, academy.ErrNotFound
		}
	}
	rows, err := tx.QueryContext(ctx, academyEnrollmentProjectionSQL+` AND ($2='' OR (e.enrolled_at,e.id)<(SELECT previous.enrolled_at,previous.id FROM academy_enrollments previous WHERE previous.id=NULLIF($2,'')::uuid AND previous.identity_id=$1::uuid)) AND ($3='' OR e.id=NULLIF($3,'')::uuid) ORDER BY e.enrolled_at DESC,e.id DESC LIMIT $4`, actor, after, selected, limit+1)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var e academy.Enrollment
		if err = rows.Scan(&e.ID, &e.VersionID, &e.State, &e.EnrolledAt, &e.CompletedAt, &e.AccessState, &e.CourseID, &e.CourseTitle, &e.VersionNo); err != nil {
			return out, err
		}
		e.IdentityID = actor
		out.Enrollments = append(out.Enrollments, e)
	}
	if err = rows.Err(); err != nil {
		return out, err
	}
	rows.Close()
	if len(out.Enrollments) > limit {
		out.Enrollments = out.Enrollments[:limit]
		out.NextCursor = out.Enrollments[limit-1].ID
	}
	if selected == "" {
		return out, nil
	}
	if len(out.Enrollments) != 1 {
		return out, academy.ErrNotFound
	}
	e := out.Enrollments[0]
	progress := academy.EnrollmentProgress{Action: "ACCESS_REVOKED"}
	out.Progress = &progress
	if e.AccessState != "ACTIVE" {
		return out, nil
	}
	lessonRows, err := tx.QueryContext(ctx, `SELECT l.id::text,l.kind,(p.enrollment_id IS NOT NULL),(`+academyAssessmentOpenSQL+`),
  coalesce(sc.release_at>now(),false),COALESCE(limits.max_attempts,1),attempts.count,attempts.pending,attempts.passed
 FROM academy_modules m JOIN academy_lessons l ON l.module_id=m.id
 LEFT JOIN academy_lesson_schedules sc ON sc.lesson_id=l.id
 LEFT JOIN academy_assessment_limits limits ON limits.lesson_id=l.id
 LEFT JOIN academy_progress p ON p.lesson_id=l.id AND p.enrollment_id=$1::uuid
 CROSS JOIN LATERAL(SELECT count(*)::int AS count,coalesce(bool_or(result='PENDING'),false) AS pending,coalesce(bool_or(result='PASSED'),false) AS passed FROM academy_attempts a WHERE a.enrollment_id=$1::uuid AND a.lesson_id=l.id) attempts
 WHERE m.version_id=$2::uuid ORDER BY m.ordinal,l.ordinal,l.id`, e.ID, e.VersionID)
	if err != nil {
		return out, err
	}
	defer lessonRows.Close()
	pending, release := false, false
	for lessonRows.Next() {
		var id, kind string
		var done, open, future, review, passed bool
		var attempts, limit int
		if err = lessonRows.Scan(&id, &kind, &done, &open, &future, &limit, &attempts, &review, &passed); err != nil {
			return out, err
		}
		progress.Total++
		if done {
			progress.Completed++
			continue
		}
		if review {
			pending = true
			continue
		}
		if future {
			release = true
			continue
		}
		if open && (kind != "ASSESSMENT" || (!passed && attempts < limit)) && progress.NextLessonID == "" {
			progress.NextLessonID = id
		}
	}
	if err = lessonRows.Err(); err != nil {
		return out, err
	}
	switch {
	case progress.Total == 0:
		progress.Action = "REVIEW_REQUIRED"
	case e.State == "COMPLETED":
		if progress.Completed == progress.Total {
			progress.Action = "CHECK_CERTIFICATE"
		} else {
			progress.Action = "REVIEW_REQUIRED"
		}
		progress.NextLessonID = ""
	case progress.Completed == progress.Total:
		progress.Action = "COMPLETE_COURSE"
	case progress.NextLessonID != "":
		progress.Action = "CONTINUE_LESSON"
	case pending:
		progress.Action = "WAIT_REVIEW"
	case release:
		progress.Action = "WAIT_RELEASE"
	default:
		progress.Action = "REVIEW_REQUIRED"
	}
	return out, nil
}
