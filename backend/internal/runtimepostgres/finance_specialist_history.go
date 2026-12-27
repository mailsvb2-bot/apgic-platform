package runtimepostgres

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/finance"
)

// ReadSpecialistFinanceHistory returns exact booking-owner observations only.
// Buyer access to an individual order never conveys seller history rights.
func (c *Checker) ReadSpecialistFinanceHistory(ctx context.Context, identity, after string, limit int) (finance.SpecialistHistory, error) {
	if ctx == nil || !financeUUIDPattern.MatchString(identity) || limit < 1 || limit > 50 || (after != "" && !financeUUIDPattern.MatchString(after)) {
		return finance.SpecialistHistory{}, finance.ErrHistoryInvalid
	}
	if c == nil || c.db == nil {
		return finance.SpecialistHistory{}, errors.New("postgres checker unavailable")
	}
	txCtx, cancel := context.WithTimeout(ctx, financeTimeout)
	defer cancel()
	tx, err := c.db.BeginTx(txCtx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return finance.SpecialistHistory{}, err
	}
	defer tx.Rollback()
	out, err := readSpecialistFinanceHistoryTx(txCtx, tx, identity, after, limit)
	if err != nil {
		return finance.SpecialistHistory{}, err
	}
	if err = tx.Commit(); err != nil {
		return finance.SpecialistHistory{}, err
	}
	return out, nil
}

func readSpecialistFinanceHistoryTx(ctx context.Context, tx *sql.Tx, identity, after string, limit int) (finance.SpecialistHistory, error) {
	return readSpecialistFinanceRowsTx(ctx, tx, identity, after, limit, nil, nil)
}

// ReadSpecialistFinanceReport binds the entire report to one read-only
// repeatable-read snapshot and the same canonical per-order Finance owner.
// The report never silently truncates or claims a balance.
func (c *Checker) ReadSpecialistFinanceReport(ctx context.Context, identity, from, until string) (finance.SpecialistReport, error) {
	if ctx == nil || !financeUUIDPattern.MatchString(identity) {
		return finance.SpecialistReport{}, finance.ErrReportInvalid
	}
	start, end, err := finance.ParseSpecialistReportPeriod(from, until)
	if err != nil {
		return finance.SpecialistReport{}, err
	}
	if c == nil || c.db == nil {
		return finance.SpecialistReport{}, errors.New("postgres checker unavailable")
	}
	txCtx, cancel := context.WithTimeout(ctx, 2*financeTimeout)
	defer cancel()
	tx, err := c.db.BeginTx(txCtx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return finance.SpecialistReport{}, err
	}
	defer tx.Rollback()
	page, err := readSpecialistFinanceRowsTx(txCtx, tx, identity, "", finance.SpecialistReportMaxRows, &start, &end)
	if err != nil {
		return finance.SpecialistReport{}, err
	}
	if page.NextCursor != "" {
		return finance.SpecialistReport{}, finance.ErrReportTooLarge
	}
	if err = tx.Commit(); err != nil {
		return finance.SpecialistReport{}, err
	}
	return finance.SpecialistReport{IdentityID: page.IdentityID, Scope: page.Scope, ObservedAt: page.ObservedAt, FromDate: from, UntilDate: until, Items: page.Items}, nil
}

func readSpecialistFinanceRowsTx(ctx context.Context, tx *sql.Tx, identity, after string, limit int, from, until *time.Time) (finance.SpecialistHistory, error) {

	var allowed bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM identities WHERE id=$1::uuid) AND NOT apgic_account_restricted($1::uuid)
	AND NOT EXISTS(SELECT 1 FROM delete_account_requests WHERE identity_id=$1::uuid AND state<>'REQUESTED')`, identity).Scan(&allowed); err != nil {
		return finance.SpecialistHistory{}, err
	}
	if !allowed {
		return finance.SpecialistHistory{}, finance.ErrHistoryDenied
	}
	out := finance.SpecialistHistory{IdentityID: identity, Scope: "SPECIALIST_CONSULTATIONS", Items: []finance.SpecialistHistoryItem{}}
	var before *time.Time
	if after != "" {
		var snapshot time.Time
		err := tx.QueryRowContext(ctx, `SELECT o.captured_at FROM orders o
    JOIN bookings b ON b.id=o.booking_id JOIN booking_slots s ON s.id=b.slot_id
    WHERE o.id=$1::uuid AND s.specialist_identity_id=$2::uuid`, after, identity).Scan(&snapshot)
		if errors.Is(err, sql.ErrNoRows) {
			return finance.SpecialistHistory{}, finance.ErrHistoryCursorNotOwned
		}
		if err != nil {
			return finance.SpecialistHistory{}, err
		}
		before = &snapshot
	}
	if err := tx.QueryRowContext(ctx, "SELECT transaction_timestamp()").Scan(&out.ObservedAt); err != nil {
		return finance.SpecialistHistory{}, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT o.id::text,o.captured_at,o.commission_minor::text,o.commission_policy_version,coalesce(p.state,'NOT_STARTED'),
        capture.paid_at,coalesce(refund.state,'NOT_REQUESTED'),coalesce(reversal.refunded,0)::text
 FROM orders o JOIN bookings b ON b.id=o.booking_id JOIN booking_slots s ON s.id=b.slot_id
 LEFT JOIN LATERAL(SELECT a.state FROM payment_attempts a WHERE a.order_id=o.id
 ORDER BY a.created_at DESC,a.id DESC LIMIT 1) p ON true
 LEFT JOIN LATERAL(SELECT min(e.occurred_at) AS paid_at FROM payment_attempts a
 JOIN payment_effects e ON e.attempt_id=a.id AND e.effect_kind='CAPTURED' WHERE a.order_id=o.id) capture ON true
 LEFT JOIN LATERAL(SELECT r.state FROM refund_requests r WHERE r.order_id=o.id
 ORDER BY r.created_at DESC,r.id DESC LIMIT 1) refund ON true
 LEFT JOIN LATERAL(SELECT sum(r.amount_minor) AS refunded FROM refund_requests r
 JOIN refund_effects e ON e.refund_request_id=r.id WHERE r.order_id=o.id AND r.currency=o.currency) reversal ON true
 WHERE s.specialist_identity_id=$1::uuid AND
 ($2::timestamptz IS NULL OR (o.captured_at,o.id)<($2::timestamptz,NULLIF($3,'')::uuid))
 AND ($5::timestamptz IS NULL OR o.captured_at>=$5) AND ($6::timestamptz IS NULL OR o.captured_at<$6)
 ORDER BY o.captured_at DESC,o.id DESC LIMIT $4`, identity, before, after, limit+1, from, until)
	if err != nil {
		return finance.SpecialistHistory{}, err
	}
	defer rows.Close()
	type entry struct {
		id   string
		item finance.SpecialistHistoryItem
	}
	items := make([]entry, 0, limit+1)
	for rows.Next() {
		var e entry
		var captured sql.NullTime
		if err = rows.Scan(&e.id, &e.item.OrderSnapshotAt, &e.item.OrderCommissionMinor, &e.item.OrderCommissionPolicy, &e.item.PaymentState, &captured, &e.item.RefundState, &e.item.ConfirmedRefundMinor); err != nil {
			return finance.SpecialistHistory{}, err
		}
		if captured.Valid {
			e.item.PaymentCapturedAt = &captured.Time
		}
		items = append(items, e)
	}
	if err = rows.Err(); err != nil {
		return finance.SpecialistHistory{}, err
	}
	rows.Close()
	if len(items) > limit {
		if from != nil {
			return finance.SpecialistHistory{}, finance.ErrReportTooLarge
		}
		out.NextCursor = items[limit-1].id
		items = items[:limit]
	}
	for _, e := range items {
		// Shared Finance projection reads commission/payout/reconciliation from a
		// consistent snapshot. Selection above is seller-only; this existing
		// per-order owner reader is reused rather than replacing that authority.
		status, err := readFinanceOrderStatusTx(ctx, tx, e.id, identity)
		if err != nil {
			return finance.SpecialistHistory{}, err
		}
		if status == nil {
			return finance.SpecialistHistory{}, errors.New("inconsistent finance history owner")
		}
		// Only disclose dates for the same canonical verified state. An unresolved
		// contradictory final bank observation must suppress even a prior date.
		if status.SettlementStatus == "PROVIDER_SETTLED" || status.PayoutStatus == "PROVIDER_PAID_OUT" {
			var instructionID string
			if err := tx.QueryRowContext(ctx, `SELECT id::text FROM finance_settlement_instructions WHERE order_id=$1::uuid`, e.id).Scan(&instructionID); err != nil {
				return finance.SpecialistHistory{}, err
			}
			for _, fact := range []struct {
				active bool
				kind   string
				dest   **time.Time
			}{
				{status.SettlementStatus == "PROVIDER_SETTLED", "SETTLEMENT_EXECUTED", &e.item.SettlementConfirmedAt},
				{status.PayoutStatus == "PROVIDER_PAID_OUT", "PAYOUT_EXECUTED", &e.item.PayoutConfirmedAt},
			} {
				if !fact.active {
					continue
				}
				evidenceID, _, _, _, found, err := latestEvidenceTx(ctx, tx, instructionID, fact.kind)
				if err != nil {
					return finance.SpecialistHistory{}, err
				}
				if !found {
					return finance.SpecialistHistory{}, errors.New("inconsistent verified finance history")
				}
				var occurred time.Time
				if err := tx.QueryRowContext(ctx, `SELECT occurred_at FROM finance_provider_evidence WHERE id=$1::uuid`, evidenceID).Scan(&occurred); err != nil {
					return finance.SpecialistHistory{}, err
				}
				*fact.dest = &occurred
			}
		}
		e.item.Status = status
		notices, err := readSpecialistFinanceNoticesTx(ctx, tx, e.id, identity)
		if err != nil {
			return finance.SpecialistHistory{}, err
		}
		e.item.Notices = notices
		out.Items = append(out.Items, e.item)
	}
	return out, nil
}

// Recheck current evidence and seller scope in the SAME snapshot as money.
// A historical payout assertion is hidden if contradictory bank facts arrive.
func readSpecialistFinanceNoticesTx(ctx context.Context, tx *sql.Tx, orderID, identity string) ([]finance.SpecialistFinanceNotice, error) {
	rows, err := tx.QueryContext(ctx, `SELECT n.id::text,n.purpose,n.created_at
 FROM notification_intents n JOIN finance_provider_evidence e ON e.id=n.finance_evidence_id
 JOIN finance_settlement_instructions i ON i.id=e.settlement_instruction_id
 CROSS JOIN LATERAL apgic_specialist_finance_notice_basis(e.id,n.purpose) b
 WHERE i.order_id=$1::uuid AND n.recipient_identity_id=$2::uuid
 AND b.recipient_identity_id=n.recipient_identity_id AND b.booking_id=n.booking_id
 AND n.idempotency_key='specialist-finance-notice:'||b.instruction_id::text||':'||n.purpose
 ORDER BY n.created_at,n.id`, orderID, identity)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []finance.SpecialistFinanceNotice
	for rows.Next() {
		var n finance.SpecialistFinanceNotice
		if err = rows.Scan(&n.ID, &n.Purpose, &n.CreatedAt); err != nil {
			return nil, err
		}
		n.DeliveryStatus = "TRANSPORT_NOT_CONFIGURED"
		out = append(out, n)
	}
	return out, rows.Err()
}
