package runtimepostgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/finance"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/specialist"
)

// PlatformAdminFinance is a read projection of the canonical payment, refund and
// reconciliation owners. It never writes financial state or initiates payment.
func (c *Checker) PlatformAdminFinance(ctx context.Context, actor string, days int, after string) (json.RawMessage, error) {
	if days != 7 && days != 30 && days != 90 {
		return nil, errors.New("invalid reporting period")
	}
	if !financeUUIDPattern.MatchString(actor) {
		return nil, specialist.ErrOfferNotAuthorized
	}
	ctx, cancel := context.WithTimeout(ctx, specialistWriteTimeout)
	defer cancel()
	tx, err := c.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err = authorizePlatformAdminRead(ctx, tx, actor, "finance"); err != nil {
		return nil, err
	}
	if after != "" && !financeUUIDPattern.MatchString(after) {
		return nil, finance.ErrNoShowHistoryCursor
	}
	var result []byte
	var cursorValid bool
	err = tx.QueryRowContext(ctx, platformAdminFinanceSQL, days, actor, after).Scan(&result, &cursorValid)
	if err != nil {
		return nil, err
	}
	if !cursorValid {
		return nil, finance.ErrNoShowHistoryCursor
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return json.RawMessage(result), nil
}

// An immutable historical result is not necessarily current evidence of payment.
const platformAdminFinanceSQL = `WITH bounds AS (
		SELECT (statement_timestamp() AT TIME ZONE 'UTC')::date AS today, statement_timestamp() AS observed_at
	), days AS (
		SELECT b.today-n AS day FROM bounds b CROSS JOIN generate_series(0,$1::integer-1) n
	), events AS (
		SELECT (e.occurred_at AT TIME ZONE 'UTC')::date AS day,p.currency,'capture' AS kind,p.amount_minor AS amount
		FROM payment_effects e JOIN payment_attempts p ON p.id=e.attempt_id CROSS JOIN bounds b
		WHERE e.effect_kind='CAPTURED' AND e.occurred_at>=(b.today-($1::integer-1))::timestamp AT TIME ZONE 'UTC' AND e.occurred_at<=b.observed_at
		UNION ALL
		SELECT (e.occurred_at AT TIME ZONE 'UTC')::date,r.currency,'refund',r.amount_minor
		FROM refund_effects e JOIN refund_requests r ON r.id=e.refund_request_id CROSS JOIN bounds b
		WHERE e.occurred_at>=(b.today-($1::integer-1))::timestamp AT TIME ZONE 'UTC' AND e.occurred_at<=b.observed_at
		UNION ALL
		SELECT (s.created_at AT TIME ZONE 'UTC')::date,s.currency,'fee_instruction',s.platform_fee_minor
		FROM finance_settlement_instructions s CROSS JOIN bounds b
		WHERE s.created_at>=(b.today-($1::integer-1))::timestamp AT TIME ZONE 'UTC' AND s.created_at<=b.observed_at
	), reconciliation_results AS (
		SELECT projection.outcome FROM finance_current_settlement_reconciliation projection
		CROSS JOIN bounds b
		WHERE projection.decided_at>=(b.today-($1::integer-1))::timestamp AT TIME ZONE 'UTC'
		AND projection.decided_at<=b.observed_at
	), reconciliation_recheck AS (
		SELECT count(*) AS pending FROM finance_current_settlement_reconciliation projection
		CROSS JOIN bounds b WHERE projection.reconciliation_id IS NULL
		AND EXISTS (
			SELECT 1 FROM finance_reconciliation_results prior WHERE prior.settlement_instruction_id=projection.settlement_id
			AND prior.decided_at>=(b.today-($1::integer-1))::timestamp AT TIME ZONE 'UTC' AND prior.decided_at<=b.observed_at
		)
	), pending AS (
		SELECT currency,count(*) AS pending_payments, count(*) FILTER(WHERE state='AMBIGUOUS') AS ambiguous_payments,
			sum(amount_minor) AS pending_payment_minor
		FROM payment_attempts WHERE state IN ('CREATED','SENT','PENDING','AMBIGUOUS') GROUP BY currency
	), pending_refunds AS (
		SELECT currency,count(*) AS pending_refunds,count(*) FILTER(WHERE state='AMBIGUOUS') AS ambiguous_refunds,
			sum(amount_minor) AS pending_refund_minor
		FROM refund_requests WHERE state IN ('REQUESTED','SENT','PENDING','AMBIGUOUS') GROUP BY currency
	), currencies AS (
		SELECT currency FROM events UNION SELECT currency FROM pending UNION SELECT currency FROM pending_refunds
	), daily AS (
		SELECT d.day,c.currency,
			COALESCE(sum(e.amount) FILTER(WHERE e.kind='capture'),0) AS captured,
			COALESCE(sum(e.amount) FILTER(WHERE e.kind='refund'),0) AS refunded,
			COALESCE(sum(e.amount) FILTER(WHERE e.kind='fee_instruction'),0) AS instructed_fee,
			count(e.kind) FILTER(WHERE e.kind='capture') AS captures,
			count(e.kind) FILTER(WHERE e.kind='refund') AS refunds
		FROM days d CROSS JOIN currencies c LEFT JOIN events e ON e.day=d.day AND e.currency=c.currency
		GROUP BY d.day,c.currency
	), totals AS (
		SELECT currency,sum(captured) AS captured,sum(refunded) AS refunded,sum(instructed_fee) AS instructed_fee,
			sum(captures) AS captures,sum(refunds) AS refunds FROM daily GROUP BY currency
	), no_show_base AS MATERIALIZED (
		SELECT r.booking_id,r.responsibility,r.basis,r.review_id,r.revision,r.ends_at,
		       o.id AS order_id,o.amount_minor::text AS amount_minor,o.currency
		FROM booking_no_show_responsibility r JOIN orders o ON o.booking_id=r.booking_id
		WHERE r.responsibility IN ('SPECIALIST','BOTH','PLATFORM','UNKNOWN')
		AND EXISTS(SELECT 1 FROM payment_attempts p JOIN payment_effects e ON e.attempt_id=p.id
		WHERE p.order_id=o.id AND e.effect_kind='CAPTURED')
	), no_show_anchor AS (
		SELECT ends_at,booking_id,order_id FROM no_show_base WHERE order_id=NULLIF($3,'')::uuid
	), no_show_batch AS (
		SELECT n.* FROM no_show_base n
		WHERE $3='' OR EXISTS (
			SELECT 1 FROM no_show_anchor a WHERE n.ends_at<a.ends_at
			OR (n.ends_at=a.ends_at AND (n.booking_id,n.order_id)>(a.booking_id,a.order_id))
		)
		ORDER BY ends_at DESC,booking_id,order_id LIMIT 101
	), no_show_page AS (
		SELECT * FROM no_show_batch ORDER BY ends_at DESC,booking_id,order_id LIMIT 100
	)
	SELECT jsonb_build_object('observed_at',(SELECT observed_at FROM bounds),'days',$1,'timezone','UTC',
		'currencies',COALESCE((SELECT jsonb_agg(jsonb_build_object('currency',t.currency,
		'captured_minor',t.captured::text,'refunded_minor',t.refunded::text,'net_capture_minor',(t.captured-t.refunded)::text,
		'instructed_fee_minor',t.instructed_fee::text,'captures',t.captures,'refunds',t.refunds,
		'pending_payments',COALESCE(p.pending_payments,0),'ambiguous_payments',COALESCE(p.ambiguous_payments,0),
		'pending_payment_minor',COALESCE(p.pending_payment_minor,0)::text,
		'pending_refunds',COALESCE(r.pending_refunds,0),'ambiguous_refunds',COALESCE(r.ambiguous_refunds,0),
		'pending_refund_minor',COALESCE(r.pending_refund_minor,0)::text,
		'series',(SELECT jsonb_agg(jsonb_build_object('day',d.day,'captured_minor',d.captured::text,'refunded_minor',d.refunded::text,
		'instructed_fee_minor',d.instructed_fee::text) ORDER BY d.day) FROM daily d WHERE d.currency=t.currency))
		ORDER BY t.currency) FROM totals t LEFT JOIN pending p ON p.currency=t.currency LEFT JOIN pending_refunds r ON r.currency=t.currency),'[]'::jsonb),
		'no_show_financial_review',(SELECT coalesce(jsonb_agg(to_jsonb(q)-'ends_at' ORDER BY q.ends_at DESC,q.booking_id,q.order_id),'[]'::jsonb) FROM (
		SELECT r.*,
		(SELECT f.state FROM refund_requests f WHERE f.order_id=r.order_id ORDER BY f.created_at DESC,f.id LIMIT 1) AS refund_state,
		(r.responsibility IN ('SPECIALIST','PLATFORM') AND EXISTS(
			SELECT 1 ` + noShowBankRefundCandidatesSQL + `
			AND b.id=r.booking_id AND s.specialist_identity_id<>$2::uuid AND b.client_identity_id<>$2::uuid
		)) AS refund_eligible
		FROM no_show_page r) q),
		'no_show_financial_review_page',jsonb_build_object(
			'total_cases',(SELECT count(*) FROM no_show_base),'page_size',100,'after',$3,
			'next_cursor',CASE WHEN (SELECT count(*) FROM no_show_batch)>100
			THEN (SELECT order_id::text FROM no_show_page ORDER BY ends_at ASC,booking_id DESC,order_id DESC LIMIT 1) ELSE '' END),
		'reconciliation',jsonb_build_object(
		'runs',(SELECT count(*) FROM finance_reconciliation_runs r CROSS JOIN bounds b WHERE r.started_at>=(b.today-($1::integer-1))::timestamp AT TIME ZONE 'UTC' AND r.started_at<=b.observed_at),
		'matched_results',(SELECT count(*) FROM reconciliation_results WHERE outcome='MATCHED'),
		'mismatch_results',(SELECT count(*) FROM reconciliation_results WHERE outcome='MISMATCH'),
		'needs_recheck',(SELECT pending FROM reconciliation_recheck),
		'open_discrepancies',(SELECT count(*) FROM finance_reconciliation_discrepancies d WHERE NOT EXISTS(SELECT 1 FROM finance_discrepancy_resolutions x WHERE x.discrepancy_id=d.id)))), ($3='' OR EXISTS(SELECT 1 FROM no_show_anchor))`

// payoutReviewQueue is a bounded operator read model, not an execution queue.
// A blocked decision before dispatch, or a historical ALLOW without verified
// outgoing evidence, requires inspection, never blind resubmission. Use
// exactly the specialist's payout status owner.
// Transport evidence is shown separately and never upgrades the payout status.
// BankPayoutObservation is limited to already-bound provider evidence. No
// credentials, card data, request payload or new bank request are exposed.
type bankPayoutObservation struct {
	PaymentID           string     `json:"payment_id"`
	OrderID             string     `json:"order_id"`
	DealID              string     `json:"deal_id"`
	InitStatus          string     `json:"init_status"`
	InitReportedAt      time.Time  `json:"init_reported_at"`
	CompletedReportedAt *time.Time `json:"completed_reported_at,omitempty"`
	RejectedReportedAt  *time.Time `json:"rejected_reported_at,omitempty"`
}

func bankPayoutObservationTx(ctx context.Context, tx *sql.Tx, instructionID string) (*bankPayoutObservation, error) {
	var observation bankPayoutObservation
	var completed, rejected sql.NullTime
	err := tx.QueryRowContext(ctx, `
WITH initiation AS (
 SELECT e.* FROM finance_provider_evidence e
 JOIN finance_payout_receipt_bindings b ON b.provider_instance_id=e.provider_instance_id
  AND b.receipt_reference=e.bank_payment_id AND b.settlement_instruction_id=e.settlement_instruction_id
 WHERE e.settlement_instruction_id=$1::uuid AND e.evidence_kind='PAYOUT_ACCEPTED' AND e.bank_observation_source='INIT'
 ORDER BY e.occurred_at DESC,e.received_at DESC,e.id DESC LIMIT 1
)
SELECT a.bank_payment_id,a.bank_order_id,a.bank_deal_id,a.bank_status,a.occurred_at,
 MAX(e.occurred_at) FILTER(WHERE e.evidence_kind='PAYOUT_EXECUTED' AND e.bank_status='COMPLETED'),
 MAX(e.occurred_at) FILTER(WHERE e.evidence_kind='PAYOUT_FAILED' AND e.bank_status='REJECTED')
FROM initiation a
LEFT JOIN finance_provider_evidence e ON e.settlement_instruction_id=a.settlement_instruction_id
 AND e.provider_instance_id=a.provider_instance_id AND e.bank_payout_decision_id=a.bank_payout_decision_id
 AND e.bank_payment_id=a.bank_payment_id AND e.bank_order_id=a.bank_order_id AND e.bank_deal_id=a.bank_deal_id
 AND e.bank_observation_source='GET_STATE'
GROUP BY a.bank_payment_id,a.bank_order_id,a.bank_deal_id,a.bank_status,a.occurred_at`, instructionID).
		Scan(&observation.PaymentID, &observation.OrderID, &observation.DealID, &observation.InitStatus, &observation.InitReportedAt, &completed, &rejected)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if completed.Valid {
		observation.CompletedReportedAt = &completed.Time
	}
	if rejected.Valid {
		observation.RejectedReportedAt = &rejected.Time
	}
	return &observation, nil
}

type payoutReviewItem struct {
	InstructionID    string                 `json:"instruction_id"`
	OrderID          string                 `json:"order_id"`
	AmountMinor      string                 `json:"amount_minor"`
	Currency         string                 `json:"currency"`
	Status           string                 `json:"status"`
	Reason           string                 `json:"reason"`
	Reconciliation   string                 `json:"reconciliation"`
	DispatchStatus   string                 `json:"dispatch_status"`
	DispatchAttempts int                    `json:"dispatch_attempts"`
	BankObservation  *bankPayoutObservation `json:"bank_observation,omitempty"`
}

type payoutReviewQueue struct {
	ObservedCandidates int64              `json:"observed_candidates"`
	Items              []payoutReviewItem `json:"items"`
	NextCursor         string             `json:"next_cursor"`
}

func financePayoutReviewTx(ctx context.Context, tx *sql.Tx, after string) (payoutReviewQueue, error) {
	out := payoutReviewQueue{Items: []payoutReviewItem{}}
	if after != "" {
		if !financeUUIDPattern.MatchString(after) {
			return out, errors.New("invalid payout review cursor")
		}
		// The cursor names an immutable instruction, not a mutable queue
		// index. A payout confirmed since page one remains a valid boundary.
		var exists bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM finance_settlement_instructions WHERE id=$1::uuid)`, after).Scan(&exists); err != nil {
			return out, err
		}
		if !exists {
			return out, errors.New("unknown payout review cursor")
		}
	}
	rows, err := tx.QueryContext(ctx, `
SELECT i.id::text, i.order_id::text, s.specialist_identity_id::text,
       i.beneficiary_amount_minor::text, i.currency, count(*) OVER(),
       CASE
         WHEN NOT authorization_state.allowed THEN 'AUTHORIZATION_BLOCKED'
         WHEN e.event_id IS NULL THEN 'INSTRUCTION_EVENT_MISSING'
         WHEN r.event_id IS NOT NULL AND e.delivery_status='DELIVERED' THEN 'GATEWAY_RECEIPT_CONFIRMED'
         WHEN r.event_id IS NOT NULL THEN 'GATEWAY_RECEIPT_PENDING_ACK'
         WHEN e.delivery_status='DELIVERED' THEN 'DELIVERY_RECEIPT_MISSING'
         WHEN e.attempts>0 THEN 'DELIVERY_RETRY_PENDING'
         ELSE 'DELIVERY_PENDING'
       END, CASE WHEN authorization_state.allowed THEN COALESCE(e.attempts,0) ELSE 0 END
FROM finance_settlement_instructions i
JOIN orders o ON o.id=i.order_id JOIN bookings b ON b.id=o.booking_id JOIN booking_slots s ON s.id=b.slot_id
JOIN LATERAL (SELECT count(*) AS decision_count, COALESCE(bool_or(d.decision='ALLOW'),FALSE) AS allowed
 FROM finance_payout_decisions d WHERE d.settlement_instruction_id=i.id) authorization_state ON true
LEFT JOIN outbox_events e ON e.idempotency_key='finance-payout-requested:'||i.id::text
    AND e.event_type='finance.payout_instruction.requested' AND e.aggregate_ref='settlement/'||i.id::text AND e.producer='finance-r4'
LEFT JOIN event_gateway_receipts r ON r.event_id=e.event_id AND r.idempotency_key=e.idempotency_key
    AND r.event_type=e.event_type AND r.aggregate_ref=e.aggregate_ref
WHERE i.beneficiary_amount_minor>0 AND authorization_state.decision_count>0
AND NOT EXISTS(SELECT 1 FROM finance_authorized_payout_evidence e WHERE e.settlement_instruction_id=i.id)
AND ($1='' OR (i.created_at,i.id) > (
    SELECT cursor.created_at,cursor.id FROM finance_settlement_instructions cursor WHERE cursor.id=NULLIF($1,'')::uuid))
ORDER BY i.created_at, i.id LIMIT 21`, after)
	if err != nil {
		return out, err
	}
	type candidate struct {
		item     payoutReviewItem
		identity string
	}
	var candidates []candidate
	for rows.Next() {
		var c candidate
		if err = rows.Scan(&c.item.InstructionID, &c.item.OrderID, &c.identity, &c.item.AmountMinor, &c.item.Currency, &out.ObservedCandidates, &c.item.DispatchStatus, &c.item.DispatchAttempts); err != nil {
			rows.Close()
			return out, err
		}
		candidates = append(candidates, c)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return out, err
	}
	if len(candidates) > 20 {
		out.NextCursor = candidates[19].item.InstructionID
		candidates = candidates[:20]
	}
	for _, c := range candidates {
		// Observations are append-only. Read them first so the shared status
		// owner sees at least these reports under READ COMMITTED. Do not
		// change admin authorization's lock/snapshot contract.
		c.item.BankObservation, err = bankPayoutObservationTx(ctx, tx, c.item.InstructionID)
		if err != nil {
			return out, err
		}
		status, err := readFinanceOrderStatusTx(ctx, tx, c.item.OrderID, c.identity)
		if err != nil {
			return out, err
		}
		if status == nil {
			return out, errors.New("payout review order disappeared")
		}
		if status.PayoutStatus == "PROVIDER_PAID_OUT" {
			continue // authentic proof arrived between candidate selection and readback
		}
		c.item.Status, c.item.Reason, c.item.Reconciliation = status.PayoutStatus, status.PayoutReasonCode, status.ReconciliationOutcome
		if c.item.DispatchStatus == "AUTHORIZATION_BLOCKED" && (status.PayoutStatus == "INSTRUCTED" || c.item.BankObservation != nil) {
			// The worker may authorize the payout between the queue query and
			// readback. Do not mix the former block with a current instruction
			// or bank identity. The next refresh reads current transport state.
			c.item.DispatchStatus = "AUTHORIZATION_CHANGED_REFRESH"
		}
		if status.PayoutReasonCode == "PAYOUT_BANK_FINAL_STATUS_CONFLICT" &&
			(c.item.BankObservation == nil || c.item.BankObservation.CompletedReportedAt == nil || c.item.BankObservation.RejectedReportedAt == nil) {
			// A second signed result can arrive during status projection.
			c.item.BankObservation, err = bankPayoutObservationTx(ctx, tx, c.item.InstructionID)
			if err != nil {
				return out, err
			}
		}
		out.Items = append(out.Items, c.item)
	}
	return out, nil
}

// payoutReadback is an exact, audited view of the existing financial projection.
// Unlike the bounded review queue it includes already-confirmed payments.
type payoutReadback struct {
	InstructionID   string                 `json:"instruction_id"`
	OrderID         string                 `json:"order_id"`
	ObservedAt      time.Time              `json:"observed_at"`
	Status          *FinanceOrderStatus    `json:"status"`
	BankObservation *bankPayoutObservation `json:"bank_observation,omitempty"`
}

func (c *Checker) PlatformAdminPayoutReadback(ctx context.Context, actor, instructionID string) (json.RawMessage, error) {
	if !financeUUIDPattern.MatchString(actor) {
		return nil, specialist.ErrOfferNotAuthorized
	}
	if !financeUUIDPattern.MatchString(instructionID) {
		return nil, errors.New("invalid payout instruction")
	}
	ctx, cancel := context.WithTimeout(ctx, specialistWriteTimeout)
	defer cancel()
	tx, err := c.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err := authorizePlatformAdminRead(ctx, tx, actor, "finance/payout/"+instructionID); err != nil {
		return nil, err
	}
	result, err := platformAdminPayoutReadbackTx(ctx, tx, instructionID)
	if err != nil {
		return nil, err
	}
	// Commit the access audit even for a missing instruction.
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	if result == nil {
		return nil, nil
	}
	return json.Marshal(result)
}

func platformAdminPayoutReadbackTx(ctx context.Context, tx *sql.Tx, instructionID string) (*payoutReadback, error) {
	result := &payoutReadback{InstructionID: instructionID}
	var specialistIdentity string
	var bankDeal bool
	err := tx.QueryRowContext(ctx, `
SELECT i.order_id::text,s.specialist_identity_id::text,
 EXISTS(SELECT 1 FROM bank_deal_bindings d WHERE d.payment_attempt_id=i.payment_attempt_id AND d.provider_config_id=i.provider_config_id)
FROM finance_settlement_instructions i JOIN orders o ON o.id=i.order_id
JOIN bookings b ON b.id=o.booking_id JOIN booking_slots s ON s.id=b.slot_id
WHERE i.id=$1::uuid`, instructionID).Scan(&result.OrderID, &specialistIdentity, &bankDeal)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	// The same status owner used by the specialist and the review queue.
	result.BankObservation, err = bankPayoutObservationTx(ctx, tx, instructionID)
	if err != nil {
		return nil, err
	}
	result.Status, err = readFinanceOrderStatusTx(ctx, tx, result.OrderID, specialistIdentity)
	if err != nil {
		return nil, err
	}
	if result.Status == nil {
		return nil, errors.New("payout readback order disappeared")
	}
	// A signed observation may arrive across these READ COMMITTED reads.
	// An authentic final conflict must be displayed with both observations;
	// a queue omission or gateway receipt is never the final payout proof.
	if result.Status.PayoutReasonCode == "PAYOUT_BANK_FINAL_STATUS_CONFLICT" ||
		result.Status.PayoutReasonCode == "PAYOUT_BANK_READBACK_PENDING" ||
		(result.Status.PayoutStatus == "PROVIDER_PAID_OUT" && (result.BankObservation == nil || result.BankObservation.CompletedReportedAt == nil)) {
		result.BankObservation, err = bankPayoutObservationTx(ctx, tx, instructionID)
		if err != nil {
			return nil, err
		}
	}
	// If a contradiction arrived after the shared status read, repeat that
	// same projector rather than returning a "paid" label beside a conflict.
	if result.BankObservation != nil && result.BankObservation.CompletedReportedAt != nil && result.BankObservation.RejectedReportedAt != nil &&
		result.Status.PayoutStatus == "PROVIDER_PAID_OUT" {
		result.Status, err = readFinanceOrderStatusTx(ctx, tx, result.OrderID, specialistIdentity)
		if err != nil || result.Status == nil || result.Status.PayoutStatus == "PROVIDER_PAID_OUT" {
			return nil, errors.New("payout readback has contradictory observations")
		}
	}
	if bankDeal && result.Status.PayoutStatus == "PROVIDER_PAID_OUT" &&
		(result.BankObservation == nil || result.BankObservation.CompletedReportedAt == nil || result.BankObservation.RejectedReportedAt != nil) {
		return nil, errors.New("confirmed bank payout lacks unambiguous exact readback")
	}
	result.ObservedAt = time.Now().UTC()
	return result, nil
}
