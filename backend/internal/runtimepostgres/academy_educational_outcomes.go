package runtimepostgres

import (
	"database/sql"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/academy"
)

const academyGradeHistorySQL = `SELECT a.id AS id,a.id AS attempt_id,COALESCE(v.title_snapshot,c.title) AS course_title,l.title AS lesson_title,
 a.attempt_no,a.rubric_version,a.result AS original_result,a.score AS original_score,a.result AS decision,a.evaluated_at AS decided_at,
 COALESCE(a.evaluation_evidence_ref,'') AS evidence_ref
 FROM academy_attempts a
 JOIN academy_lessons l ON l.id=a.lesson_id
 JOIN academy_enrollments e ON e.id=a.enrollment_id
 JOIN academy_course_versions v ON v.id=e.version_id
 JOIN academy_courses c ON c.id=v.course_id
 WHERE c.author_id=$1::uuid AND a.evaluated_by=$1::uuid AND a.result IN ('FAILED','PASSED') AND a.score IS NOT NULL AND a.evaluated_at IS NOT NULL`

const academyAppealHistorySQL = `SELECT ap.id AS id,a.id AS attempt_id,COALESCE(v.title_snapshot,c.title) AS course_title,l.title AS lesson_title,
 a.attempt_no,a.rubric_version,a.result AS original_result,a.score AS original_score,ap.state AS decision,ap.resolved_at AS decided_at,
 COALESCE(ap.review_evidence_ref,'') AS evidence_ref
 FROM academy_assessment_appeals ap
 JOIN academy_attempts a ON a.id=ap.attempt_id
 JOIN academy_lessons l ON l.id=a.lesson_id
 JOIN academy_enrollments e ON e.id=a.enrollment_id
 JOIN academy_course_versions v ON v.id=e.version_id
 JOIN academy_courses c ON c.id=v.course_id
 WHERE ap.independent_reviewer_id=$1::uuid AND c.author_id<>$1::uuid AND e.identity_id<>$1::uuid
 AND ap.state IN ('UPHELD','REJECTED') AND ap.resolved_at IS NOT NULL
 AND a.result IN ('FAILED','PASSED') AND a.score IS NOT NULL`

// AcademyEducationalOutcomes recovers already committed grading and terminal
// independent appeal receipts using their original owners. The current reviewer
// grant is locked by the same helper as the mutation path. Neither historical
// visibility nor exact selection restores eligibility to write a decision.
func (c *Checker) AcademyEducationalOutcomes(actor, kind, after, selected string, limit int) (academy.EducationalOutcomePage, error) {
	out := academy.EducationalOutcomePage{IdentityID: actor, Kind: kind, Items: []academy.EducationalOutcome{}}
	if c == nil || c.db == nil {
		return out, academy.ErrUnavailable
	}
	if !academyMediaUUID(actor) || (after != "" && !academyMediaUUID(after)) || (selected != "" && !academyMediaUUID(selected)) || (after != "" && selected != "") || limit < 1 || limit > 100 {
		return out, academy.ErrInvalid
	}
	var query string
	switch kind {
	case "GRADE":
		query = academyGradeHistorySQL
	case "APPEAL":
		query = academyAppealHistorySQL
	default:
		return out, academy.ErrInvalid
	}
	ctx, cancel := academyContext()
	defer cancel()
	// Non-read-only solely because the original reviewer grant guard takes a
	// SHARE lock; this transaction never writes a row.
	tx, err := c.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	var allowed bool
	err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM identities i WHERE id=$1::uuid AND NOT apgic_account_restricted(i.id)
	AND NOT EXISTS(SELECT 1 FROM delete_account_requests d WHERE d.identity_id=i.id AND d.state<>'REQUESTED'))`, actor).Scan(&allowed)
	if err != nil {
		return out, err
	}
	if !allowed {
		return out, academy.ErrDenied
	}
	if kind == "APPEAL" {
		if err = academyAppealReviewerGrant(ctx, tx, actor); err != nil {
			return out, err
		}
	}
	if after != "" {
		if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM (`+query+`) owned WHERE id=$2::uuid)`, actor, after).Scan(&allowed); err != nil {
			return out, err
		}
		if !allowed {
			return out, academy.ErrNotFound
		}
	}
	rows, err := tx.QueryContext(ctx, `WITH owned AS NOT MATERIALIZED (`+query+`)
	 SELECT id::text,attempt_id::text,course_title,lesson_title,attempt_no,rubric_version,original_result,original_score,decision,decided_at,
	 CASE WHEN $3<>'' THEN evidence_ref ELSE NULL END
	 FROM owned WHERE ($2='' OR (decided_at,id)<(SELECT decided_at,id FROM owned WHERE id=NULLIF($2,'')::uuid))
	 AND ($3='' OR id=NULLIF($3,'')::uuid) ORDER BY decided_at DESC,id DESC LIMIT $4`, actor, after, selected, limit+1)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var item academy.EducationalOutcome
		var evidence sql.NullString
		if err = rows.Scan(&item.ID, &item.AttemptID, &item.CourseTitle, &item.LessonTitle, &item.AttemptNo, &item.RubricVersion, &item.OriginalResult, &item.OriginalScore, &item.Decision, &item.DecidedAt, &evidence); err != nil {
			return out, err
		}
		if evidence.Valid {
			item.EvidenceRef = &evidence.String
		}
		out.Items = append(out.Items, item)
	}
	if err = rows.Err(); err != nil {
		return out, err
	}
	if err = rows.Close(); err != nil {
		return out, err
	}
	if selected != "" && len(out.Items) != 1 {
		return out, academy.ErrNotFound
	}
	if len(out.Items) > limit {
		out.Items = out.Items[:limit]
		out.NextCursor = out.Items[limit-1].ID
	}
	if err = tx.Commit(); err != nil {
		return out, err
	}
	return out, nil
}
