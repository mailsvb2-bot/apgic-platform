package academy

import "time"

// BankOrderStatus is a read-only canonical Commerce projection for a signed
// buyer. It carries no PSP secrets or payment redirect and cannot grant rights.
type BankOrderNotice struct {
	ID            string    `json:"id"`
	Purpose       string    `json:"purpose"`
	CreatedAt     time.Time `json:"created_at"`
	DeliveryState string    `json:"delivery_state"`
}

type BankOrderStatus struct {
	OrderID                string            `json:"order_id"`
	CourseID               string            `json:"course_id"`
	CourseTitle            string            `json:"course_title"`
	OrderedAt              time.Time         `json:"ordered_at"`
	NextAction             string            `json:"next_action"`
	AmountMinor            int64             `json:"amount_minor"`
	Currency               string            `json:"currency"`
	PaymentState           string            `json:"payment_state"`
	HasProviderReference   bool              `json:"provider_reference_recorded"`
	EntitlementActive      bool              `json:"entitlement_active"`
	EntitlementID          string            `json:"entitlement_id,omitempty"`
	RefundID               string            `json:"refund_id,omitempty"`
	RefundState            string            `json:"refund_state,omitempty"`
	RequiresReconciliation bool              `json:"requires_reconciliation"`
	RefundVerified         bool              `json:"refund_verified"`
	FiscalReceiptState     string            `json:"fiscal_receipt_state"`
	Notices                []BankOrderNotice `json:"notices"`
}

// History includes terminal orders explicitly; it is not an entitlement source.
type BankOrderHistory struct {
	IdentityID string            `json:"identity_id"`
	Orders     []BankOrderStatus `json:"orders"`
	NextCursor string            `json:"next_cursor,omitempty"`
}

// A CREATED attempt can continue only through the existing guarded checkout.
// A lost SENT/PENDING redirect is never reconstructed or used to retry Init.
func BankOrderNextAction(row BankOrderStatus) string {
	switch {
	case row.RefundState == "SUCCEEDED" && row.RefundVerified:
		return "REFUNDED"
	case row.RefundState == "SUCCEEDED":
		return "RECONCILE"
	case row.RefundState == "REQUESTED" || row.RefundState == "SENT" || row.RefundState == "PENDING" || row.RefundState == "AMBIGUOUS":
		return "WAIT_REFUND"
	case row.PaymentState == "SUCCEEDED" && row.EntitlementActive:
		return "OPEN_COURSE"
	case row.RequiresReconciliation:
		return "RECONCILE"
	case row.PaymentState == "CREATED" && !row.HasProviderReference:
		return "CONTINUE_CHECKOUT"
	case row.PaymentState == "SUCCEEDED":
		return "WAIT_ACCESS"
	case row.PaymentState == "FAILED_TERMINAL":
		return "PAYMENT_FAILED"
	default:
		return "CHECK_STATUS"
	}
}

// A signed PSP webhook receipt and a fiscalization request are not a fiscal
// document. No verified fiscal-document registry is available for this owner.
const FiscalReceiptNotVerified = "NOT_VERIFIED"
