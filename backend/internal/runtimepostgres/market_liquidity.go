package runtimepostgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/marketcell"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/persistentid"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/specialist"
)

// marketLiquidityTx is a single aggregate statement over canonical owners.
// Topic-level observations do not establish language-specific scale readiness.
// No individual client identifiers, intent text, or financial details leave SQL.
func marketLiquidityTx(ctx context.Context, tx *sql.Tx) (marketcell.LiquiditySnapshot, error) {
	return marketLiquidityScopedTx(ctx, tx, "")
}

// The same projection serves diagnostic and explicitly Russian-language cells.
// A blank language preserves the historical diagnostic scope.
func marketLiquidityScopedTx(ctx context.Context, tx *sql.Tx, language string) (marketcell.LiquiditySnapshot, error) {
	out := marketcell.LiquiditySnapshot{
		WindowDays: 30, HorizonDays: 7, Scope: "RU_ONLINE_ADULT_TOPIC",
		Items: make([]marketcell.Diagnosis, 0, 4),
	}
	if language != "" {
		out.Scope = "RU_ONLINE_ADULT_RU_TOPIC"
	}
	rows, err := tx.QueryContext(ctx, `
		WITH topics(topic) AS (VALUES ('anxiety'),('sleep'),('relationships'),('career')),
		eligible AS MATERIALIZED (
			SELECT o.id,o.topic_id,o.specialist_identity_id FROM specialist_bookable_offers o
			WHERE apgic_instant_supply_eligible(o.id)
			AND ($1='' OR EXISTS (SELECT 1 FROM specialist_public_details pd
				WHERE pd.specialist_id=o.specialist_id AND $1=ANY(pd.languages)))
		), free AS (
			SELECT s.id,o.topic_id,o.specialist_identity_id,s.starts_at FROM booking_slots s
			JOIN eligible o ON o.id=s.specialist_offer_id AND o.specialist_identity_id=s.specialist_identity_id
			WHERE s.tenant_scope='specialist/live' AND s.exclusive
			AND s.starts_at>now()+interval '15 minutes' AND s.starts_at<=now()+interval '7 days'
			AND NOT EXISTS(SELECT 1 FROM booking_holds h WHERE h.slot_id=s.id AND h.state='ACTIVE' AND h.expires_at>now())
			AND NOT EXISTS(SELECT 1 FROM bookings b WHERE b.slot_id=s.id AND b.state IN ('HELD','PENDING_PAYMENT','CONFIRMED','COMPLETED','NO_SHOW'))
		), supply_activity AS (
			SELECT e.topic_id,count(DISTINCT e.specialist_identity_id) AS active
			FROM eligible e JOIN booking_holds h ON h.specialist_offer_id=e.id
			JOIN bookings b ON b.hold_id=h.id
			JOIN consultation_sessions cs ON cs.booking_id=b.id AND cs.state='COMPLETED'
			JOIN help_intents hi ON hi.id=h.help_intent_id
			WHERE ($1='' OR (hi.context->>'language'=$1 AND hi.context->>'jurisdiction'='RU'
				AND hi.context->>'format'='ONLINE' AND hi.context->>'age_group'='ADULT'))
			AND b.state='COMPLETED' AND b.updated_at>=now()-interval '30 days'
			AND b.updated_at<=now()
			GROUP BY e.topic_id
		), next_slots AS (
			SELECT topic_id,specialist_identity_id,min(starts_at) AS next_at
			FROM free GROUP BY topic_id,specialist_identity_id
		), slot_latency AS (
			SELECT topic_id,
				percentile_cont(0.5) WITHIN GROUP (ORDER BY extract(epoch FROM next_at-now())/60.0) AS median_minutes,
				percentile_cont(0.95) WITHIN GROUP (ORDER BY extract(epoch FROM next_at-now())/60.0) AS p95_minutes
			FROM next_slots GROUP BY topic_id
		), demand AS (
			SELECT DISTINCT h.id,h.identity_id,t.topic FROM help_intents h
			JOIN topics t ON t.topic=ANY(h.topics)
			WHERE h.state='CONFIRMED' AND h.confirmed_at>=now()-interval '30 days' AND h.confirmed_at<=now()
			AND h.context->>'jurisdiction'='RU' AND h.context->>'format'='ONLINE' AND h.context->>'age_group'='ADULT' AND ($1='' OR h.context->>'language'=$1)
			AND h.identity_id IS NOT NULL AND ($1='' OR cardinality(h.topics)=1)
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
			AND h.context->>'jurisdiction'='RU' AND h.context->>'format'='ONLINE' AND h.context->>'age_group'='ADULT' AND ($1='' OR h.context->>'language'=$1)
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
			AND h.context->>'jurisdiction'='RU' AND h.context->>'format'='ONLINE' AND h.context->>'age_group'='ADULT' AND ($1='' OR h.context->>'language'=$1)
			GROUP BY o.topic_id
		), reviewed_booking_cohort AS (
			SELECT o.topic_id,
				count(DISTINCT b.id) AS cohort,
				count(DISTINCT b.id) FILTER (WHERE cv.review_id IS NOT NULL) AS covered,
				count(DISTINCT b.id) FILTER (WHERE r.kind='COMPLAINT' AND d.outcome='CONFIRMED') AS complaints,
				count(DISTINCT b.id) FILTER (WHERE r.kind='SAFETY_REPORT' AND d.outcome='CONFIRMED') AS incidents,
				count(DISTINCT r.id) FILTER (WHERE d.report_id IS NULL) AS pending
			FROM bookings b JOIN booking_holds hold ON hold.id=b.hold_id
			JOIN specialist_bookable_offers o ON o.id=hold.specialist_offer_id
			JOIN help_intents h ON h.id=hold.help_intent_id
			LEFT JOIN booking_service_current_coverage cv ON cv.booking_id=b.id
			LEFT JOIN booking_service_reports r ON r.booking_id=b.id AND r.created_at<=now()
			LEFT JOIN booking_service_report_decisions d ON d.report_id=r.id AND d.decided_at<=now()
			WHERE b.state='COMPLETED' AND b.updated_at>=now()-interval '30 days' AND b.updated_at<=now()
			AND h.context->>'jurisdiction'='RU' AND h.context->>'format'='ONLINE' AND h.context->>'age_group'='ADULT' AND ($1='' OR h.context->>'language'=$1)
			GROUP BY o.topic_id
		), attributed_orders AS (
			SELECT ord.id,offer.topic_id FROM orders ord
			JOIN bookings b ON b.id=ord.booking_id
			JOIN booking_holds hold ON hold.id=b.hold_id
			JOIN specialist_bookable_offers offer ON offer.id=hold.specialist_offer_id
			JOIN help_intents h ON h.id=hold.help_intent_id
			WHERE ord.currency='RUB' AND h.context->>'jurisdiction'='RU'
			AND h.context->>'format'='ONLINE' AND h.context->>'age_group'='ADULT' AND ($1='' OR h.context->>'language'=$1)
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
		), reconciled_totals AS (
			SELECT o.topic_id,
				count(*) FILTER (WHERE f.outcome='MATCHED' AND f.decided_at<=now()) AS matched,
				count(*) FILTER (WHERE f.outcome='MISMATCH' AND f.decided_at<=now()) AS mismatched,
				count(*) FILTER (WHERE (f.reconciliation_id IS NULL OR f.decided_at>now())) AS pending,
				sum(f.provider_fee_minor) FILTER (WHERE f.outcome='MATCHED' AND f.decided_at<=now())::text AS provider_fees,
				sum(f.platform_fee_minor) FILTER (WHERE f.outcome='MATCHED' AND f.decided_at<=now())::text AS matched_platform_allocation
			FROM attributed_orders o JOIN finance_current_settlement_reconciliation f ON f.order_id=o.id AND f.currency='RUB'
			WHERE f.created_at>=now()-interval '30 days' AND f.created_at<=now()
			GROUP BY o.topic_id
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
		), variable_cost_totals AS (
			SELECT o.topic_id,sum(c.amount_minor)::text AS attributed_costs,
				count(DISTINCT c.order_id) AS orders_with_costs
			FROM attributed_orders o JOIN finance_attributed_variable_costs c ON c.order_id=o.id
			WHERE c.currency='RUB' AND c.occurred_at>=now()-interval '30 days'
			AND c.occurred_at<=now() AND c.recorded_at<=now()
			GROUP BY o.topic_id
		), variable_cost_coverage AS (
			SELECT o.topic_id,
				count(*) FILTER (WHERE c.coverage_state<>'ATTRIBUTED' OR c.recorded_at>now()) AS unresolved,
				sum(c.amount_minor) FILTER (WHERE c.coverage_state<>'ATTRIBUTED' OR c.recorded_at>now())::text AS unresolved_minor
			FROM attributed_orders o JOIN finance_variable_cost_coverage c ON c.order_id=o.id
			WHERE c.currency='RUB' AND c.occurred_at>=now()-interval '30 days' AND c.occurred_at<=now()
			GROUP BY o.topic_id
		), contribution_diagnostics AS (
			SELECT o.topic_id,count(*) AS cohort_orders,
				count(c.observed_residual_minor) AS measured_orders,
				sum(c.observed_residual_minor)::text AS observed_residual
			FROM attributed_orders o JOIN finance_observed_order_contribution c ON c.order_id=o.id
			WHERE c.currency='RUB' AND c.created_at>=now()-interval '30 days' AND c.created_at<=now()
			GROUP BY o.topic_id
		), attested_contribution AS (
			SELECT o.topic_id,count(*) AS cohort_orders,
				count(c.contribution_minor) AS reviewed_orders,
				CASE WHEN count(*)=count(c.contribution_minor) THEN sum(c.contribution_minor)::text END AS contribution_minor,
				CASE WHEN count(*)=count(c.contribution_minor) AND sum(c.platform_fee_minor)>0
					THEN (100*sum(c.contribution_minor)/NULLIF(sum(c.platform_fee_minor),0))::double precision END AS contribution_percent
			FROM attributed_orders o JOIN orders ord ON ord.id=o.id
			LEFT JOIN finance_attested_order_contribution c ON c.order_id=o.id AND c.currency=ord.currency
			WHERE EXISTS (
				SELECT 1 FROM payment_attempts p JOIN payment_effects e ON e.attempt_id=p.id AND e.effect_kind='CAPTURED'
				JOIN ledger_entries l ON l.id=e.ledger_entry_id AND l.currency=p.currency
					AND l.amount_minor=p.amount_minor AND l.provider_evidence_ref=e.provider_evidence_ref
				WHERE p.order_id=o.id AND p.currency=ord.currency
				AND l.occurred_at>=now()-interval '30 days' AND l.occurred_at<=now()
			)
			GROUP BY o.topic_id
		), mature_intent_outcomes AS (
			SELECT d.topic,count(*) AS cohort,
				count(*) FILTER (WHERE EXISTS (
					SELECT 1 FROM booking_holds hold
					JOIN specialist_bookable_offers offer ON offer.id=hold.specialist_offer_id AND offer.topic_id=d.topic
					JOIN bookings b ON b.hold_id=hold.id AND b.state='COMPLETED'
					JOIN consultation_sessions cs ON cs.booking_id=b.id AND cs.state='COMPLETED'
					WHERE hold.help_intent_id=d.id AND b.updated_at<=now()
				)) AS fulfilled,
				count(*) FILTER (WHERE EXISTS (
					SELECT 1 FROM booking_holds hold LEFT JOIN bookings b ON b.hold_id=hold.id
					WHERE hold.help_intent_id=d.id AND
					(b.state IN ('HELD','PENDING_PAYMENT','CONFIRMED') OR
					 (hold.state='ACTIVE' AND hold.expires_at>now()) OR
					 (b.state='COMPLETED' AND NOT EXISTS (
						SELECT 1 FROM consultation_sessions cs WHERE cs.booking_id=b.id AND cs.state='COMPLETED')))
				) OR EXISTS (
					SELECT 1 FROM instant_dispatches i WHERE i.help_intent_id=d.id
					AND i.state IN ('OFFERED','ACCEPTED')
					AND NOT EXISTS (SELECT 1 FROM instant_booking_links l JOIN bookings b ON b.id=l.booking_id
						WHERE l.dispatch_id=i.id AND b.state IN ('COMPLETED','NO_SHOW','CANCELLED','EXPIRED'))
				) OR NOT EXISTS (
					SELECT 1 FROM booking_holds hold JOIN bookings b ON b.hold_id=hold.id
					WHERE hold.help_intent_id=d.id AND b.state IN ('COMPLETED','NO_SHOW','CANCELLED','EXPIRED')
					UNION ALL
					SELECT 1 FROM instant_dispatches i WHERE i.help_intent_id=d.id
					AND i.state IN ('UNFILLED','DECLINED','EXPIRED','INVALIDATED','CANCELLED')
				)) AS pending
			FROM demand d JOIN help_intents h ON h.id=d.id
			WHERE cardinality(h.topics)=1 AND h.confirmed_at<=now()-interval '7 days'
			GROUP BY d.topic
		), dispatch_outcomes AS (
			SELECT h.topics[1] AS topic_id,
				count(*) FILTER (WHERE d.state='ACCEPTED') AS filled,
				count(*) FILTER (WHERE d.state IN ('ACCEPTED','UNFILLED','DECLINED','EXPIRED','INVALIDATED')) AS terminal
			FROM instant_dispatches d JOIN help_intents h ON h.id=d.help_intent_id
			WHERE cardinality(h.topics)=1 AND h.identity_id=d.client_identity_id
			AND h.context->>'jurisdiction'='RU' AND h.context->>'format'='ONLINE' AND h.context->>'age_group'='ADULT' AND ($1='' OR h.context->>'language'=$1)
			AND h.context->>'language'='ru' AND d.created_at>=now()-interval '30 days' AND d.created_at<=now()
			AND (d.topic_id=h.topics[1] OR (d.topic_id IS NULL AND d.state='UNFILLED'))
			GROUP BY h.topics[1]
		), dispatch_latency AS (
			SELECT d.topic_id, count(*) AS responded,
				count(*) FILTER (WHERE d.state='ACCEPTED') AS accepted,
				percentile_cont(0.95) WITHIN GROUP (ORDER BY extract(epoch FROM d.responded_at-d.offered_at)/60.0) AS response_p95,
				percentile_cont(0.95) WITHIN GROUP (ORDER BY extract(epoch FROM d.responded_at-d.offered_at)/60.0)
					FILTER (WHERE d.state='ACCEPTED') AS acceptance_p95
			FROM instant_dispatches d JOIN help_intents h ON h.id=d.help_intent_id
			WHERE d.state IN ('ACCEPTED','DECLINED') AND d.offered_at>=now()-interval '30 days'
			AND d.responded_at>=d.offered_at AND d.responded_at<=now()
			AND h.identity_id=d.client_identity_id AND d.topic_id=ANY(h.topics)
			AND ($1='' OR cardinality(h.topics)=1)
			AND h.context->>'jurisdiction'='RU' AND h.context->>'format'='ONLINE' AND h.context->>'age_group'='ADULT' AND ($1='' OR h.context->>'language'=$1)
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
			COALESCE(rt.matched,0),COALESCE(rt.mismatched,0),rt.provider_fees,COALESCE(rt.pending,0),rt.matched_platform_allocation,dt.chargebacks,dt.dispute_refunds,dt.reversals,
			vc.attributed_costs,COALESCE(vc.orders_with_costs,0),COALESCE(cc.unresolved,0),cc.unresolved_minor,
			COALESCE(cd.cohort_orders,0),COALESCE(cd.measured_orders,0),cd.observed_residual,
			COALESCE(ac.cohort_orders,0),COALESCE(ac.reviewed_orders,0),ac.contribution_minor,ac.contribution_percent,
			COALESCE(sa.active,0),sl.median_minutes,sl.p95_minutes,
			(100.0*do_.filled/NULLIF(do_.terminal,0))::double precision,
			(100.0*(do_.terminal-do_.filled)/NULLIF(do_.terminal,0))::double precision,
			COALESCE(rc.cohort>0 AND rc.covered=rc.cohort AND rc.pending=0,false),
			CASE WHEN rc.pending=0 THEN (100.0*rc.complaints/NULLIF(rc.cohort,0))::double precision END,
			CASE WHEN rc.pending=0 THEN (100.0*rc.incidents/NULLIF(rc.cohort,0))::double precision END,
			CASE WHEN mio.pending=0 THEN (100.0*mio.fulfilled/NULLIF(mio.cohort,0))::double precision END,
			CASE WHEN mio.pending=0 THEN (100.0*(mio.cohort-mio.fulfilled)/NULLIF(mio.cohort,0))::double precision END
		FROM topics t LEFT JOIN dispatch_latency lat ON lat.topic_id=t.topic
		LEFT JOIN terminal_bookings tb ON tb.topic_id=t.topic
		LEFT JOIN money_totals mt ON mt.topic_id=t.topic
		LEFT JOIN service_reports sr ON sr.topic_id=t.topic
		LEFT JOIN reconciled_totals rt ON rt.topic_id=t.topic
		LEFT JOIN dispute_totals dt ON dt.topic_id=t.topic
		LEFT JOIN variable_cost_totals vc ON vc.topic_id=t.topic
		LEFT JOIN variable_cost_coverage cc ON cc.topic_id=t.topic
		LEFT JOIN contribution_diagnostics cd ON cd.topic_id=t.topic
		LEFT JOIN attested_contribution ac ON ac.topic_id=t.topic
		LEFT JOIN supply_activity sa ON sa.topic_id=t.topic
		LEFT JOIN slot_latency sl ON sl.topic_id=t.topic
		LEFT JOIN dispatch_outcomes do_ ON do_.topic_id=t.topic
		LEFT JOIN reviewed_booking_cohort rc ON rc.topic_id=t.topic
		LEFT JOIN mature_intent_outcomes mio ON mio.topic=t.topic ORDER BY t.topic`, language)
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
			&o.MatchedSettlements, &o.MismatchedSettlements, &o.ProviderFeesMinor, &o.PendingSettlements, &o.MatchedPlatformAllocationMinor, &o.ChargebacksMinor, &o.DisputeRefundsMinor, &o.ReversalsMinor, &o.AttributedVariableCostsMinor, &o.OrdersWithAttributedCosts, &o.UnresolvedCostEntries, &o.UnresolvedCostMinor, &o.ContributionCohortOrders, &o.ContributionMeasuredOrders, &o.ObservedResidualMinor, &o.AttestedContributionCohortOrders, &o.AttestedContributionReviewedOrders, &o.AttestedContributionMinor, &o.AttestedContributionPercent, &o.RecentlyCompletedSpecialists, &o.NextSlotMedianMinutes, &o.NextSlotP95Minutes, &o.ObservedFillPercent, &o.ObservedUnfilledPercent, &o.ServiceCoverageComplete, &o.ObservedComplaintPercent, &o.ObservedSafetyPercent, &o.MatureIntentFulfilledPercent, &o.MatureIntentUnfulfilledPercent); err != nil {
			return out, err
		}
		out.Items = append(out.Items, marketcell.DiagnoseAt(o, out.ObservedAt))
	}
	return out, rows.Err()
}

// SpecialistMarketLiquidity exposes only coarse aggregate signals and only
// to an active specialist. Small cohorts are suppressed before returning data.
func (c *Checker) SpecialistMarketLiquidity(ctx context.Context, actor string) (marketcell.SpecialistSignals, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return marketcell.SpecialistSignals{}, err
	}
	defer tx.Rollback()
	if err = lockActiveSpecialistIdentityTx(ctx, tx, actor); err != nil {
		return marketcell.SpecialistSignals{}, err
	}
	var allowed bool
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM specialist_profiles WHERE identity_id=$1::uuid)
		AND NOT apgic_account_restricted($1::uuid)`, actor).Scan(&allowed); err != nil {
		return marketcell.SpecialistSignals{}, err
	}
	if !allowed {
		return marketcell.SpecialistSignals{}, specialist.ErrOfferNotAuthorized
	}
	observed, err := marketLiquidityTx(ctx, tx)
	if err != nil {
		return marketcell.SpecialistSignals{}, err
	}
	out := marketcell.SpecialistSignals{Items: make([]marketcell.SpecialistSignal, 0)}
	for _, item := range observed.Items {
		if item.DistinctClients < 10 {
			continue
		}
		signal := marketcell.SpecialistSignal{Topic: item.Topic, GapCode: item.GapCode, Recommendation: item.Recommendation, Courses: []marketcell.LearningOption{}}
		if item.Recommendation == "DEVELOP_VERIFIED_COMPETENCE" {
			signal.Courses, err = academyMarketLearningOptionsTx(ctx, tx, item.Topic)
			if err != nil {
				return marketcell.SpecialistSignals{}, err
			}
		}
		out.Items = append(out.Items, signal)
	}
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
		VALUES(date_trunc('hour',$1::timestamptz,'UTC'),$2,$1,'market-liquidity-v5',$3::jsonb)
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
	tx, err := c.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead})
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
	if err = recordMarketCellSourcesTx(ctx, tx); err != nil {
		return 0, err
	}
	if err = tx.Commit(); err != nil {
		return 0, err
	}
	return len(snapshot.Items), nil
}

// recordMarketCellSourcesTx runs in the existing hourly collector transaction.
// Only explicitly scoped, approved policies receive live partial evidence.
func recordMarketCellSourcesTx(ctx context.Context, tx *sql.Tx) error {
	var exists bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM market_cell_production_policies
		WHERE source_scope IS NOT NULL AND revoked_at IS NULL AND approved_at<=now())`).Scan(&exists); err != nil || !exists {
		return err
	}
	snapshot, err := marketLiquidityScopedTx(ctx, tx, "ru")
	if err != nil {
		return err
	}
	return persistMarketCellSourcesTx(ctx, tx, snapshot)
}

// persistMarketCellSourcesTx is the collector's single persistence boundary.
func persistMarketCellSourcesTx(ctx context.Context, tx *sql.Tx, snapshot marketcell.LiquiditySnapshot) error {
	for _, item := range snapshot.Items {
		values := marketcell.ExactCellSourceMeasurements(item)
		if len(values) == 0 {
			continue
		}
		kind := "LIVE_PARTIAL_V1"
		if _, err := marketcell.CompleteSourceMetrics(values); err == nil {
			kind = "LIVE_VERIFIED_V2"
		}
		raw, err := json.Marshal(values)
		if err != nil {
			return err
		}
		id, err := persistentid.New()
		if err != nil {
			return err
		}
		// Generate a distinct immutable evidence ID per matching policy.
		// The scope, policy and actual measurements are selected in one write.
		_, err = tx.ExecContext(ctx, `INSERT INTO market_cell_evidence
			(id,market_cell_id,policy_version,approval_ref,policy_thresholds,observed_at,
			 metrics,metric_refs,evidence_refs,source_scope,source_kind,source_approved_at,source_max_age_seconds)
			SELECT md5($1 || p.market_cell_id)::uuid,p.market_cell_id,p.policy_version,
			 p.approval_ref,p.thresholds,$2,$3::jsonb,
			 (SELECT jsonb_object_agg(k,'market-cell-source/'||md5($1 || p.market_cell_id)) FROM jsonb_object_keys($3::jsonb) AS k),
			 ARRAY['market-cell-source/'||md5($1 || p.market_cell_id)],p.source_scope,$5,p.approved_at,p.max_age_seconds
			FROM market_cell_production_policies p
			WHERE p.source_scope=jsonb_build_object('jurisdiction','RU','format','ONLINE',
			 'age_group','ADULT','language','ru','time_window','ALL','topic',$4::text)
			 AND p.revoked_at IS NULL AND p.approved_at<=$2
			 AND NOT EXISTS (SELECT 1 FROM market_cell_production_policies other
			  WHERE other.market_cell_id<>p.market_cell_id AND other.source_scope=p.source_scope
			  AND other.revoked_at IS NULL AND other.approved_at<=$2)
			ON CONFLICT DO NOTHING`, id, snapshot.ObservedAt, string(raw), item.Topic, kind)
		if err != nil {
			return err
		}
	}
	return nil
}
