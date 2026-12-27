package runtimepostgres

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/payments"
)

const captureReadbackEligibleSQL = ` FROM payment_attempts pa
 JOIN payment_routing_decisions route ON route.id=pa.routing_decision_id
 JOIN payment_provider_config_versions cfg ON cfg.id=route.provider_config_id
 JOIN connector_instances ci ON ci.id=cfg.provider_instance_id
 WHERE pa.state IN ('SENT','PENDING','AMBIGUOUS') AND pa.updated_at<clock_timestamp()-interval '1 minute'
 AND pa.provider_reference LIKE 'tbank/%' AND pa.currency='RUB'
 AND ci.provider_kind='TBANK' AND ci.capability_class='PAYMENT_PROVIDER'
 AND route.selected_rail_code='APGIC_PAYMENT_PROVIDER' AND route.selected_method_code='BANK_CARD'
 AND NOT EXISTS(SELECT 1 FROM bank_capture_notification_recovery n WHERE n.attempt_id=pa.id)
`

const captureReadbackSeedSQL = `INSERT INTO bank_capture_readback_schedule(attempt_id) SELECT pa.id ` + captureReadbackEligibleSQL + `
 AND NOT EXISTS(SELECT 1 FROM bank_capture_readback_schedule q WHERE q.attempt_id=pa.id)
 ORDER BY pa.updated_at,pa.id LIMIT $1 ON CONFLICT DO NOTHING`

const captureReadbackSeedExactSQL = `INSERT INTO bank_capture_readback_schedule(attempt_id) SELECT pa.id ` + captureReadbackEligibleSQL + `
 AND pa.id=$1::uuid ON CONFLICT DO NOTHING`

const captureReadbackClaimSQL = `WITH due AS (
 SELECT q.attempt_id FROM bank_capture_readback_schedule q JOIN payment_attempts pa ON pa.id=q.attempt_id
 WHERE q.retry_after<=clock_timestamp() AND q.confirmed_at IS NULL AND q.attempts<12
 AND pa.state IN ('SENT','PENDING','AMBIGUOUS') AND pa.provider_reference LIKE 'tbank/%'
 AND pa.currency='RUB' AND NOT EXISTS(SELECT 1 FROM bank_capture_notification_recovery n WHERE n.attempt_id=pa.id)
 ORDER BY q.retry_after,q.attempt_id LIMIT 1 FOR UPDATE OF q SKIP LOCKED
 ), claimed AS (
 UPDATE bank_capture_readback_schedule q SET attempts=q.attempts+1,last_result='CHECKING',
 retry_after=clock_timestamp()+make_interval(mins=>LEAST(60,5*(1<<LEAST(q.attempts,4))))
 FROM due WHERE q.attempt_id=due.attempt_id RETURNING q.attempt_id,q.attempts
 )
 SELECT p.order_id::text,p.id::text,p.provider_reference,p.amount_minor,c.attempts
 FROM claimed c JOIN payment_attempts p ON p.id=c.attempt_id`

const captureReadbackResultSQL = `UPDATE bank_capture_readback_schedule q SET last_result=$5,
 confirmed_at=CASE WHEN $5='CONFIRMED_WEBHOOK_MISSING' THEN clock_timestamp() ELSE NULL END
 FROM payment_attempts p WHERE q.attempt_id=$1::uuid AND p.id=q.attempt_id AND q.attempts=$2
 AND p.provider_reference=$3 AND p.amount_minor=$4 AND p.currency='RUB'
 AND p.state IN ('SENT','PENDING','AMBIGUOUS') AND q.confirmed_at IS NULL
 AND q.last_result='CHECKING' AND NOT EXISTS(SELECT 1 FROM bank_capture_notification_recovery n WHERE n.attempt_id=p.id)`

type bankCaptureReadback interface {
	GetState(context.Context, payments.TBankCaptureExpectation) (payments.TBankCapturedEvent, error)
}
type captureReadbackStore interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

type captureReadbackResolver func(context.Context, string, string, string) (bankCaptureReadback, error)

// ObserveUnconfirmedBankCaptures finds attempts even when the signed
// notification was never received. GetState cannot mint a signed webhook,
// capture money, issue a right, or permit another Init. The administrator
// sees missing proof; if the signed notification arrives, the existing
// canonical capture writer independently checks it and commits once.
func (c *Checker) ObserveUnconfirmedBankCaptures(ctx context.Context, limit int) (int, error) {
	if c == nil || c.db == nil {
		return 0, errors.New("invalid capture observation batch")
	}
	return observeUnconfirmedBankCaptures(ctx, c.db, limit, func(ctx context.Context, order, attempt, terminal string) (bankCaptureReadback, error) {
		return c.BankForAttemptTerminal(ctx, order, attempt, terminal)
	})
}

func observeUnconfirmedBankCaptures(ctx context.Context, db captureReadbackStore, limit int, resolve captureReadbackResolver) (int, error) {
	if ctx == nil || db == nil || limit < 1 || limit > 1000 || resolve == nil {
		return 0, errors.New("invalid capture observation batch")
	}
	cycle, stop := context.WithTimeout(ctx, 2*time.Minute)
	defer stop()
	if _, err := db.ExecContext(cycle, captureReadbackSeedSQL, limit); err != nil {
		return 0, err
	}
	var count int
	var cycleErr error
	for i := 0; i < limit; i++ {
		if cycle.Err() != nil {
			return count, errors.Join(cycleErr, cycle.Err())
		}
		call, cancel := context.WithTimeout(cycle, 25*time.Second)
		var order, attempt, reference string
		var amount int64
		var generation int
		err := db.QueryRowContext(call, captureReadbackClaimSQL).Scan(&order, &attempt, &reference, &amount, &generation)
		if errors.Is(err, sql.ErrNoRows) {
			cancel()
			break
		}
		if err != nil {
			cancel()
			return count, errors.Join(cycleErr, err)
		}
		terminal, payment, ok := academyParseTBankReference(reference)
		result := "BANK_CONFIGURATION_UNAVAILABLE"
		if ok {
			bank, resErr := resolve(call, order, attempt, terminal)
			if resErr == nil && bank != nil {
				result = "NO_CONFIRMED_READBACK"
				want := payments.TBankCaptureExpectation{TerminalKey: terminal, OrderID: order, PaymentID: payment, AmountMinor: amount}
				proof, readErr := bank.GetState(call, want)
				if readErr == nil && proof.OrderID == order && proof.PaymentID == payment && proof.AmountMinor == amount && proof.ProviderStatus == "CONFIRMED" {
					result = "CONFIRMED_WEBHOOK_MISSING"
				}
			}
		}
		cancel()
		// Persist the outcome independent of the provider request deadline, but
		// fence it against a newer lease, changed attempt or arriving webhook.
		stored, err := db.ExecContext(cycle, captureReadbackResultSQL, attempt, generation, reference, amount, result)
		if err != nil {
			return count, errors.Join(cycleErr, err)
		}
		n, err := stored.RowsAffected()
		if err != nil {
			return count, errors.Join(cycleErr, err)
		}
		if n == 0 {
			continue
		}
		if result == "CONFIRMED_WEBHOOK_MISSING" {
			count++
		} else {
			// Avoid leaking terminal credentials or raw provider response to logs.
			cycleErr = errors.Join(cycleErr, errors.New("bank capture readback not confirmed"))
		}
	}
	return count, cycleErr
}
