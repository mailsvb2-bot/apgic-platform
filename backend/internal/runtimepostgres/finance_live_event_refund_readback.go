package runtimepostgres

import (
	"context"
	"database/sql"
	"errors"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/finance"
)

// FinanceLiveEventRefundReadback only projects the original immutable event
// refund proof, recovery queue and independent bank observation. The current
// operator authorization and exact original resource are bound in one snapshot.
func (c *Checker) FinanceLiveEventRefundReadback(ctx context.Context, actor, grant, sessionRef, auditID, refundID string) (finance.LiveEventRefundReadback, error) {
	var out finance.LiveEventRefundReadback
	if c == nil || c.db == nil || ctx == nil || !financeUUIDPattern.MatchString(actor) || !financeUUIDPattern.MatchString(grant) || !financeUUIDPattern.MatchString(auditID) {
		return out, finance.ErrOperatorNotGranted
	}
	if !financeUUIDPattern.MatchString(refundID) {
		return out, finance.ErrResolutionInvalid
	}
	ctx, cancel := context.WithTimeout(ctx, financeTimeout)
	defer cancel()
	tx, err := c.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	if err = financeReadbackAuthorizationTx(ctx, tx, actor, grant, sessionRef, auditID, "live-event-refund/"+refundID, finance.LiveEventRefundReadbackAction); err != nil {
		return out, err
	}
	out.OperatorIdentityID = actor
	err = tx.QueryRowContext(ctx, `
 SELECT r.id::text,o.id::text,pa.id::text,h.event_id::text,h.id::text,r.state,r.policy_version,r.amount_minor,r.currency,transaction_timestamp(),
 CASE WHEN apgic_live_event_capture_proven(o.id) THEN o.amount_minor END,
 CASE WHEN proof.verified THEN 'SIGNED_REFUND_RECORDED'
 WHEN r.state='SUCCEEDED' OR effect.id IS NOT NULL THEN 'REVIEW_REQUIRED'
 WHEN n.refund_id IS NOT NULL THEN 'SIGNED_RECOVERY_QUEUED' ELSE 'NOT_PROVEN' END,
 CASE WHEN proof.verified THEN r.amount_minor END,CASE WHEN proof.verified THEN effect.occurred_at END,n.received_at,
 CASE WHEN q.confirmed_at IS NOT NULL THEN 'BANK_REFUNDED_AT_OBSERVATION'
 WHEN q.refund_id IS NOT NULL AND r.state IN ('SENT','PENDING','AMBIGUOUS') AND n.refund_id IS NULL THEN 'CHECK_SCHEDULED'
 ELSE 'NOT_RECORDED' END,q.confirmed_at,
 CASE WHEN q.confirmed_at IS NULL AND r.state IN ('SENT','PENDING','AMBIGUOUS') AND n.refund_id IS NULL THEN q.retry_after END
 FROM refund_requests r JOIN orders o ON o.id=r.order_id
 JOIN live_event_seat_holds h ON h.id=o.live_event_hold_id AND h.buyer_identity_id=o.direct_buyer_identity_id
 JOIN payment_attempts pa ON pa.id=r.original_payment_attempt_id AND pa.order_id=o.id
 JOIN payment_routing_decisions route ON route.id=pa.routing_decision_id AND route.order_id=o.id AND route.provider_config_id=r.original_provider_config_id
 JOIN payment_provider_config_versions cfg ON cfg.id=route.provider_config_id
 JOIN connector_instances provider ON provider.id=cfg.provider_instance_id AND provider.provider_kind='TBANK' AND provider.capability_class='PAYMENT_PROVIDER'
 LEFT JOIN refund_effects effect ON effect.refund_request_id=r.id
 LEFT JOIN bank_refund_notification_recovery n ON n.refund_id=r.id
 LEFT JOIN bank_refund_readback_schedule q ON q.refund_id=r.id
 CROSS JOIN LATERAL(SELECT EXISTS(SELECT 1 FROM apgic_live_event_notice_refund_basis(r.id,true) b
 WHERE b.hold_id=h.id AND b.event_id=h.event_id AND b.recipient_identity_id=h.buyer_identity_id) verified) proof
 WHERE r.id=$1::uuid AND r.booking_id IS NULL AND r.currency='RUB' AND r.amount_minor=o.amount_minor AND r.currency=o.currency
 AND r.amount_minor=pa.amount_minor AND r.currency=pa.currency AND route.selected_rail_code='APGIC_PAYMENT_PROVIDER' AND route.selected_method_code='BANK_CARD'
 AND ((r.policy_version='live-event-late-capture-v1' AND r.reason_code='CAPTURE_AFTER_LIVE_SEAT_CLOSED')
 OR (r.policy_version='live-event-organizer-cancellation-v1' AND r.reason_code='ORGANIZER_CANCELLED_BEFORE_SERVICE'))`, refundID).Scan(
		&out.RefundID, &out.OrderID, &out.AttemptID, &out.EventID, &out.HoldID, &out.RefundState, &out.Policy, &out.AmountMinor, &out.Currency, &out.ObservedAt, &out.CapturedMinor, &out.RefundProof, &out.VerifiedRefundMinor, &out.VerifiedRefundAt, &out.RecoveryReceivedAt, &out.ObservationStatus, &out.BankObservedRefundedAt, &out.RetryAfter)
	if errors.Is(err, sql.ErrNoRows) {
		return out, finance.ErrLiveEventRefundNotFound
	}
	if err != nil {
		return out, err
	}
	if err = tx.Commit(); err != nil {
		return out, err
	}
	return out, nil
}
