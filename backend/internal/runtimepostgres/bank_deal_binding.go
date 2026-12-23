package runtimepostgres

import (
	"context"
	"database/sql"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/academy"
)

// recordBankDealTx is called only after signed capture and bank readback,
// while holding the existing payment attempt lock. Conflicts fail closed.
func recordBankDealTx(ctx context.Context, tx *sql.Tx, attempt, config, deal string) error {
	if _, err := tx.ExecContext(ctx, `INSERT INTO bank_deal_bindings(payment_attempt_id,provider_config_id,deal_id)
 VALUES($1::uuid,$2::uuid,$3) ON CONFLICT(payment_attempt_id) DO NOTHING`, attempt, config, deal); err != nil {
		return err
	}
	var actualConfig, actualDeal string
	if err := tx.QueryRowContext(ctx, `SELECT provider_config_id::text,deal_id FROM bank_deal_bindings WHERE payment_attempt_id=$1::uuid`, attempt).Scan(&actualConfig, &actualDeal); err != nil {
		return err
	}
	if actualConfig != config || actualDeal != deal {
		return academy.ErrConflict
	}
	return nil
}
