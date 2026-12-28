package runtimepostgres

import (
	"database/sql"
	"errors"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/academy"
)

// Read exact assigned reviewer receipt, including terminal state after it has
// left the queue. No writes or reassignment occur here.
func (c *Checker) AcademyReadAppealReviewReceipt(actor, appealID string) (academy.AppealReviewReceipt, error) {
	var receipt academy.AppealReviewReceipt
	if !academyMediaUUID(actor) || !academyMediaUUID(appealID) {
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
	var resolved sql.NullTime
	err = tx.QueryRowContext(ctx, `
 SELECT ap.id::text,ap.attempt_id::text,ap.state,COALESCE(ap.review_evidence_ref,''),ap.resolved_at
 FROM academy_assessment_appeals ap
 JOIN academy_attempts a ON a.id=ap.attempt_id
 JOIN academy_enrollments e ON e.id=a.enrollment_id
 JOIN academy_course_versions v ON v.id=e.version_id
 JOIN academy_courses c ON c.id=v.course_id
 WHERE ap.id=$1::uuid AND ap.independent_reviewer_id=$2::uuid AND e.identity_id<>$2::uuid AND c.author_id<>$2::uuid
 AND ap.state IN ('UNDER_REVIEW','UPHELD','REJECTED')
 AND NOT apgic_account_restricted(ap.independent_reviewer_id)
 AND NOT EXISTS(SELECT 1 FROM delete_account_requests d WHERE d.identity_id=ap.independent_reviewer_id AND d.state<>'REQUESTED')`,
		appealID, actor).Scan(&receipt.ID, &receipt.AttemptID, &receipt.State, &receipt.EvidenceRef, &resolved)
	if errors.Is(err, sql.ErrNoRows) {
		return receipt, academy.ErrNotFound
	}
	if err != nil {
		return receipt, err
	}
	if resolved.Valid {
		receipt.ResolvedAt = &resolved.Time
	}
	if err = academyAppealReviewerGrant(ctx, tx, actor); err != nil {
		return academy.AppealReviewReceipt{}, err
	}
	if err = tx.Commit(); err != nil {
		return academy.AppealReviewReceipt{}, err
	}
	return receipt, nil
}
