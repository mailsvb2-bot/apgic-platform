package runtimepostgres

import (
	"context"
	"errors"
	"time"
)

// RecoverBankRefundNotifications replays only the signed provider evidence
// against the existing canonical refund writer. It never calls Cancel.
func (c *Checker) RecoverBankRefundNotifications(ctx context.Context, limit int) (int, error) {
	if c == nil || c.db == nil || limit < 1 || limit > 1000 {
		return 0, errors.New("invalid refund recovery batch")
	}
	rows, err := c.db.QueryContext(ctx, `WITH due AS (
		SELECT q.refund_id FROM bank_refund_notification_recovery q
		JOIN refund_requests r ON r.id=q.refund_id
		WHERE q.retry_after<=clock_timestamp()
		ORDER BY q.retry_after,q.refund_id LIMIT $1 FOR UPDATE OF q SKIP LOCKED
	), claimed AS (
		UPDATE bank_refund_notification_recovery q SET retry_after=clock_timestamp()+interval '5 minutes'
		FROM due WHERE q.refund_id=due.refund_id RETURNING q.refund_id,q.signed_payload
	)
	SELECT r.order_id::text,r.provider_reference,q.signed_payload FROM claimed q
	JOIN refund_requests r ON r.id=q.refund_id`, limit)
	if err != nil {
		return 0, err
	}
	type item struct {
		order, reference string
		raw              []byte
	}
	var items []item
	for rows.Next() {
		var v item
		if err = rows.Scan(&v.order, &v.reference, &v.raw); err != nil {
			rows.Close()
			return 0, err
		}
		items = append(items, v)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return 0, err
	}
	var count int
	var cycleErr error
	for _, v := range items {
		if ctx.Err() != nil {
			return count, errors.Join(cycleErr, ctx.Err())
		}
		terminal, _, ok := academyParseTBankReference(v.reference)
		if !ok {
			cycleErr = errors.Join(cycleErr, errors.New("invalid recovery provider reference"))
			continue
		}
		attemptCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
		bank, err := c.AcademyBankForTerminal(attemptCtx, terminal)
		if err == nil {
			err = c.AcademyCommitBankRefund(attemptCtx, v.order, v.raw, bank)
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
