package runtimepostgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/marketcell"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/specialist"
)

// marketLiquidityTx is a single aggregate statement over canonical owners.
// Topic-level observations do not establish language-specific scale readiness.
// No individual client identifiers, intent text, or financial details leave SQL.
func marketLiquidityTx(ctx context.Context, tx *sql.Tx) (marketcell.LiquiditySnapshot, error) {
	out := marketcell.LiquiditySnapshot{
		WindowDays: 30, HorizonDays: 7, Scope: "RU_ONLINE_ADULT_TOPIC",
		Items: make([]marketcell.Diagnosis, 0, 4),
	}
	rows, err := tx.QueryContext(ctx, `
		WITH topics(topic) AS (VALUES ('anxiety'),('sleep'),('relationships'),('career')),
		eligible AS MATERIALIZED (
			SELECT o.id,o.topic_id,o.specialist_identity_id FROM specialist_bookable_offers o
			WHERE apgic_instant_supply_eligible(o.id)
		), free AS (
			SELECT s.id,o.topic_id,o.specialist_identity_id FROM booking_slots s
			JOIN eligible o ON o.id=s.specialist_offer_id AND o.specialist_identity_id=s.specialist_identity_id
			WHERE s.tenant_scope='specialist/live' AND s.exclusive
			AND s.starts_at>now()+interval '15 minutes' AND s.starts_at<=now()+interval '7 days'
			AND NOT EXISTS(SELECT 1 FROM booking_holds h WHERE h.slot_id=s.id AND h.state='ACTIVE' AND h.expires_at>now())
			AND NOT EXISTS(SELECT 1 FROM bookings b WHERE b.slot_id=s.id AND b.state IN ('HELD','PENDING_PAYMENT','CONFIRMED'))
		), demand AS (
			SELECT DISTINCT h.id,h.identity_id,t.topic FROM help_intents h
			JOIN topics t ON t.topic=ANY(h.topics)
			WHERE h.state='CONFIRMED' AND h.confirmed_at>=now()-interval '30 days' AND h.confirmed_at<=now()
			AND h.context->>'jurisdiction'='RU' AND h.context->>'format'='ONLINE' AND h.context->>'age_group'='ADULT'
			AND h.identity_id IS NOT NULL
		), booked AS (
			SELECT DISTINCT d.id,d.topic FROM demand d
			JOIN booking_holds h ON h.help_intent_id=d.id
			JOIN specialist_bookable_offers o ON o.id=h.specialist_offer_id AND o.topic_id=d.topic
			JOIN bookings b ON b.hold_id=h.id AND b.state IN ('CONFIRMED','COMPLETED','NO_SHOW')
		), terminal_bookings AS (
			SELECT o.topic_id,
				count(*) FILTER (WHERE b.state='COMPLETED') AS completed,
				count(*) FILTER (WHERE b.state='NO_SHOW') AS no_show,
				count(*) FILTER (WHERE b.state='CANCELLED') AS cancelled
			FROM bookings b JOIN booking_holds hold ON hold.id=b.hold_id
			JOIN specialist_bookable_offers o ON o.id=hold.specialist_offer_id
			JOIN help_intents h ON h.id=hold.help_intent_id
			WHERE b.state IN ('COMPLETED','NO_SHOW','CANCELLED')
			AND b.updated_at>=now()-interval '30 days' AND b.updated_at<=now()
			AND h.context->>'jurisdiction'='RU' AND h.context->>'format'='ONLINE' AND h.context->>'age_group'='ADULT'
			GROUP BY o.topic_id
		), service_reports AS (
			SELECT o.topic_id,
				count(*) FILTER (WHERE r.kind='COMPLAINT' AND d.outcome='CONFIRMED') AS complaints,
				count(*) FILTER (WHERE r.kind='SAFETY_REPORT' AND d.outcome='CONFIRMED') AS incidents,
				count(*) FILTER (WHERE d.report_id IS NULL) AS pending
			FROM booking_service_reports r JOIN bookings b ON b.id=r.booking_id
			JOIN booking_holds hold ON hold.id=b.hold_id
			JOIN specialist_bookable_offers o ON o.id=hold.specialist_offer_id
			JOIN help_intents h ON h.id=hold.help_intent_id
			LEFT JOIN booking_service_report_decisions d ON d.report_id=r.id AND d.decided_at<=now()
			WHERE r.created_at<=now()
			AND (d.report_id IS NULL OR d.decided_at>=now()-interval '30 days')
			AND h.context->>'jurisdiction'='RU' AND h.context->>'format'='ONLINE' AND h.context->>'age_group'='ADULT'
			GROUP BY o.topic_id
		), attributed_orders AS (
			SELECT ord.id,offer.topic_id FROM orders ord
			JOIN bookings b ON b.id=ord.booking_id
			JOIN booking_holds hold ON hold.id=b.hold_id
			JOIN specialist_bookable_offers offer ON offer.id=hold.specialist_offer_id
			JOIN help_intents h ON h.id=hold.help_intent_id
			WHERE ord.currency='RUB' AND h.context->>'jurisdiction'='RU'
			AND h.context->>'format'='ONLINE' AND h.context->>'age_group'='ADULT'
		), money_events AS (
			SELECT o.topic_id,l.id,l.amount_minor,'capture' AS kind
			FROM attributed_orders o JOIN payment_attempts p ON p.order_id=o.id AND p.currency='RUB'
			JOIN payment_effects e ON e.attempt_id=p.id AND e.effect_kind='CAPTURED'
			JOIN ledger_entries l ON l.id=e.ledger_entry_id AND l.currency=p.currency
				AND l.amount_minor=p.amount_minor AND l.provider_evidence_ref=e.provider_evidence_ref
			WHERE l.occurred_at>=now()-interval '30 days' AND l.occurred_at<=now()
			UNION ALL
			SELECT o.topic_id,l.id,l.amount_minor,'refund' AS kind
			FROM attributed_orders o JOIN refund_requests r ON r.order_id=o.id AND r.currency='RUB'
			JOIN refund_effects e ON e.refund_request_id=r.id
			JOIN ledger_entries l ON l.id=e.ledger_entry_id AND l.currency=r.currency
				AND l.amount_minor=r.amount_minor AND l.provider_evidence_ref=e.provider_evidence_ref
			WHERE l.occurred_at>=now()-interval '30 days' AND l.occurred_at<=now()
		), money_totals AS (
			SELECT topic_id,
				sum(amount_minor) FILTER (WHERE kind='capture')::text AS captured,
				sum(amount_minor) FILTER (WHERE kind='refund')::text AS refunded
			FROM (SELECT DISTINCT topic_id,id,amount_minor,kind FROM money_events) unique_events
			GROUP BY topic_id
		), reconciled AS (
			SELECT DISTINCT ON (s.id) o.topic_id,s.id,r.outcome,r.provider_fee_minor,r.decided_at
			FROM attributed_orders o JOIN finance_settlement_instructions s ON s.order_id=o.id AND s.currency='RUB'
			JOIN finance_reconciliation_results r ON r.settlement_instruction_id=s.id AND r.currency=s.currency
			WHERE r.decided_at<=now()
			ORDER BY s.id,r.decided_at DESC,r.id DESC
		), reconciled_totals AS (
			SELECT topic_id,
				count(*) FILTER (WHERE outcome='MATCHED') AS matched,
				count(*) FILTER (WHERE outcome='MISMATCH') AS mismatched,
				sum(provider_fee_minor) FILTER (WHERE outcome='MATCHED')::text AS provider_fees
			FROM reconciled WHERE decided_at>=now()-interval '30 days' GROUP BY topic_id
		), dispute_totals AS (
			SELECT o.topic_id,
				sum(d.amount_minor) FILTER (WHERE d.kind='CHARGEBACK')::text AS chargebacks,
				sum(d.amount_minor) FILTER (WHERE d.kind='REFUND')::text AS dispute_refunds,
				sum(d.amount_minor) FILTER (WHERE d.kind='REVERSAL')::text AS reversals
			FROM attributed_orders o JOIN finance_settlement_instructions s ON s.order_id=o.id AND s.currency='RUB'
			JOIN finance_dispute_effects d ON d.settlement_instruction_id=s.id AND d.currency=s.currency
			JOIN ledger_entries l ON l.id=d.ledger_entry_id AND l.currency=d.currency AND l.amount_minor=d.amount_minor
			WHERE d.occurred_at>=now()-interval '30 days' AND d.occurred_at<=now()
			GROUP BY o.topic_id
		), dispatch_latency AS (
			SELECT d.topic_id, count(*) AS responded,
				count(*) FILTER (WHERE d.state='ACCEPTED') AS accepted,
				percentile_cont(0.95) WITHIN GROUP (ORDER BY extract(epoch FROM d.responded_at-d.offered_at)/60.0) AS response_p95,
				percentile_cont(0.95) WITHIN GROUP (ORDER BY extract(epoch FROM d.responded_at-d.offered_at)/60.0)
					FILTER (WHERE d.state='ACCEPTED') AS acceptance_p95
			FROM instant_dispatches d JOIN help_intents h ON h.id=d.help_intent_id
			WHERE d.state IN ('ACCEPTED','DECLINED') AND d.offered_at>=now()-interval '30 days'
			AND d.responded_at>=d.offered_at AND d.responded_at<=now()
			AND h.context->>'jurisdiction'='RU' AND h.context->>'format'='ONLINE' AND h.context->>'age_group'='ADULT'
			GROUP BY d.topic_id
		)
		SELECT now(),t.topic,
			(SELECT count(*) FROM demand d WHERE d.topic=t.topic),
			(SELECT count(DISTINCT d.identity_id) FROM demand d WHERE d.topic=t.topic),
			(SELECT count(*) FROM booked b WHERE b.topic=t.topic),
			(SELECT count(DISTINCT e.specialist_identity_id) FROM eligible e WHERE e.topic_id=t.topic),
			(SELECT count(DISTINCT f.specialist_identity_id) FROM free f WHERE f.topic_id=t.topic),
			(SELECT count(*) FROM free f WHERE f.topic_id=t.topic),
			(SELECT count(DISTINCT p.specialist_identity_id) FROM instant_presence p JOIN eligible e ON e.id=p.offer_id AND e.specialist_identity_id=p.specialist_identity_id
			 WHERE e.topic_id=t.topic AND p.state='AVAILABLE_NOW' AND p.available_until>now()),
			COALESCE(lat.responded,0),COALESCE(lat.accepted,0),lat.response_p95,lat.acceptance_p95,
			COALESCE(tb.completed,0),COALESCE(tb.no_show,0),COALESCE(tb.cancelled,0),mt.captured,mt.refunded,
			COALESCE(sr.complaints,0),COALESCE(sr.incidents,0),COALESCE(sr.pending,0),
			COALESCE(rt.matched,0),COALESCE(rt.mismatched,0),rt.provider_fees,dt.chargebacks,dt.dispute_refunds,dt.reversals
		FROM topics t LEFT JOIN dispatch_latency lat ON lat.topic_id=t.topic
		LEFT JOIN terminal_bookings tb ON tb.topic_id=t.topic
		LEFT JOIN money_totals mt ON mt.topic_id=t.topic
		LEFT JOIN service_reports sr ON sr.topic_id=t.topic
		LEFT JOIN reconciled_totals rt ON rt.topic_id=t.topic
		LEFT JOIN dispute_totals dt ON dt.topic_id=t.topic ORDER BY t.topic`)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var o marketcell.Observation
		if err = rows.Scan(&out.ObservedAt, &o.Topic, &o.ConfirmedIntents, &o.DistinctClients, &o.BookedIntents,
			&o.EligibleSpecialists, &o.BookableSpecialists, &o.FreeSlots, &o.DutySpecialists,
			&o.RespondedDispatches, &o.AcceptedDispatches, &o.ResponseLatency, &o.AcceptanceLatency,
			&o.CompletedBookings, &o.NoShowBookings, &o.CancelledBookings, &o.CapturedMinor, &o.RefundedMinor,
			&o.ConfirmedComplaints, &o.ConfirmedIncidents, &o.PendingReports,
			&o.MatchedSettlements, &o.MismatchedSettlements, &o.ProviderFeesMinor, &o.ChargebacksMinor, &o.DisputeRefundsMinor, &o.ReversalsMinor); err != nil {
			return out, err
		}
		out.Items = append(out.Items, marketcell.DiagnoseAt(o, out.ObservedAt))
	}
	return out, rows.Err()
}

// SpecialistMarketLiquidity exposes only coarse aggregate signals and only
// to an active specialist. Small cohorts are suppressed before returning data.
func (c *Checker) SpecialistMarketLiquidity(ctx context.Context, actor string) (marketcell.LiquiditySnapshot, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return marketcell.LiquiditySnapshot{}, err
	}
	defer tx.Rollback()
	if err = lockActiveSpecialistIdentityTx(ctx, tx, actor); err != nil {
		return marketcell.LiquiditySnapshot{}, err
	}
	var allowed bool
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM specialist_profiles WHERE identity_id=$1::uuid)
		AND NOT apgic_account_restricted($1::uuid)`, actor).Scan(&allowed); err != nil {
		return marketcell.LiquiditySnapshot{}, err
	}
	if !allowed {
		return marketcell.LiquiditySnapshot{}, specialist.ErrOfferNotAuthorized
	}
	out, err := marketLiquidityTx(ctx, tx)
	if err != nil {
		return out, err
	}
	filtered := out.Items[:0]
	for _, item := range out.Items {
		if item.DistinctClients >= 10 {
			item.RespondedDispatches = 0
			item.AcceptedDispatches = 0
			item.ResponseP95 = nil
			item.AcceptanceP95 = nil
			item.BookingShare = nil
			item.CompletedBookings = 0
			item.NoShowBookings = 0
			item.CancelledBookings = 0
			item.NoShowShare = nil
			item.CancellationShare = nil
			item.CapturedMinor = nil
			item.RefundedMinor = nil
			item.ConfirmedComplaints = nil
			item.ConfirmedIncidents = nil
			item.PendingReports = nil
			item.MatchedSettlements = nil
			item.MismatchedSettlements = nil
			item.ProviderFeesMinor = nil
			item.ChargebacksMinor = nil
			item.DisputeRefundsMinor = nil
			item.ReversalsMinor = nil
			filtered = append(filtered, item)
		}
	}
	out.Items = filtered
	return out, tx.Commit()
}

// recordMarketLiquidityTx keeps the first actual observation of each UTC hour.
// Only the scheduled collector writes this aggregate diagnostic history.
func recordMarketLiquidityTx(ctx context.Context, tx *sql.Tx, snapshot marketcell.LiquiditySnapshot) error {
	raw, err := json.Marshal(snapshot)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO market_liquidity_observations
		(bucket_hour,scope,observed_at,projection_version,snapshot)
		VALUES(date_trunc('hour',$1::timestamptz,'UTC'),$2,$1,'market-liquidity-v1',$3::jsonb)
		ON CONFLICT(scope,bucket_hour) DO NOTHING`, snapshot.ObservedAt, snapshot.Scope, string(raw))
	return err
}

// marketLiquidityHistoryTx returns observed hours only, never interpolated data.
func marketLiquidityHistoryTx(ctx context.Context, tx *sql.Tx) (json.RawMessage, error) {
	var raw []byte
	err := tx.QueryRowContext(ctx, `SELECT COALESCE(jsonb_agg(snapshot ORDER BY observed_at DESC),'[]'::jsonb)
		FROM (SELECT snapshot,observed_at FROM market_liquidity_observations
		WHERE scope='RU_ONLINE_ADULT_TOPIC' AND bucket_hour>=now()-interval '7 days'
		ORDER BY bucket_hour DESC LIMIT 168) history`).Scan(&raw)
	return json.RawMessage(raw), err
}

// CollectMarketLiquidity records at most one snapshot per UTC hour across
// worker replicas. The transaction lock prevents redundant expensive scans.
func (c *Checker) CollectMarketLiquidity(parent context.Context) (int, error) {
	ctx, cancel := context.WithTimeout(parent, 5*time.Second)
	defer cancel()
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var locked bool
	if err = tx.QueryRowContext(ctx, "SELECT pg_try_advisory_xact_lock(hashtextextended('apgic:market-liquidity',0))").Scan(&locked); err != nil {
		return 0, err
	}
	if !locked {
		return 0, nil
	}
	var exists bool
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM market_liquidity_observations
		WHERE scope='RU_ONLINE_ADULT_TOPIC' AND bucket_hour=date_trunc('hour',now(),'UTC'))`).Scan(&exists); err != nil {
		return 0, err
	}
	if exists {
		return 0, tx.Commit()
	}
	snapshot, err := marketLiquidityTx(ctx, tx)
	if err != nil {
		return 0, err
	}
	if err = recordMarketLiquidityTx(ctx, tx, snapshot); err != nil {
		return 0, err
	}
	if err = tx.Commit(); err != nil {
		return 0, err
	}
	return len(snapshot.Items), nil
}
