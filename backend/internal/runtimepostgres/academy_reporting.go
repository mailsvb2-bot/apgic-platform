package runtimepostgres

import (
	"database/sql"
	"errors"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/academy"
)

// Keep the author's actionable metrics aligned with the same captured Commerce
// entitlement gate as learner access. Historical enrollments and graded work
// remain counted, but revoked enrollment cannot inflate active access or the
// instructor's pending grading queue.
const academyAuthorCourseMetricsSelect = `SELECT c.id::text, c.title,
 COUNT(DISTINCT e.id) AS enrollments,
 COUNT(DISTINCT e.id) FILTER (WHERE e.state='COMPLETED') AS completed,
 COUNT(DISTINCT e.id) FILTER (
   WHERE e.state IN ('ACTIVE','COMPLETED')
     AND academy_entitlement_is_active(e.entitlement_id)) AS active_access,
 COUNT(DISTINCT a.id) FILTER (
   WHERE a.result='PENDING' AND e.state='ACTIVE'
     AND academy_entitlement_is_active(e.entitlement_id)) AS pending_assessments,
 COUNT(DISTINCT a.id) FILTER (WHERE a.result='PASSED') AS passed_assessments
 FROM academy_courses c
 LEFT JOIN academy_course_versions v ON v.course_id=c.id
 LEFT JOIN academy_enrollments e ON e.version_id=v.id
 LEFT JOIN academy_attempts a ON a.enrollment_id=e.id
 WHERE c.author_id=$1::uuid`

const academyAuthorCourseMetricsGroup = ` GROUP BY c.id,c.title,c.created_at`

// The unpaged canonical query is executable on its own. The paged read adds
// its owner-scoped cursor predicate before grouping, using the same metrics.
const academyAuthorCourseMetricsQuery = academyAuthorCourseMetricsSelect + academyAuthorCourseMetricsGroup

// Captured payments and current enrolled access are distinct. A terminal
// Academy enrollment must not appear actionable merely because its original
// Commerce entitlement remains active. An unenrolled purchase stays in gross.
const academyAuthorCapturedGrossQuery = `SELECT c.id::text, o.currency,
	 COUNT(sv.id), COALESCE(SUM(o.amount_minor),0),
	 COUNT(sv.id) FILTER (WHERE academy_entitlement_is_active(ent.id)
	   AND EXISTS (
	     SELECT 1 FROM academy_enrollments e
	     JOIN academy_course_versions v ON v.id=e.version_id
	     WHERE v.course_id=c.id AND e.entitlement_id=ent.id
	       AND e.state IN ('ACTIVE','COMPLETED')
	   )),
	 COALESCE(SUM(o.amount_minor) FILTER (WHERE academy_entitlement_is_active(ent.id)
	   AND EXISTS (
	     SELECT 1 FROM academy_enrollments e
	     JOIN academy_course_versions v ON v.id=e.version_id
	     WHERE v.course_id=c.id AND e.entitlement_id=ent.id
	       AND e.state IN ('ACTIVE','COMPLETED')
	   )),0)
	 FROM academy_courses c
	 JOIN store_transaction_verifications sv ON sv.product_ref=c.product_id::text
	 JOIN store_entitlements ent ON ent.verification_id=sv.id
	   AND ent.identity_id=sv.identity_id AND ent.product_ref=sv.product_ref
	 JOIN orders o ON o.id=sv.order_id AND o.product_id=c.product_id
	 JOIN payment_attempts pa ON pa.id=sv.payment_attempt_id
	   AND pa.order_id=o.id AND pa.state='SUCCEEDED'
	   AND pa.amount_minor=o.amount_minor AND pa.currency=o.currency
	 JOIN payment_effects pe ON pe.id=sv.payment_effect_id
	   AND pe.attempt_id=pa.id AND pe.effect_kind='CAPTURED'
	   AND pe.ledger_entry_id=sv.ledger_entry_id
	 JOIN ledger_entries le ON le.id=sv.ledger_entry_id
	   AND le.provider_evidence_ref=pe.provider_evidence_ref
	 WHERE c.author_id=$1::uuid
	 GROUP BY c.id,o.currency ORDER BY c.id,o.currency`

// AcademyAuthorReport reads only the signed author's own courses. Financial
// amounts are verified gross captures for the exact order product, not income.
// A read-only repeatable-read transaction keeps metrics and captures coherent.
func (c *Checker) AcademyAuthorReport(author string) (academy.AuthorReport, error) {
	return c.AcademyAuthorReportPage(author, "", 100)
}

// AcademyAuthorReportPage returns exact full teaching totals and a bounded course page.
// Both are derived from the same existing author-owned metric projection and snapshot.
func (c *Checker) AcademyAuthorReportPage(author, after string, limit int) (academy.AuthorReport, error) {
	if c == nil || c.db == nil {
		return academy.AuthorReport{}, academy.ErrUnavailable
	}
	if !academyMediaUUID(author) || (after != "" && !academyMediaUUID(after)) || limit < 1 || limit > 100 {
		return academy.AuthorReport{}, academy.ErrInvalid
	}
	ctx, cancel := academyContext()
	defer cancel()
	tx, err := c.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return academy.AuthorReport{}, err
	}
	defer tx.Rollback()

	var allowed bool
	err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM identities i WHERE id=$1::uuid AND NOT apgic_account_restricted(i.id) AND NOT EXISTS(SELECT 1 FROM delete_account_requests d WHERE d.identity_id=i.id AND d.state<>'REQUESTED'))`, author).Scan(&allowed)
	if err != nil {
		return academy.AuthorReport{}, err
	}
	if !allowed {
		return academy.AuthorReport{}, academy.ErrDenied
	}
	if after != "" {
		if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM academy_courses WHERE id=$2::uuid AND author_id=$1::uuid)`, author, after).Scan(&allowed); err != nil {
			return academy.AuthorReport{}, err
		}
		if !allowed {
			return academy.AuthorReport{}, academy.ErrNotFound
		}
	}
	totals := academy.AuthorReportTotals{}
	err = tx.QueryRowContext(ctx, `SELECT count(*),coalesce(sum(enrollments),0),coalesce(sum(completed),0),coalesce(sum(active_access),0),coalesce(sum(pending_assessments),0),coalesce(sum(passed_assessments),0) FROM (`+academyAuthorCourseMetricsQuery+`) all_owned`, author).Scan(&totals.CourseCount, &totals.Enrollments, &totals.Completed, &totals.ActiveAccess, &totals.PendingAssessments, &totals.PassedAssessments)
	if err != nil {
		return academy.AuthorReport{}, err
	}
	report := academy.AuthorReport{
		IdentityID: author, Totals: &totals,
		Courses:       []academy.CourseReport{},
		GrossCaptures: []academy.CapturedGrossEvidence{},
		RevenueState:  academy.RevenueGrossOnly,
	}
	rows, err := tx.QueryContext(ctx, academyAuthorCourseMetricsSelect+` AND ($2='' OR (c.created_at,c.id)<(SELECT a.created_at,a.id FROM academy_courses a WHERE a.id=NULLIF($2,'')::uuid AND a.author_id=$1::uuid))`+academyAuthorCourseMetricsGroup+` ORDER BY c.created_at DESC,c.id DESC LIMIT $3`, author, after, limit+1)
	if err != nil {
		return academy.AuthorReport{}, err
	}
	for rows.Next() {
		var item academy.CourseReport
		if err = rows.Scan(&item.CourseID, &item.Title, &item.Enrollments,
			&item.Completed, &item.ActiveAccess, &item.PendingAssessments,
			&item.PassedAssessments); err != nil {
			rows.Close()
			return academy.AuthorReport{}, err
		}
		report.Courses = append(report.Courses, item)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return academy.AuthorReport{}, err
	}
	rows.Close()
	if len(report.Courses) > limit {
		report.Courses = report.Courses[:limit]
		report.NextCursor = report.Courses[limit-1].CourseID
	}

	// An entitlement product_ref alone is not proof of a course sale. Require
	// the immutable canonical order's product_id to match the course product.
	// Each store verification and entitlement is unique, so no JOIN multiplication.
	// Report historical captured gross alongside currently enrolled, entitled
	// access. Never subtract this subset from gross and call it a refund or net
	// author income. Canonical Finance owns all monetary reconciliation.
	rows, err = tx.QueryContext(ctx, academyAuthorCapturedGrossQuery, author)
	if err != nil {
		return academy.AuthorReport{}, err
	}
	for rows.Next() {
		var item academy.CapturedGrossEvidence
		if err = rows.Scan(&item.CourseID, &item.Currency, &item.CapturedCount, &item.CapturedGrossMinor,
			&item.ActiveCount, &item.ActiveGrossMinor); err != nil {
			rows.Close()
			return academy.AuthorReport{}, err
		}
		report.GrossCaptures = append(report.GrossCaptures, item)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return academy.AuthorReport{}, err
	}
	rows.Close()
	if err = tx.Commit(); err != nil {
		return academy.AuthorReport{}, err
	}
	return report, nil
}

// Academy seller history requires both the original commercial ownership
// snapshot and current owner authorization. An author role or buyer cookie
// alone is not permission to read individual commercial orders.
const academySellerDirectOrderFrom = ` FROM orders o
 JOIN academy_courses course ON o.offer_ref='academy/course/'||course.id::text AND course.product_id=o.product_id
 JOIN products p ON p.id=o.product_id`
const academySellerDirectOrderWhere = ` WHERE course.author_id=$1::uuid AND o.booking_id IS NULL AND o.direct_buyer_identity_id IS NOT NULL
 AND o.product_owner_ref=lower(p.owner_type)||'/'||p.owner_id::text
 AND o.commercial_owner_ref=o.product_owner_ref AND p.commercial_owner_ref=o.commercial_owner_ref
 AND ((p.owner_type='IDENTITY' AND p.owner_id=$1::uuid) OR
 (p.owner_type='ORGANIZATION' AND EXISTS(SELECT 1 FROM organization_ownerships owner
 JOIN organizations org ON org.id=owner.organization_id AND org.status='ACTIVE'
 JOIN organization_memberships member ON member.organization_id=org.id AND member.identity_id=owner.identity_id
 WHERE owner.organization_id=p.owner_id AND owner.identity_id=$1::uuid
 AND owner.status='ACTIVE' AND member.status='ACTIVE')))`

// AcademySellerBankHistory is a bounded stable read-only page from the same
// canonical direct-bank evidence used by buyer status. No payout calculation,
// bank calls, fiscal receipt fabrication, or payment state writes occur.
func (c *Checker) AcademySellerBankHistory(author, cursor string, limit int) (academy.SellerBankOrderHistory, error) {
	var out academy.SellerBankOrderHistory
	if !academyMediaUUID(author) || (cursor != "" && !academyMediaUUID(cursor)) || limit < 1 || limit > 50 {
		return out, academy.ErrInvalid
	}
	if c == nil || c.db == nil {
		return out, academy.ErrUnavailable
	}
	ctx, cancel := academyContext()
	defer cancel()
	tx, err := c.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	var allowed bool
	err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM identities WHERE id=$1::uuid) AND NOT apgic_account_restricted($1::uuid)
 AND NOT EXISTS(SELECT 1 FROM delete_account_requests WHERE identity_id=$1::uuid AND state<>'REQUESTED')`, author).Scan(&allowed)
	if err != nil {
		return out, err
	}
	if !allowed {
		return out, academy.ErrDenied
	}
	var before *time.Time
	if cursor != "" {
		var moment time.Time
		err = tx.QueryRowContext(ctx, `SELECT o.captured_at`+academySellerDirectOrderFrom+academyDirectAttemptJoin+academySellerDirectOrderWhere+` AND o.id=$2::uuid`, author, cursor).Scan(&moment)
		if errors.Is(err, sql.ErrNoRows) {
			return out, academy.ErrNotFound
		}
		if err != nil {
			return out, err
		}
		before = &moment
	}
	out = academy.SellerBankOrderHistory{IdentityID: author, Scope: academy.SellerDirectBankScope, Orders: []academy.SellerBankOrder{}}
	if err = tx.QueryRowContext(ctx, `SELECT transaction_timestamp()`).Scan(&out.ObservedAt); err != nil {
		return out, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT o.id::text,course.id::text,course.title,o.captured_at,o.currency,o.amount_minor,o.commission_minor,o.commission_policy_version,
 pa.state,pa.provider_reference IS NOT NULL,capture.amount_minor,capture.occurred_at,coalesce(refund.state,'NOT_REQUESTED'),reversal.amount_minor,reversal.occurred_at`+
		academySellerDirectOrderFrom+academyDirectAttemptJoin+academyDirectCaptureJoin+academyDirectRefundJoin+academySellerDirectOrderWhere+`
 AND ($2::timestamptz IS NULL OR (o.captured_at,o.id)<($2::timestamptz,NULLIF($3,'')::uuid)) ORDER BY o.captured_at DESC,o.id DESC LIMIT $4`, author, before, cursor, limit+1)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var row academy.SellerBankOrder
		var providerRef bool
		if err = rows.Scan(&row.OrderID, &row.CourseID, &row.CourseTitle, &row.OrderedAt, &row.Currency, &row.AmountMinor, &row.OrderCommissionMinor, &row.CommissionPolicyVersion,
			&row.PaymentState, &providerRef, &row.CapturedMinor, &row.CapturedAt, &row.RefundState, &row.VerifiedRefundMinor, &row.RefundConfirmedAt); err != nil {
			return out, err
		}
		row.RequiresReconciliation = (row.PaymentState == "SUCCEEDED" && row.CapturedMinor == nil) || (row.RefundState == "SUCCEEDED" && row.VerifiedRefundMinor == nil) || row.PaymentState == "AMBIGUOUS" || (row.PaymentState == "SENT" && !providerRef) || row.RefundState == "SENT" || row.RefundState == "PENDING" || row.RefundState == "AMBIGUOUS"
		row.FiscalReceiptState = academy.FiscalReceiptNotVerified
		row.PayoutState = academy.CoursePayoutNotVerified
		out.Orders = append(out.Orders, row)
	}
	if err = rows.Err(); err != nil {
		return out, err
	}
	rows.Close()
	if len(out.Orders) > limit {
		out.Orders = out.Orders[:limit]
		out.NextCursor = out.Orders[limit-1].OrderID
	}
	if err = tx.Commit(); err != nil {
		return out, err
	}
	return out, nil
}
