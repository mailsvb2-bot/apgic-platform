package finance

import (
	"errors"
	"time"
)

const CaptureReadbackAction = "finance.capture.readback"
const CaptureObservationRequestAction = "finance.capture.observation.request"

var ErrCaptureAttemptNotFound = errors.New("bank capture attempt not found")

// CaptureReadback is an exact local evidence snapshot, not a fresh bank request
// or a payment authorization. Historical GetState observations do not prove
// signed capture. No provider credentials or callback contents leave storage.
type CaptureReadback struct {
	OperatorIdentityID         string     `json:"operator_identity_id"`
	LastOperatorRequestAt      *time.Time `json:"last_operator_request_at,omitempty"`
	LastOperatorRequestOutcome string     `json:"last_operator_request_outcome,omitempty"`
	ObservationScheduleState   string     `json:"observation_schedule_state"`
	AttemptID                  string     `json:"attempt_id"`
	OrderID                    string     `json:"order_id"`
	AttemptState               string     `json:"attempt_state"`
	ObservedAt                 time.Time  `json:"observed_at"`
	AmountMinor                int64      `json:"amount_minor"`
	Currency                   string     `json:"currency"`
	CaptureProof               string     `json:"capture_proof"`
	CapturedAt                 *time.Time `json:"captured_at,omitempty"`
	RecoveryReceivedAt         *time.Time `json:"recovery_received_at,omitempty"`
	ObservationStatus          string     `json:"observation_status"`
	BankObservedConfirmedAt    *time.Time `json:"bank_observed_confirmed_at,omitempty"`
	ObservationAttempts        int        `json:"observation_attempts"`
	RetryAfter                 *time.Time `json:"retry_after,omitempty"`
}
