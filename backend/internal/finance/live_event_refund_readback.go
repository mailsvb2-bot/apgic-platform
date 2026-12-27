package finance

import (
	"errors"
	"time"
)

const LiveEventRefundReadbackAction = "finance.live_event_refund.readback"

var ErrLiveEventRefundNotFound = errors.New("live event refund not found")

// LiveEventRefundReadback is local evidence only, not a financial instruction.
type LiveEventRefundReadback struct {
	OperatorIdentityID     string     `json:"operator_identity_id"`
	RefundID               string     `json:"refund_id"`
	OrderID                string     `json:"order_id"`
	AttemptID              string     `json:"attempt_id"`
	EventID                string     `json:"event_id"`
	HoldID                 string     `json:"hold_id"`
	RefundState            string     `json:"refund_state"`
	Policy                 string     `json:"policy"`
	AmountMinor            int64      `json:"amount_minor"`
	Currency               string     `json:"currency"`
	ObservedAt             time.Time  `json:"observed_at"`
	CapturedMinor          *int64     `json:"captured_minor,omitempty"`
	RefundProof            string     `json:"refund_proof"`
	VerifiedRefundMinor    *int64     `json:"verified_refund_minor,omitempty"`
	VerifiedRefundAt       *time.Time `json:"verified_refund_at,omitempty"`
	RecoveryReceivedAt     *time.Time `json:"recovery_received_at,omitempty"`
	ObservationStatus      string     `json:"observation_status"`
	BankObservedRefundedAt *time.Time `json:"bank_observed_refunded_at,omitempty"`
	RetryAfter             *time.Time `json:"retry_after,omitempty"`
}
