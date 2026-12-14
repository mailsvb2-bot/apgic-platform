package payments

import (
	"context"
)

// ConfirmRefundNotificationWithGetState verifies two distinct bank signals
// against the original persisted Commerce order/payment. The caller must
// independently prove an approved, full, non-replayed canonical refund request
// under a database lock before committing refund receipt/effect/reversal.
// This method has NO rights or ledger side effects.
func (a *TBankAcquiring) ConfirmRefundNotificationWithGetState(
	ctx context.Context, signedNotification []byte, expected TBankCaptureExpectation,
) (TBankCapturedEvent, error) {
	webhook, err := a.VerifyRefundNotification(signedNotification, expected)
	if err != nil {
		return TBankCapturedEvent{}, ErrTBankCapture
	}
	state, err := a.GetRefundedState(ctx, expected)
	if err != nil || state != webhook {
		return TBankCapturedEvent{}, ErrTBankCapture
	}
	return webhook, nil
}

// VerifyRefundNotification authenticates bank-origin evidence without
// network access. It does not authorize or commit a financial effect.
func (a *TBankAcquiring) VerifyRefundNotification(raw []byte, expected TBankCaptureExpectation) (TBankCapturedEvent, error) {
	if a == nil || expected.TerminalKey != a.terminalKey {
		return TBankCapturedEvent{}, ErrTBankCapture
	}
	return VerifyTBankRefundedEvent(raw, a.password, expected)
}
