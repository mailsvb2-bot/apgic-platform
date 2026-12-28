package runtimepostgres

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/academy"
)

// Account restriction and confirmed deletion take the existing exclusive
// identity advisory lock (7301). Acquire the shared lock first, then the
// identity row, before any grant or appeal/attempt row. Read eligibility in
// a fresh statement after waiting; a pre-lock snapshot is not authority.
func academyAppealActorGuard(ctx context.Context, tx *sql.Tx, actor string) error {
	if !academyMediaUUID(actor) {
		return academy.ErrInvalid
	}
	if _, err := tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock_shared(hashtextextended($1,7301))", actor); err != nil {
		return err
	}
	var identity string
	err := tx.QueryRowContext(ctx, "SELECT id::text FROM identities WHERE id=$1::uuid FOR SHARE", actor).Scan(&identity)
	if errors.Is(err, sql.ErrNoRows) {
		return academy.ErrDenied
	}
	if err != nil {
		return err
	}
	var eligible bool
	if err = tx.QueryRowContext(ctx, `SELECT NOT apgic_account_restricted($1::uuid)
 AND NOT EXISTS(SELECT 1 FROM delete_account_requests d WHERE d.identity_id=$1::uuid AND d.state<>'REQUESTED')`, actor).Scan(&eligible); err != nil {
		return err
	}
	if !eligible {
		return academy.ErrDenied
	}
	return nil
}

// The same independent grant protects the read projection and mutations.
// Lock the actual grant row, not an EXISTS result, to serialize revocation.
func academyAppealReviewerGrant(ctx context.Context, tx *sql.Tx, actor string) error {
	if err := academyAppealActorGuard(ctx, tx, actor); err != nil {
		return err
	}
	var grantID string
	err := tx.QueryRowContext(ctx, `SELECT id::text FROM academy_appeal_reviewer_grants
 WHERE reviewer_identity_id=$1::uuid AND revoked_at IS NULL
 AND NOT apgic_account_restricted(reviewer_identity_id)
 AND NOT EXISTS(SELECT 1 FROM delete_account_requests d WHERE d.identity_id=reviewer_identity_id AND d.state<>'REQUESTED') FOR SHARE`, actor).Scan(&grantID)
	if errors.Is(err, sql.ErrNoRows) {
		return academy.ErrDenied
	}
	return err
}

func (c *Checker) AcademyAppealReviewQueue(actor string) ([]academy.AppealReviewWork, error) {
	work, _, err := c.AcademyAppealReviewPage(actor, "")
	return work, err
}

// The current queue owner returns only a bounded page. The cursor is an
// already visible row and its state, not an offset into a changing queue.
func (c *Checker) AcademyAppealReviewPage(actor, after string) ([]academy.AppealReviewWork, string, error) {
	var anchorState, anchorID string
	if after != "" {
		state, id, ok := strings.Cut(after, ":")
		if !ok || (state != "SUBMITTED" && state != "UNDER_REVIEW") || !academyMediaUUID(id) {
			return nil, "", academy.ErrInvalid
		}
		anchorState, anchorID = state, id
	}
	ctx, cancel, tx, err := academyBegin(c)
	defer cancel()
	if err != nil {
		return nil, "", err
	}
	defer tx.Rollback()
	if err = academyAppealReviewerGrant(ctx, tx, actor); err != nil {
		return nil, "", err
	}
	rows, err := tx.QueryContext(ctx, `WITH eligible AS (SELECT ap.id,ap.attempt_id,ap.state,c.title AS course_title,l.title AS lesson_title,a.result,a.score,a.rubric_version,
 ap.submitted_at,
 CASE WHEN ap.independent_reviewer_id=$1::uuid THEN ap.reason ELSE '' END AS reason,
 CASE WHEN ap.independent_reviewer_id=$1::uuid THEN a.response_text ELSE '' END AS response_text,
 CASE WHEN ap.independent_reviewer_id=$1::uuid THEN coalesce(a.evaluation_evidence_ref,'') ELSE '' END AS evidence_ref,
 CASE WHEN ap.state='UNDER_REVIEW' THEN 0 ELSE 1 END AS priority
 FROM academy_assessment_appeals ap
 JOIN academy_attempts a ON a.id=ap.attempt_id
 JOIN academy_enrollments e ON e.id=a.enrollment_id
 JOIN academy_course_versions v ON v.id=e.version_id
 JOIN academy_courses c ON c.id=v.course_id
 JOIN academy_lessons l ON l.id=a.lesson_id
 WHERE e.identity_id<>$1::uuid AND c.author_id<>$1::uuid
 AND (ap.state='SUBMITTED' AND ap.independent_reviewer_id IS NULL
 OR ap.state='UNDER_REVIEW' AND ap.independent_reviewer_id=$1::uuid)
 ) SELECT q.id::text,q.attempt_id::text,q.state,q.course_title,q.lesson_title,q.result,q.score,q.rubric_version,
 q.submitted_at,q.reason,q.response_text,q.evidence_ref FROM eligible q
 WHERE $2='' OR EXISTS (SELECT 1 FROM eligible anchor
 WHERE anchor.id=NULLIF($2,'')::uuid AND anchor.state=$3
 AND (q.priority,q.submitted_at,q.id)>(anchor.priority,anchor.submitted_at,anchor.id))
 ORDER BY q.priority,q.submitted_at,q.id LIMIT 101`, actor, anchorID, anchorState)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()
	result := []academy.AppealReviewWork{}
	for rows.Next() {
		var work academy.AppealReviewWork
		if err = rows.Scan(&work.ID, &work.AttemptID, &work.State, &work.CourseTitle, &work.LessonTitle, &work.OriginalResult, &work.OriginalScore, &work.RubricVersion, &work.SubmittedAt, &work.Reason, &work.ResponseText, &work.OriginalEvidenceRef); err != nil {
			return nil, "", err
		}
		result = append(result, work)
	}
	if err = rows.Err(); err != nil {
		return nil, "", err
	}
	if err = rows.Close(); err != nil {
		return nil, "", err
	}
	if err = academyAppealReviewerGrant(ctx, tx, actor); err != nil {
		return nil, "", err
	}
	if err = tx.Commit(); err != nil {
		return nil, "", err
	}
	if after != "" && len(result) == 0 {
		return nil, "", academy.ErrConflict
	}
	next := ""
	if len(result) > 100 {
		result = result[:100]
		last := result[len(result)-1]
		next = last.State + ":" + last.ID
	}
	return result, next, nil
}

// Preserve the existing store entry point while sharing the authoritative
// transaction/receipt with the signed HTTP route.
func (c *Checker) AcademyReviewAppeal(actor, appealID, decision, evidenceRef string) error {
	_, err := c.AcademyReviewAppealReceipt(actor, appealID, decision, evidenceRef)
	return err
}

func (c *Checker) AcademyReviewAppealReceipt(actor, appealID, decision, evidenceRef string) (academy.AppealReviewReceipt, error) {
	return c.academyReviewAppealReceipt(actor, appealID, "", decision, evidenceRef)
}

// The strict route binds the exact attempt displayed with the appeal. Both
// entry points delegate to the same existing independent-review owner.
func (c *Checker) AcademyReviewAppealReceiptExpected(actor, appealID, attemptID, decision, evidenceRef string) (academy.AppealReviewReceipt, error) {
	if !academyMediaUUID(attemptID) {
		return academy.AppealReviewReceipt{}, academy.ErrInvalid
	}
	return c.academyReviewAppealReceipt(actor, appealID, attemptID, decision, evidenceRef)
}
func (c *Checker) academyReviewAppealReceipt(actor, appealID, expectedAttempt, decision, evidenceRef string) (academy.AppealReviewReceipt, error) {
	var receipt academy.AppealReviewReceipt
	if actor == "" || appealID == "" {
		return receipt, academy.ErrInvalid
	}
	if decision != "UNDER_REVIEW" && decision != "UPHELD" && decision != "REJECTED" {
		return receipt, academy.ErrInvalid
	}
	evidenceRef = strings.TrimSpace(evidenceRef)
	if len([]rune(evidenceRef)) > 2000 || (decision != "UNDER_REVIEW" && evidenceRef == "") {
		return receipt, academy.ErrInvalid
	}
	ctx, cancel, tx, err := academyBegin(c)
	defer cancel()
	if err != nil {
		return receipt, err
	}
	defer tx.Rollback()
	if err = academyAppealReviewerGrant(ctx, tx, actor); err != nil {
		return receipt, err
	}
	var learner, author string
	var reviewer sql.NullString
	var resolved sql.NullTime
	err = tx.QueryRowContext(ctx, `SELECT ap.state,e.identity_id::text,c.author_id::text,
 ap.independent_reviewer_id::text,ap.id::text,ap.attempt_id::text,
 coalesce(ap.review_evidence_ref,''),ap.resolved_at
 FROM academy_assessment_appeals ap
 JOIN academy_attempts a ON a.id=ap.attempt_id
 JOIN academy_enrollments e ON e.id=a.enrollment_id
 JOIN academy_course_versions v ON v.id=e.version_id
 JOIN academy_courses c ON c.id=v.course_id
 WHERE ap.id=$1::uuid FOR UPDATE OF ap`, appealID).Scan(&receipt.State, &learner, &author, &reviewer, &receipt.ID, &receipt.AttemptID, &receipt.EvidenceRef, &resolved)
	if errors.Is(err, sql.ErrNoRows) {
		return academy.AppealReviewReceipt{}, academy.ErrNotFound
	}
	if err != nil {
		return academy.AppealReviewReceipt{}, err
	}
	// Recheck current account/grant after waiting for the canonical appeal row.
	if err = academyAppealReviewerGrant(ctx, tx, actor); err != nil {
		return academy.AppealReviewReceipt{}, err
	}
	if actor == learner || actor == author {
		return academy.AppealReviewReceipt{}, academy.ErrDenied
	}
	if reviewer.Valid && reviewer.String != actor {
		return academy.AppealReviewReceipt{}, academy.ErrNotFound
	}
	if expectedAttempt != "" && receipt.AttemptID != expectedAttempt {
		return academy.AppealReviewReceipt{}, academy.ErrConflict
	}
	// Recover only the exact persisted state and evidence after lost responses.
	if reviewer.Valid && reviewer.String == actor && receipt.State == decision && receipt.EvidenceRef == evidenceRef {
		if resolved.Valid {
			receipt.ResolvedAt = &resolved.Time
		}
		if err = tx.Commit(); err != nil {
			return academy.AppealReviewReceipt{}, err
		}
		return receipt, nil
	}
	if decision == "UNDER_REVIEW" && receipt.State != "SUBMITTED" || decision != "UNDER_REVIEW" && receipt.State != "UNDER_REVIEW" {
		return academy.AppealReviewReceipt{}, academy.ErrState
	}
	var resolution any
	if evidenceRef != "" {
		resolution = evidenceRef
	}
	err = tx.QueryRowContext(ctx, `UPDATE academy_assessment_appeals
 SET state=$2,independent_reviewer_id=$3::uuid,review_evidence_ref=$4,
 resolved_at=CASE WHEN $2 IN ('UPHELD','REJECTED') THEN now() ELSE NULL END
 WHERE id=$1::uuid RETURNING state,coalesce(review_evidence_ref,''),resolved_at`, appealID, decision, actor, resolution).Scan(&receipt.State, &receipt.EvidenceRef, &resolved)
	if err != nil {
		return academy.AppealReviewReceipt{}, err
	}
	if resolved.Valid {
		receipt.ResolvedAt = &resolved.Time
	}
	if err = academyEvent(ctx, tx, actor, "academy/appeal/"+appealID,
		"academy.assessment.appeal.reviewed", map[string]any{"decision": decision, "evidence_ref": evidenceRef}); err != nil {
		return academy.AppealReviewReceipt{}, err
	}
	if err = academyAppealReviewerGrant(ctx, tx, actor); err != nil {
		return academy.AppealReviewReceipt{}, err
	}
	if err = tx.Commit(); err != nil {
		return academy.AppealReviewReceipt{}, err
	}
	return receipt, nil
}
