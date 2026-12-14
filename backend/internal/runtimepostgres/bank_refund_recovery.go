package runtimepostgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

const refundRecoveryClaimSQL = `WITH due AS (
	SELECT q.refund_id FROM bank_refund_notification_recovery q
	WHERE q.retry_after<=clock_timestamp()
	ORDER BY q.retry_after,q.refund_id LIMIT 1 FOR UPDATE OF q SKIP LOCKED
), claimed AS (
	UPDATE bank_refund_notification_recovery q SET retry_after=clock_timestamp()+interval '5 minutes'
	FROM due WHERE q.refund_id=due.refund_id RETURNING q.refund_id,q.signed_payload
)
SELECT r.order_id::text,r.provider_reference,q.signed_payload FROM claimed q
JOIN refund_requests r ON r.id=q.refund_id`

const captureRecoveryClaimSQL = `WITH due AS (
	SELECT q.attempt_id FROM bank_capture_notification_recovery q
	WHERE q.retry_after<=clock_timestamp()
	ORDER BY q.retry_after,q.attempt_id LIMIT 1 FOR UPDATE OF q SKIP LOCKED
), claimed AS (
	UPDATE bank_capture_notification_recovery q SET retry_after=clock_timestamp()+interval '5 minutes'
	FROM due WHERE q.attempt_id=due.attempt_id RETURNING q.attempt_id,q.signed_payload
)
SELECT p.order_id::text,COALESCE(p.provider_reference,''),q.signed_payload FROM claimed q
JOIN payment_attempts p ON p.id=q.attempt_id`

// RecoverBankRefundNotifications replays signed evidence, never Cancel.
func (c *Checker) RecoverBankRefundNotifications(ctx context.Context, limit int) (int, error) {
	return c.recoverBankNotifications(ctx, limit, true)
}

// RecoverBankCaptureNotifications replays signed evidence, never Init.
func (c *Checker) RecoverBankCaptureNotifications(ctx context.Context, limit int) (int, error) {
	return c.recoverBankNotifications(ctx, limit, false)
}

// Claim immediately before each bounded attempt, not an entire batch whose
// lease could expire while earlier remote calls are still running.
func (c *Checker) recoverBankNotifications(ctx context.Context, limit int, refund bool) (int, error) {
	if ctx == nil || c == nil || c.db == nil || limit < 1 || limit > 1000 {
		return 0, errors.New("invalid bank recovery batch")
	}
	query := captureRecoveryClaimSQL
	if refund {
		query = refundRecoveryClaimSQL
	}
	var count int
	var cycleErr error
	cycleCtx, stop := context.WithTimeout(ctx, 2*time.Minute)
	defer stop()
	for i := 0; i < limit; i++ {
		if cycleCtx.Err() != nil {
			return count, errors.Join(cycleErr, cycleCtx.Err())
		}
		attemptCtx, cancel := context.WithTimeout(cycleCtx, 25*time.Second)
		var order, reference string
		var raw []byte
		err := c.db.QueryRowContext(attemptCtx, query).Scan(&order, &reference, &raw)
		if errors.Is(err, sql.ErrNoRows) {
			cancel()
			break
		}
		if err != nil {
			cancel()
			return count, errors.Join(cycleErr, err)
		}
		terminal, _, ok := academyParseTBankReference(reference)
		if !refund && reference == "" {
			var selector struct {
				Terminal string `json:"TerminalKey"`
			}
			if json.Unmarshal(raw, &selector) == nil && selector.Terminal != "" {
				terminal, ok = selector.Terminal, true
			}
		}
		if !ok {
			cancel()
			cycleErr = errors.Join(cycleErr, errors.New("invalid recovery provider reference"))
			continue
		}
		bank, err := c.BankForOrderTerminal(attemptCtx, order, terminal)
		if err == nil {
			if refund {
				err = c.AcademyCommitBankRefund(attemptCtx, order, raw, bank)
			} else {
				_, err = c.AcademyCommitBankCapture(attemptCtx, order, raw, bank)
			}
		}
		cancel()
		if err != nil {
			cycleErr = errors.Join(cycleErr, err)
			continue
		}
		count++
	}
	return count, cycleErr
}
