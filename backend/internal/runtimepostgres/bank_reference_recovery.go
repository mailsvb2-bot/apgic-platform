package runtimepostgres

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// RecoverBankReferences looks up the original provider order after an
// uncertain Init. It cannot grant access or issue another external Init.
func (c *Checker) RecoverBankReferences(ctx context.Context, limit int) (int, error) {
	if c == nil || c.db == nil || ctx == nil || limit < 1 || limit > 1000 {
		return 0, errors.New("invalid bank reference recovery batch")
	}
	cycle, stop := context.WithTimeout(ctx, 2*time.Minute)
	defer stop()
	_, err := c.db.ExecContext(cycle, `INSERT INTO bank_reference_recovery(attempt_id)
 SELECT pa.id FROM payment_attempts pa
 JOIN payment_routing_decisions route ON route.id=pa.routing_decision_id
 JOIN payment_provider_config_versions cfg ON cfg.id=route.provider_config_id
 JOIN connector_instances ci ON ci.id=cfg.provider_instance_id
 WHERE pa.state='SENT' AND pa.provider_reference IS NULL AND pa.updated_at<now()-interval '1 minute'
 AND ci.provider_kind='TBANK' AND route.selected_method_code='BANK_CARD'
 AND route.selected_rail_code='APGIC_PAYMENT_PROVIDER'
 AND NOT EXISTS(SELECT 1 FROM bank_reference_recovery q WHERE q.attempt_id=pa.id)
 ORDER BY pa.updated_at,pa.id LIMIT $1
 ON CONFLICT(attempt_id) DO NOTHING`, limit)
	if err != nil {
		return 0, err
	}
	var count int
	var cycleErr error
	for i := 0; i < limit; i++ {
		attemptCtx, cancel := context.WithTimeout(cycle, 25*time.Second)
		var order, attempt, buyer, terminal string
		var amount int64
		var consultation bool
		err := c.db.QueryRowContext(attemptCtx, `WITH due AS (
 SELECT q.attempt_id FROM bank_reference_recovery q JOIN payment_attempts pa ON pa.id=q.attempt_id
 WHERE q.retry_after<=clock_timestamp() AND pa.state='SENT' AND pa.provider_reference IS NULL
 ORDER BY q.retry_after,q.attempt_id LIMIT 1 FOR UPDATE OF q SKIP LOCKED
 ), claimed AS (
 UPDATE bank_reference_recovery q SET retry_after=clock_timestamp()+interval '5 minutes'
 FROM due WHERE q.attempt_id=due.attempt_id RETURNING q.attempt_id
 )
 SELECT o.id::text,pa.id::text,COALESCE(o.direct_buyer_identity_id,b.client_identity_id)::text,
 COALESCE(seller.terminal_key,''),pa.amount_minor,o.booking_id IS NOT NULL
 FROM claimed q JOIN payment_attempts pa ON pa.id=q.attempt_id
 JOIN orders o ON o.id=pa.order_id LEFT JOIN bookings b ON b.id=o.booking_id
 JOIN payment_routing_decisions route ON route.id=pa.routing_decision_id
 JOIN payment_provider_config_versions cfg ON cfg.id=route.provider_config_id
 LEFT JOIN LATERAL (SELECT terminal_key FROM commerce_bank_seller_bindings seller
 WHERE seller.product_owner_ref=o.product_owner_ref AND seller.provider_config_id=cfg.id
 AND seller.credential_version_ref=cfg.credential_version_ref AND seller.approved_at<=pa.created_at
 AND (seller.revoked_at IS NULL OR seller.revoked_at>=pa.created_at)
 ORDER BY seller.approved_at DESC,seller.id DESC LIMIT 1) seller ON true`).
			Scan(&order, &attempt, &buyer, &terminal, &amount, &consultation)
		if errors.Is(err, sql.ErrNoRows) {
			cancel()
			break
		}
		if err != nil {
			cancel()
			return count, errors.Join(cycleErr, err)
		}
		bank, err := c.BankForAttemptTerminal(attemptCtx, order, attempt, terminal)
		if err == nil {
			var payment string
			payment, err = bank.FindOrderPayment(attemptCtx, order, amount)
			if err == nil {
				err = c.bindBankInit(buyer, order, attempt, terminal, payment, consultation)
			}
		}
		cancel()
		if err != nil {
			cycleErr = errors.Join(cycleErr, err)
			continue
		}
		count++
	}
	_, err = c.db.ExecContext(cycle, `DELETE FROM bank_reference_recovery q USING payment_attempts pa
 WHERE pa.id=q.attempt_id AND (pa.provider_reference IS NOT NULL OR pa.state<>'SENT')`)
	return count, errors.Join(cycleErr, err)
}
