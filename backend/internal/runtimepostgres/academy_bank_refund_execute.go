package runtimepostgres

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/academy"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/payments"
)

// The historical Academy switch retains its original product scope.
// Consultation refunds require a separate explicit opt-in.
func BankRefundExecutionPolicy() (academyEnabled, consultationEnabled bool) {
	legacy := os.Getenv("APGIC_ACADEMY_TBANK_REFUND_ENABLED") == "true"
	return bankRefundSwitch(os.Getenv("APGIC_TBANK_ACADEMY_REFUND_ENABLED"), legacy),
		bankRefundSwitch(os.Getenv("APGIC_TBANK_CONSULTATION_REFUND_ENABLED"), false)
}

func bankRefundSwitch(value string, legacy bool) bool {
	if value == "" {
		return legacy
	}
	return value == "true"
}

const pendingBankRefundSQL = ` FROM refund_requests r
 JOIN orders o ON o.id=r.order_id
 JOIN payment_attempts pa ON pa.id=r.original_payment_attempt_id AND pa.order_id=o.id
 JOIN payment_routing_decisions route ON route.id=pa.routing_decision_id
 JOIN payment_provider_config_versions cfg ON cfg.id=route.provider_config_id AND cfg.id=r.original_provider_config_id
 JOIN connector_instances ci ON ci.id=cfg.provider_instance_id
 JOIN commerce_bank_seller_bindings seller ON seller.provider_config_id=cfg.id
 AND seller.product_owner_ref=o.product_owner_ref AND seller.credential_version_ref=cfg.credential_version_ref
 WHERE r.state='REQUESTED' AND r.provider_reference IS NULL
 AND r.policy_decision='ALLOW' AND r.execution_owner='EXTERNAL_PROVIDER'
 AND ((r.booking_id IS NULL AND o.booking_id IS NULL AND o.live_event_hold_id IS NULL AND o.direct_buyer_identity_id IS NOT NULL)
 OR (r.booking_id=o.booking_id AND EXISTS(SELECT 1 FROM bookings b WHERE b.id=r.booking_id AND (b.state='CANCELLED' OR (b.state='EXPIRED' AND r.policy_version='booking-late-capture-v1' AND r.reason_code='CAPTURE_AFTER_BOOKING_CLOSED'))))
 OR (r.booking_id=o.booking_id AND r.policy_version='booking-no-show-refund-v1'
 AND apgic_no_show_refund_current(r.id,r.booking_id,r.original_payment_attempt_id)))
 AND pa.state='SUCCEEDED' AND r.amount_minor=pa.amount_minor AND r.currency='RUB' AND pa.currency='RUB'
 AND route.selected_rail_code='APGIC_PAYMENT_PROVIDER' AND route.selected_method_code='BANK_CARD'
 AND ci.provider_kind='TBANK' AND ci.capability_class='PAYMENT_PROVIDER'
 AND seller.approved_at<=pa.created_at AND (seller.revoked_at IS NULL OR seller.revoked_at>=pa.created_at)
 AND split_part(pa.provider_reference,'/',2)=seller.terminal_key`

// AcademyExecuteApprovedBankRefund is a server-side execution seam, not a
// buyer authorization endpoint. Only an existing policy-approved Commerce
// refund request can be executed. The durable claim precedes the PSP call;
// uncertain outcomes are never retried through Cancel.
func (c *Checker) AcademyExecuteApprovedBankRefund(ctx context.Context, refundID string) error {
	if ctx == nil || !academyMediaUUID(refundID) {
		return academy.ErrInvalid
	}
	academyEnabled, consultationEnabled := BankRefundExecutionPolicy()
	if c == nil || c.db == nil || (!academyEnabled && !consultationEnabled) {
		return academy.ErrUnavailable
	}
	const basis = `SELECT pa.provider_reference,r.amount_minor,seller.terminal_key,o.id::text,pa.id::text
` + pendingBankRefundSQL + ` AND r.id=$1::uuid
 AND ((r.booking_id IS NULL AND $2::boolean) OR (r.booking_id IS NOT NULL AND $3::boolean))`
	var reference, terminal, orderID, paymentAttempt string
	var amount int64
	err := c.db.QueryRowContext(ctx, basis, refundID, academyEnabled, consultationEnabled).Scan(&reference, &amount, &terminal, &orderID, &paymentAttempt)
	if errors.Is(err, sql.ErrNoRows) {
		return academy.ErrConflict
	}
	if err != nil {
		return err
	}
	refTerminal, paymentID, ok := academyParseTBankReference(reference)
	if !ok || terminal != refTerminal || len(paymentID) > 20 || amount <= 0 || amount > 10000000000 {
		return academy.ErrDenied
	}
	bank, err := c.BankForAttemptTerminal(ctx, orderID, paymentAttempt, terminal)
	if err != nil {
		return err
	}
	dbctx, cancel, tx, err := academyBegin(c)
	defer cancel()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var currentRef, currentTerminal, currentOrderID, currentAttempt string
	var currentAmount int64
	err = tx.QueryRowContext(dbctx, basis+" FOR UPDATE OF r", refundID, academyEnabled, consultationEnabled).Scan(&currentRef, &currentAmount, &currentTerminal, &currentOrderID, &currentAttempt)
	if errors.Is(err, sql.ErrNoRows) {
		return academy.ErrConflict
	}
	if err != nil {
		return err
	}
	if currentRef != reference || currentAmount != amount || currentTerminal != terminal || currentOrderID != orderID || currentAttempt != paymentAttempt {
		return academy.ErrConflict
	}
	result, err := tx.ExecContext(dbctx, `UPDATE refund_requests SET state='SENT',
 provider_reference=$2,updated_at=now() WHERE id=$1::uuid AND state='REQUESTED'`, refundID, reference)
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil || n != 1 {
		return academy.ErrConflict
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	proofCtx, stop := context.WithTimeout(ctx, 15*time.Second)
	defer stop()
	_, err = bank.Cancel(proofCtx, payments.TBankCancelRequest{PaymentID: paymentID, AmountMinor: amount})
	if err != nil {
		// The provider may have executed the request despite a transport
		// failure. Preserve SENT for reconciliation; never reissue Cancel.
		return academy.ErrUnavailable
	}
	// The response alone is not settlement. Leave SENT until the existing
	// signed REFUNDED webhook + GetState writer commits the reversal.
	return nil
}

// AcademyExecutePendingBankRefunds drains only policy-approved canonical
// bank refunds through the existing atomic claim. A concurrent worker may select
// the same ID, but only one can transition REQUESTED to SENT and call Cancel.
func (c *Checker) AcademyExecutePendingBankRefunds(ctx context.Context, limit int) (int, error) {
	academyEnabled, consultationEnabled := BankRefundExecutionPolicy()
	if !academyEnabled && !consultationEnabled {
		return 0, nil
	}
	if ctx == nil || limit < 1 || limit > 1000 {
		return 0, academy.ErrInvalid
	}
	if c == nil || c.db == nil {
		return 0, academy.ErrUnavailable
	}
	rows, err := c.db.QueryContext(ctx, `SELECT r.id::text`+pendingBankRefundSQL+`
 AND ((r.booking_id IS NULL AND $2::boolean) OR (r.booking_id IS NOT NULL AND $3::boolean))
 ORDER BY r.updated_at,r.id LIMIT $1`, limit, academyEnabled, consultationEnabled)
	if err != nil {
		return 0, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return 0, err
		}
		ids = append(ids, id)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return 0, err
	}
	var processed int
	var cycleErr error
	for _, id := range ids {
		if ctx.Err() != nil {
			return processed, ctx.Err()
		}
		if err := c.AcademyExecuteApprovedBankRefund(ctx, id); err != nil {
			if !errors.Is(err, academy.ErrConflict) {
				cycleErr = errors.Join(cycleErr, err)
			}
			continue
		}
		processed++
	}
	return processed, cycleErr
}
