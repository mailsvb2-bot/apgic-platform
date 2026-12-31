package runtimepostgres

import (
	"context"
	"database/sql"
	"errors"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/academy"
)

// This readback uses the canonical captured order, refund evidence and the
// existing enrollment's immutable entitlement. Catalog publication, price and
// later versions do not change the original receipt.
func academyHistoricalPurchasedEnrollment(ctx context.Context, tx *sql.Tx, actor, courseID, orderID, entitlementID, versionID string) (academy.Enrollment, error) {
	var allowed bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM store_entitlements t
 JOIN academy_courses c ON c.product_id::text=t.product_ref
 JOIN orders o ON o.product_id=c.product_id AND o.offer_ref='academy/course/'||c.id::text
 `+academyDirectAttemptJoin+academyDirectCaptureJoin+academyDirectRefundJoin+`
 WHERE t.id=$4::uuid AND t.identity_id=$1::uuid AND c.id=$2::uuid AND o.id=$3::uuid
 AND o.direct_buyer_identity_id=t.identity_id AND o.booking_id IS NULL
 AND t.kind<>'FREE' AND academy_entitlement_is_active(t.id)
 AND capture.verification_id=t.verification_id AND pa.state='SUCCEEDED'
 AND coalesce(refund.state,'') NOT IN ('REQUESTED','SENT','PENDING','AMBIGUOUS','SUCCEEDED')
 AND NOT apgic_account_restricted(t.identity_id)
 AND NOT EXISTS(SELECT 1 FROM delete_account_requests d WHERE d.identity_id=t.identity_id AND d.state<>'REQUESTED'))`,
		actor, courseID, orderID, entitlementID).Scan(&allowed)
	if err != nil {
		return academy.Enrollment{}, err
	}
	if !allowed {
		return academy.Enrollment{}, academy.ErrEntitlement
	}
	rows, err := tx.QueryContext(ctx, `SELECT e.id::text,e.version_id::text,e.state,e.enrolled_at,e.completed_at
 FROM academy_enrollments e JOIN academy_course_versions v ON v.id=e.version_id
 WHERE e.identity_id=$1::uuid AND v.course_id=$2::uuid AND e.entitlement_id=$3::uuid
 AND (NULLIF($4,'') IS NULL OR e.version_id=NULLIF($4,'')::uuid)
 ORDER BY e.id LIMIT 2`, actor, courseID, entitlementID, versionID)
	if err != nil {
		return academy.Enrollment{}, err
	}
	defer rows.Close()
	var e academy.Enrollment
	if !rows.Next() {
		if err = rows.Err(); err != nil {
			return e, err
		}
		return e, academy.ErrNotFound
	}
	if err = rows.Scan(&e.ID, &e.VersionID, &e.State, &e.EnrolledAt, &e.CompletedAt); err != nil {
		return academy.Enrollment{}, err
	}
	if rows.Next() {
		return academy.Enrollment{}, academy.ErrConflict
	}
	if err = rows.Err(); err != nil {
		return academy.Enrollment{}, err
	}
	if e.State != "ACTIVE" && e.State != "COMPLETED" {
		return academy.Enrollment{}, academy.ErrState
	}
	e.CourseID, e.EntitlementID, e.IdentityID, e.AccessState = courseID, entitlementID, actor, "ACTIVE"
	return e, nil
}

func (c *Checker) AcademyEnrollPurchasedVersion(actor, courseID, orderID, entitlementID, versionID string) (academy.Enrollment, error) {
	if !academyMediaUUID(actor) || !academyMediaUUID(courseID) || !academyMediaUUID(orderID) || !academyMediaUUID(entitlementID) || !academyMediaUUID(versionID) {
		return academy.Enrollment{}, academy.ErrInvalid
	}
	return c.academyEnroll(actor, courseID, orderID, entitlementID, versionID, false)
}
func (c *Checker) AcademyReadPurchasedEnrollmentVersion(actor, courseID, orderID, entitlementID, versionID string) (academy.Enrollment, error) {
	if !academyMediaUUID(actor) || !academyMediaUUID(courseID) || !academyMediaUUID(orderID) || !academyMediaUUID(entitlementID) || !academyMediaUUID(versionID) {
		return academy.Enrollment{}, academy.ErrInvalid
	}
	return c.academyEnroll(actor, courseID, orderID, entitlementID, versionID, true)
}

func academyRequireCurrentPurchasedVersion(ctx context.Context, tx *sql.Tx, courseID, versionID string) error {
	var locked string
	err := tx.QueryRowContext(ctx, `SELECT id::text FROM academy_courses WHERE id=$1::uuid FOR UPDATE`, courseID).Scan(&locked)
	if errors.Is(err, sql.ErrNoRows) {
		return academy.ErrNotFound
	}
	if err != nil {
		return err
	}
	var latest string
	err = tx.QueryRowContext(ctx, `SELECT id::text FROM academy_course_versions WHERE course_id=$1::uuid AND state='PUBLISHED' ORDER BY version_no DESC LIMIT 1`, courseID).Scan(&latest)
	if errors.Is(err, sql.ErrNoRows) || err == nil && latest != versionID {
		return academy.ErrConflict
	}
	return err
}
