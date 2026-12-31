package academy

import "time"

// AuthorReport is a privacy-safe, author-scoped read model over the canonical
// Academy and Commerce records. It does not constitute a payout or net revenue.
type AuthorReport struct {
	IdentityID    string                  `json:"identity_id,omitempty"`
	Totals        *AuthorReportTotals     `json:"totals,omitempty"`
	NextCursor    string                  `json:"next_cursor,omitempty"`
	Courses       []CourseReport          `json:"courses"`
	GrossCaptures []CapturedGrossEvidence `json:"gross_captures"`
	RevenueState  string                  `json:"revenue_state"`
}

type AuthorReportTotals struct {
	CourseCount        int64 `json:"course_count"`
	Enrollments        int64 `json:"enrollments"`
	Completed          int64 `json:"completed"`
	ActiveAccess       int64 `json:"active_access"`
	PendingAssessments int64 `json:"pending_assessments"`
	PassedAssessments  int64 `json:"passed_assessments"`
}

type CourseReport struct {
	CourseID           string `json:"course_id"`
	Title              string `json:"title"`
	Enrollments        int64  `json:"enrollments"`
	Completed          int64  `json:"completed"`
	ActiveAccess       int64  `json:"active_access"`
	PendingAssessments int64  `json:"pending_assessments"`
	PassedAssessments  int64  `json:"passed_assessments"`
}

// CapturedGrossEvidence is sourced from canonical captured Store transactions
// with a matching immutable order.product_id, not from client assertions.
// It is gross payment volume, NOT net revenue, author royalties or a payout.
// ActiveCount/ActiveGrossMinor are the historical captured orders linked
// to an ACTIVE/COMPLETED Academy enrollment whose canonical entitlement is
// still valid at read time. A paid but not yet enrolled learner, or a revoked
// enrollment with an otherwise active entitlement, is not counted here.
// They are NOT refund amounts, settled receipts, commission-adjusted income
// or payout.
type CapturedGrossEvidence struct {
	CourseID           string `json:"course_id"`
	Currency           string `json:"currency"`
	CapturedCount      int64  `json:"captured_count"`
	CapturedGrossMinor int64  `json:"captured_gross_minor"`
	ActiveCount        int64  `json:"active_count"`
	ActiveGrossMinor   int64  `json:"active_gross_minor"`
}

const RevenueGrossOnly = "GROSS_CAPTURED_ONLY_NO_REFUND_COMMISSION_OR_PAYOUT_RECONCILIATION"

// SellerBankOrderHistory is direct-bank course sales only (store purchases
// remain in the existing verified gross report). No buyer identities, bank
// references, logs, payment URLs or fiscal payloads enter this projection.
type SellerBankOrderHistory struct {
	IdentityID string            `json:"identity_id"`
	Scope      string            `json:"scope"`
	ObservedAt time.Time         `json:"observed_at"`
	Orders     []SellerBankOrder `json:"orders"`
	NextCursor string            `json:"next_cursor,omitempty"`
}
type SellerBankOrder struct {
	OrderID                 string     `json:"order_id"`
	CourseID                string     `json:"course_id"`
	CourseTitle             string     `json:"course_title"`
	OrderedAt               time.Time  `json:"ordered_at"`
	Currency                string     `json:"currency"`
	AmountMinor             int64      `json:"amount_minor"`
	OrderCommissionMinor    int64      `json:"order_commission_minor"`
	CommissionPolicyVersion string     `json:"commission_policy_version"`
	PaymentState            string     `json:"payment_state"`
	CapturedMinor           *int64     `json:"captured_minor,omitempty"`
	CapturedAt              *time.Time `json:"captured_at,omitempty"`
	RefundState             string     `json:"refund_state"`
	VerifiedRefundMinor     *int64     `json:"verified_refund_minor,omitempty"`
	RefundConfirmedAt       *time.Time `json:"refund_confirmed_at,omitempty"`
	RequiresReconciliation  bool       `json:"requires_reconciliation"`
	FiscalReceiptState      string     `json:"fiscal_receipt_state"`
	PayoutState             string     `json:"payout_state"`
}

const SellerDirectBankScope = "ACADEMY_DIRECT_BANK"
const CoursePayoutNotVerified = "NOT_VERIFIED"
