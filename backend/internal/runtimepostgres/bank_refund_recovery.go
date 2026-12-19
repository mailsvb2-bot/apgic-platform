package runtimepostgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/payments"
)

const refundRecoveryClaimSQL = `WITH due AS (
	SELECT q.refund_id FROM bank_refund_notification_recovery q
	WHERE q.retry_after<=clock_timestamp()
	ORDER BY q.retry_after,q.refund_id LIMIT 1 FOR UPDATE OF q SKIP LOCKED
), claimed AS (
	UPDATE bank_refund_notification_recovery q SET retry_after=clock_timestamp()+interval '5 minutes'
	FROM due WHERE q.refund_id=due.refund_id RETURNING q.refund_id,q.signed_payload
)
SELECT r.order_id::text,r.original_payment_attempt_id::text,r.provider_reference,q.signed_payload FROM claimed q
JOIN refund_requests r ON r.id=q.refund_id`

const captureRecoveryClaimSQL = `WITH due AS (
	SELECT q.attempt_id FROM bank_capture_notification_recovery q
	WHERE q.retry_after<=clock_timestamp()
	ORDER BY q.retry_after,q.attempt_id LIMIT 1 FOR UPDATE OF q SKIP LOCKED
), claimed AS (
	UPDATE bank_capture_notification_recovery q SET retry_after=clock_timestamp()+interval '5 minutes'
	FROM due WHERE q.attempt_id=due.attempt_id RETURNING q.attempt_id,q.signed_payload
)
SELECT p.order_id::text,p.id::text,COALESCE(p.provider_reference,''),q.signed_payload FROM claimed q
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
		var order, paymentAttempt, reference string
		var raw []byte
		err := c.db.QueryRowContext(attemptCtx, query).Scan(&order, &paymentAttempt, &reference, &raw)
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
		bank, err := c.BankForAttemptTerminal(attemptCtx, order, paymentAttempt, terminal)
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

// ObserveUnconfirmedBankRefunds checks the original bank without replaying Cancel.
// A positive readback is durable diagnostic evidence, not the signed webhook
// required by the existing refund writer and SQL receipt invariant.
func (c *Checker) ObserveUnconfirmedBankRefunds(ctx context.Context, limit int) (int, error) {
	if ctx == nil || c == nil || c.db == nil || limit < 1 || limit > 1000 {
		return 0, errors.New("invalid refund observation batch")
	}
	cycle, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	_, err := c.db.ExecContext(cycle, `INSERT INTO bank_refund_readback_schedule(refund_id)
		SELECT r.id FROM refund_requests r JOIN payment_attempts pa ON pa.id=r.original_payment_attempt_id
		JOIN payment_routing_decisions route ON route.id=pa.routing_decision_id
		JOIN payment_provider_config_versions cfg ON cfg.id=route.provider_config_id AND cfg.id=r.original_provider_config_id
		JOIN connector_instances ci ON ci.id=cfg.provider_instance_id
		WHERE r.state IN ('SENT','PENDING','AMBIGUOUS') AND r.updated_at<clock_timestamp()-interval '1 minute'
		AND r.provider_reference=pa.provider_reference AND r.provider_reference LIKE 'tbank/%'
		AND pa.state='SUCCEEDED' AND pa.order_id=r.order_id AND r.amount_minor=pa.amount_minor
		AND r.currency='RUB' AND pa.currency='RUB' AND ci.provider_kind='TBANK'
		AND route.selected_rail_code='APGIC_PAYMENT_PROVIDER' AND route.selected_method_code='BANK_CARD'
		AND NOT EXISTS(SELECT 1 FROM bank_refund_notification_recovery q WHERE q.refund_id=r.id)
		AND NOT EXISTS(SELECT 1 FROM bank_refund_readback_schedule q WHERE q.refund_id=r.id)
		ORDER BY r.updated_at,r.id LIMIT $1 ON CONFLICT DO NOTHING`, limit)
	if err != nil {
		return 0, err
	}
	var count int
	var cycleErr error
	for i := 0; i < limit; i++ {
		if cycle.Err() != nil {
			return count, errors.Join(cycleErr, cycle.Err())
		}
		attempt, stop := context.WithTimeout(cycle, 25*time.Second)
		var id, order, paymentAttempt, reference string
		var amount int64
		err = c.db.QueryRowContext(attempt, `WITH due AS (
			SELECT q.refund_id FROM bank_refund_readback_schedule q JOIN refund_requests r ON r.id=q.refund_id
			WHERE q.retry_after<=clock_timestamp() AND q.confirmed_at IS NULL AND r.state IN ('SENT','PENDING','AMBIGUOUS')
			AND NOT EXISTS(SELECT 1 FROM bank_refund_notification_recovery n WHERE n.refund_id=r.id)
			ORDER BY q.retry_after,q.refund_id LIMIT 1 FOR UPDATE OF q SKIP LOCKED
		), claimed AS (
			UPDATE bank_refund_readback_schedule q SET retry_after=clock_timestamp()+interval '5 minutes'
			FROM due WHERE q.refund_id=due.refund_id RETURNING q.refund_id
		)
		SELECT r.id::text,r.order_id::text,r.original_payment_attempt_id::text,r.provider_reference,r.amount_minor FROM claimed q
		JOIN refund_requests r ON r.id=q.refund_id`).Scan(&id, &order, &paymentAttempt, &reference, &amount)
		if errors.Is(err, sql.ErrNoRows) {
			stop()
			break
		}
		if err != nil {
			stop()
			return count, errors.Join(cycleErr, err)
		}
		terminal, payment, ok := academyParseTBankReference(reference)
		if !ok {
			stop()
			cycleErr = errors.Join(cycleErr, errors.New("invalid refund readback reference"))
			continue
		}
		bank, err := c.BankForAttemptTerminal(attempt, order, paymentAttempt, terminal)
		if err == nil {
			_, err = bank.GetRefundedState(attempt, payments.TBankCaptureExpectation{TerminalKey: terminal, OrderID: order, PaymentID: payment, AmountMinor: amount})
		}
		if err == nil {
			_, err = c.db.ExecContext(attempt, `UPDATE bank_refund_readback_schedule q SET confirmed_at=clock_timestamp()
				FROM refund_requests r WHERE r.id=q.refund_id AND q.refund_id=$1::uuid
				AND q.confirmed_at IS NULL AND r.provider_reference=$2 AND r.amount_minor=$3
				AND r.state IN ('SENT','PENDING','AMBIGUOUS')`, id, reference, amount)
		}
		stop()
		if err != nil {
			cycleErr = errors.Join(cycleErr, err)
			continue
		}
		count++
	}
	return count, cycleErr
}
