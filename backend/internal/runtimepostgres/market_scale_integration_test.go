package runtimepostgres

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/growth"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/marketcell"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/persistentid"
)

func TestMarketCellSourceScopeAndRevocationPostgres(t *testing.T) {
	url := os.Getenv("APGIC_SPECIALIST_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("no isolated specialist PostgreSQL integration database")
	}
	ctx := context.Background()
	db, err := Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	tx, err := db.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	var now time.Time
	if err = tx.QueryRowContext(ctx, "SELECT now()").Scan(&now); err != nil {
		t.Fatal(err)
	}
	id, err := persistentid.New()
	if err != nil {
		t.Fatal(err)
	}
	cell := "test-cell/" + id
	other := cell + "/other"
	thresholds, err := json.Marshal(marketcell.Thresholds{})
	if err != nil {
		t.Fatal(err)
	}
	const scope = `{"jurisdiction":"RU","format":"ONLINE","age_group":"ADULT","language":"ru","time_window":"ALL","topic":"career"}`
	insertPolicy := func(cellID string, approved time.Time, revoked any) {
		t.Helper()
		_, err := tx.ExecContext(ctx, `INSERT INTO market_cell_production_policies
			(market_cell_id,policy_version,approval_ref,approved_at,revoked_at,max_age_seconds,thresholds,source_scope)
			VALUES($1,'test-v1',$1,$2,$3,7200,$4::jsonb,$5::jsonb)`,
			cellID, approved, revoked, string(thresholds), scope)
		if err != nil {
			t.Fatal(err)
		}
	}
	insertPolicy(cell, now.Add(-2*time.Hour), nil)
	insertPolicy(other, now.Add(-90*time.Minute), now.Add(-30*time.Minute))
	// Simulate a historical observation made during overlapping approvals.
	_, err = tx.ExecContext(ctx, `INSERT INTO market_cell_evidence
		(id,market_cell_id,policy_version,approval_ref,policy_thresholds,observed_at,
		metrics,metric_refs,evidence_refs,source_scope,source_kind,source_approved_at,source_max_age_seconds)
		SELECT $1::uuid,market_cell_id,policy_version,approval_ref,thresholds,$2,
		'{"duty_supply":0}'::jsonb,'{"duty_supply":"test-source"}'::jsonb,ARRAY['test-source'],
		source_scope,'LIVE_PARTIAL_V1',approved_at,max_age_seconds
		FROM market_cell_production_policies WHERE market_cell_id=$3`, id, now.Add(-time.Hour), cell)
	if err != nil {
		t.Fatal(err)
	}
	read := func() marketcell.ScaleDecision {
		t.Helper()
		got, err := marketScaleDecisionTx(ctx, tx, cell, now)
		if err != nil || got.Eligible {
			t.Fatalf("unexpected admission: %+v %v", got, err)
		}
		return got
	}
	if got := read(); got.EvidenceID != "" || got.ReasonCode != marketcell.ReasonSourceEvidenceRequired {
		t.Fatalf("overlapping historical evidence accepted: %+v", got)
	}
	// The actual collector can produce fresh partial evidence after the conflict.
	if err = recordMarketCellSourcesTx(ctx, tx); err != nil {
		t.Fatal(err)
	}
	if got := read(); got.EvidenceID == "" || got.EvidenceID == id || len(got.MissingSourceMetrics) == 0 {
		t.Fatalf("fresh partial evidence missing or promoted: %+v", got)
	}
	// A new concurrent scope must block both collection and consumption.
	insertPolicy(cell+"/active", now.Add(-time.Minute), nil)
	if got := read(); got.EvidenceID != "" {
		t.Fatalf("ambiguous active scope accepted: %+v", got)
	}
	if err = recordMarketCellSourcesTx(ctx, tx); err != nil {
		t.Fatal(err)
	}
	var count int
	if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM market_cell_evidence
		WHERE market_cell_id=$1`, cell+"/active").Scan(&count); err != nil || count != 0 {
		t.Fatalf("collector wrote ambiguous evidence: %d %v", count, err)
	}
	if _, err = tx.ExecContext(ctx, "UPDATE market_cell_production_policies SET revoked_at=$2 WHERE market_cell_id=$1", cell, now); err != nil {
		t.Fatal(err)
	}
	if got := read(); got.ReasonCode != marketcell.ReasonPolicyRequired {
		t.Fatalf("revoked policy accepted: %+v", got)
	}
}

func TestMarketCellVerifiedPersistenceAndLiveAdmissionPostgres(t *testing.T) {
	url := os.Getenv("APGIC_SPECIALIST_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("no isolated specialist PostgreSQL integration database")
	}
	ctx := context.Background()
	db, err := Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	tx, err := db.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	var now time.Time
	if err = tx.QueryRowContext(ctx, "SELECT now()").Scan(&now); err != nil {
		t.Fatal(err)
	}
	id, err := persistentid.New()
	if err != nil {
		t.Fatal(err)
	}
	cell := "test-verified/" + id
	thresholds, err := json.Marshal(marketcell.Thresholds{
		EligibleVerifiedSupplyMin: 1, ActiveSpecialistsMin: 1,
		TimeToAvailableSlotMedianMaxMinutes: 60, TimeToAvailableSlotP95MaxMinutes: 60,
		ResponseTimeP95MaxMinutes: 60, AcceptanceTimeP95MaxMinutes: 60,
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO market_cell_production_policies
		(market_cell_id,policy_version,approval_ref,approved_at,max_age_seconds,thresholds,source_scope)
		VALUES($1,'test-v2',$1,$2,7200,$3::jsonb,
		'{"jurisdiction":"RU","format":"ONLINE","age_group":"ADULT","language":"ru","time_window":"ALL","topic":"career"}')`,
		cell, now.Add(-time.Hour), string(thresholds))
	if err != nil {
		t.Fatal(err)
	}
	zero, hundred := 0.0, 100.0
	one := int64(1)
	o := marketcell.Observation{
		Topic: "career", ConfirmedIntents: 1, BookedIntents: 1,
		EligibleSpecialists: 1, BookableSpecialists: 1, DutySpecialists: 1, CompletedBookings: 1,
		RecentlyCompletedSpecialists: &one, NextSlotMedianMinutes: &zero, NextSlotP95Minutes: &zero,
		ResponseLatency: &zero, AcceptanceLatency: &zero,
		MatureIntentFulfilledPercent: &hundred, MatureIntentUnfulfilledPercent: &zero,
		ObservedComplaintPercent: &zero, ObservedSafetyPercent: &zero, ServiceCoverageComplete: true,
		AttestedContributionCohortOrders: &one, AttestedContributionReviewedOrders: &one,
		AttestedContributionPercent: &hundred,
	}
	if err = persistMarketCellSourcesTx(ctx, tx, marketcell.LiquiditySnapshot{
		ObservedAt: now, Items: []marketcell.Diagnosis{marketcell.Diagnose(o)},
	}); err != nil {
		t.Fatal(err)
	}
	var kind string
	var metrics []byte
	if err = tx.QueryRowContext(ctx, `SELECT source_kind,metrics FROM market_cell_evidence
		WHERE market_cell_id=$1`, cell).Scan(&kind, &metrics); err != nil || kind != "LIVE_VERIFIED_V2" {
		t.Fatalf("complete evidence not persisted: %s %v", kind, err)
	}
	values, err := marketcell.DecodeSourceMeasurements(metrics)
	if err != nil || len(values) != 16 {
		t.Fatalf("invalid persisted metrics: %v %v", values, err)
	}
	// The synthetic observation exercises the real writer, but cannot
	// authorize paid growth against absent live source data.
	got, err := paidGrowthAdmissionTx(ctx, tx, cell, now)
	if !errors.Is(err, growth.ErrPaidScaleDenied) || got.Eligible {
		t.Fatalf("unbacked fixture authorized scale: %+v %v", got, err)
	}
}

func TestMarketCellPrimarySourcesPositiveAdmissionPostgres(t *testing.T) {
	url := os.Getenv("APGIC_MARKET_CELL_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("no dedicated market-cell PostgreSQL integration database")
	}
	ctx := context.Background()
	db, err := Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var database string
	if err = db.db.QueryRowContext(ctx, "SELECT current_database()").Scan(&database); err != nil || database != "apgic_marketcell_ci" {
		t.Fatalf("refusing committed fixture outside dedicated market-cell database: %v", err)
	}
	tx, err := db.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	var now time.Time
	if err = tx.QueryRowContext(ctx, "SELECT now()").Scan(&now); err != nil {
		t.Fatal(err)
	}
	exec := func(statement string, args ...any) {
		t.Helper()
		if _, err := tx.ExecContext(ctx, statement, args...); err != nil {
			t.Fatal(err)
		}
	}
	// Reuse the canonical qualification/product fixture, not a substitute view.
	supply, err := os.ReadFile(filepath.Join("..", "..", "migrations", "ci_r6_instant_duty_journey.sql"))
	if err != nil {
		t.Fatal(err)
	}
	prefix, _, ok := strings.Cut(string(supply), "DO $$")
	if !ok {
		t.Fatal("canonical R6 fixture boundary missing")
	}
	prefix = strings.ReplaceAll(prefix, "\\set ON_ERROR_STOP on", "")
	prefix = strings.ReplaceAll(prefix, "BEGIN;", "")
	// A separate topic avoids other CI fixture cohorts.
	prefix = strings.ReplaceAll(prefix, "'anxiety'", "'career'")
	prefix = strings.ReplaceAll(prefix, "190000", "20000")
	exec(prefix)
	const specialistID = "00000000-0000-0000-0000-00000000a901"
	const clientID = "00000000-0000-0000-0000-00000000a902"
	const offerID = "00000000-0000-0000-0000-00000000a917"
	const intentID = "00000000-0000-0000-0000-00000000a921"
	const responseIntentID = "00000000-0000-0000-0000-00000000a922"
	const responseClientID = "00000000-0000-0000-0000-00000000a903"
	const bookingID = "00000000-0000-0000-0000-0000000f4412"
	exec(`INSERT INTO specialist_public_details(specialist_id,languages)
		VALUES('00000000-0000-0000-0000-00000000a914',ARRAY['ru'])`)
	// Reuse real booking, payment capture and provider completion fixture.
	financeFixture, err := os.ReadFile(filepath.Join("..", "..", "migrations", "ci_r4_finance_fixture.sql"))
	if err != nil {
		t.Fatal(err)
	}
	fixture := strings.ReplaceAll(string(financeFixture), financeTestSpecialistID, specialistID)
	fixture = strings.ReplaceAll(fixture, financeTestClientID, clientID)
	fixture = strings.ReplaceAll(fixture, "tenant/r4-finance-ci", "specialist/live")
	// The shared R4 finance fixture is deliberately productless and uses
	// legacy placeholder references. This live market-cell proof must bind
	// the historical capture to the real published R6 product and priced
	// offer; changing only tenant_scope would create an impossible order.
	const productID = "00000000-0000-0000-0000-00000000a913"
	const directionID = "00000000-0000-0000-0000-00000000a912"
	const organizationRef = "organization/00000000-0000-0000-0000-00000000a911"
	specialistRef := "identity/" + specialistID
	fixture = strings.ReplaceAll(fixture, "identity/specialist-r4", specialistRef)
	fixture = strings.Replace(fixture,
		"'"+specialistRef+"','"+specialistRef+"','"+specialistRef+"',",
		"'"+specialistRef+"','"+organizationRef+"','"+specialistRef+"',", 1)
	fixture = strings.Replace(fixture,
		"'offer/r4-ci','price/r4-ci'",
		"'offer/"+offerID+"','specialist/bookable-offer/"+offerID+"'", 1)
	fixture = strings.Replace(fixture, "captured_at, product_owner_ref, author_refs",
		"captured_at, product_owner_ref, author_refs, product_id, organization_direction_id", 1)
	fixture = strings.Replace(fixture, "'00000000-0000-0000-0000-0000000f4440','"+specialistRef+"','"+specialistRef+"'",
		"'00000000-0000-0000-0000-0000000f4440','"+specialistRef+"','"+organizationRef+"'", 1)
	fixture = strings.Replace(fixture, "'"+specialistRef+"', ARRAY['"+specialistRef+"']);",
		"'"+organizationRef+"', ARRAY['"+specialistRef+"'], '"+productID+"', '"+directionID+"');", 1)

	fixture = strings.Replace(fixture, "tenant_scope, starts_at", "tenant_scope, specialist_offer_id, starts_at", 1)
	fixture = strings.Replace(fixture, "'specialist/live', now()", "'specialist/live', '"+offerID+"', now()", 1)
	// Keep the entire canonical event sequence in one logical historical
	// interval. The slot and hold expiration must still pass wall-clock
	// admission guards. The consultation lifecycle supports early completion
	// on provider ENDED evidence (migration 000014); no guard is disabled.
	fixture = strings.ReplaceAll(fixture, "now()", "(now()-interval '20 minutes')")
	fixture = strings.Replace(fixture, "'specialist/live', '"+offerID+"', (now()-interval '20 minutes') + interval '1 hour', (now()-interval '20 minutes') + interval '2 hours'", "'specialist/live', '"+offerID+"', now() + interval '1 hour', now() + interval '2 hours'", 1)
	fixture = strings.Replace(fixture, "(now()-interval '20 minutes') + interval '10 minutes', (now()-interval '20 minutes')", "now() + interval '10 minutes', (now()-interval '20 minutes')", 1)
	fixture = strings.Replace(fixture, "SELECT * FROM apgic_create_booking_from_hold(", "UPDATE booking_holds SET help_intent_id='"+intentID+"',specialist_offer_id='"+offerID+"' WHERE id='00000000-0000-0000-0000-0000000f4411';\nSELECT * FROM apgic_create_booking_from_hold(", 1)
	exec("UPDATE help_intents SET confirmed_at=now()-interval '11 days' WHERE id=$1::uuid", intentID)
	// Use a dedicated certified provider configuration whose effective time
	// precedes the fixture's routing decision. Never rewrite shared CI history.
	const configID = "00000000-0000-0000-0000-00000000a971"
	const healthID = "00000000-0000-0000-0000-00000000a972"
	const providerID = "00000000-0000-0000-0000-00000000a973"
	exec(`INSERT INTO connector_instances(id,capability_class,provider_kind,status,config_ref)
		VALUES($1::uuid,'PAYMENT_PROVIDER','CI_PAYMENT_B','ACTIVE','secret://ci/marketcell-payment')`, providerID)
	exec(`INSERT INTO payment_provider_config_versions(id,provider_instance_id,config_version,status,priority,manifest_version,
		certification_evidence_refs,jurisdiction_codes,currencies,method_codes,rail_codes,execution_owner,credential_version_ref,effective_from)
		SELECT $1::uuid,$2::uuid,'marketcell-ci-v1',status,priority,manifest_version,certification_evidence_refs,jurisdiction_codes,currencies,
		method_codes,rail_codes,execution_owner,credential_version_ref,now()-interval '1 day'
		FROM payment_provider_config_versions WHERE id='00000000-0000-0000-0000-00000000d102'`, configID, providerID)
	exec(`INSERT INTO payment_provider_health_snapshots(id,provider_config_id,health,conversion_rate_bps,latency_p95_ms,
		provider_reported_fee_bps,reconciliation_pending_count,reconciliation_mismatch_count,guardrail_action,evidence_refs,observed_at)
		VALUES($1::uuid,$2::uuid,'HEALTHY',9100,190,140,0,0,'ALLOW_NEW_ATTEMPTS',ARRAY['metrics/marketcell-ci'],now()-interval '1 hour')`, healthID, configID)
	fixture = strings.ReplaceAll(fixture, "00000000-0000-0000-0000-00000000d102", configID)
	fixture = strings.ReplaceAll(fixture, "00000000-0000-0000-0000-00000000d112", healthID)
	fixture = strings.ReplaceAll(fixture, financeTestProviderB, providerID)
	exec(fixture)
	exec(`UPDATE bookings SET state='COMPLETED',updated_at=now()-interval '10 minutes' WHERE id=$1::uuid AND state='CONFIRMED'`, bookingID)
	var completed bool
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM bookings b JOIN consultation_sessions cs ON cs.booking_id=b.id
		WHERE b.id=$1::uuid AND b.state='COMPLETED' AND cs.state='COMPLETED' AND b.updated_at<=now())`, bookingID).Scan(&completed); err != nil || !completed {
		t.Fatalf("canonical completion not established: %v %v", completed, err)
	}
	exec(`INSERT INTO booking_slots(id,specialist_identity_id,tenant_scope,specialist_offer_id,starts_at,ends_at,exclusive)
		VALUES('00000000-0000-0000-0000-00000000a999',$1::uuid,'specialist/live',$2::uuid,now()+interval '1 day',now()+interval '25 hours',true)`, specialistID, offerID)
	// A distinct recent intent supplies response and acceptance latency; it
	// cannot contaminate the mature fulfilled cohort.
	exec(`INSERT INTO instant_dispatches(id,client_identity_id,request_key,help_intent_id,specialist_identity_id,offer_id,topic_id,price_minor,currency,state,offered_at,expires_at,responded_at,created_at)
		VALUES('00000000-0000-0000-0000-00000000a931',$1::uuid,'00000000-0000-0000-0000-00000000a941',$2::uuid,$3::uuid,$4::uuid,'career',20000,'RUB','ACCEPTED',now()-interval '3 minutes',now()+interval '2 minutes',now()-interval '2 minutes',now()-interval '3 minutes')`, responseClientID, responseIntentID, specialistID, offerID)
	exec(`INSERT INTO instant_presence(specialist_identity_id,offer_id,state,available_until)
		VALUES($1::uuid,$2::uuid,'AVAILABLE_NOW',now()+interval '10 minutes')`, specialistID, offerID)
	// Finance settlement and provider evidence use the canonical Go owners.
	exec(financeTestCommissionRule)
	exec(strings.ReplaceAll(financeTestProviderProfile, "00000000-0000-0000-0000-00000000d102", configID))
	settlement, err := settleOrderTx(ctx, tx, financeTestOrderID, now.Add(-5*time.Minute))
	if err != nil || settlement.Status != "INSTRUCTED" {
		t.Fatalf("canonical settlement: %+v %v", settlement, err)
	}
	for i, kind := range []string{"SETTLEMENT_EXECUTED", "PAYOUT_ELIGIBILITY", "PAYOUT_EXECUTED", "STATEMENT_LINE"} {
		ev := FinanceEvidencePayload{EvidenceKind: kind, SettlementInstructionID: settlement.SettlementInstructionID,
			ProviderReference: "marketcell/ci/" + kind, Currency: "RUB"}
		switch kind {
		case "SETTLEMENT_EXECUTED", "STATEMENT_LINE":
			ev.GrossAmountMinor, ev.ProviderFeeMinor = 20000, 300
		case "PAYOUT_ELIGIBILITY":
			eligible := true
			ev.PayoutEligible, ev.ComplianceEvidenceRef = &eligible, "ci://payout-kyc"
		case "PAYOUT_EXECUTED":
			ev.GrossAmountMinor = 18000
		}
		if kind == "STATEMENT_LINE" {
			fee := int64(300)
			ev.PlatformPaidFeeMinor = &fee
		}
		at := now.Add(time.Duration(i-4) * time.Minute)
		// Once the canonical owner authorizes payout, its decision is
		// timestamped by the database clock, not the historical fixture time.
		// Record downstream bank evidence only after that real decision.
		if kind == "PAYOUT_EXECUTED" || kind == "STATEMENT_LINE" {
			if err = tx.QueryRowContext(ctx, "SELECT clock_timestamp()").Scan(&at); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := recordFinanceEvidenceTx(ctx, tx, providerID, "marketcell-"+kind,
			"sha256:"+strings.Repeat("a", 64), ev, at, at); err != nil {
			t.Fatal(err)
		}
	}
	var confirmedPayout bool
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM finance_authorized_payout_evidence
		WHERE settlement_instruction_id=$1::uuid)`, settlement.SettlementInstructionID).Scan(&confirmedPayout); err != nil || !confirmedPayout {
		t.Fatalf("canonical payout evidence must follow authorization: %v %v", confirmedPayout, err)
	}
	var asOf time.Time
	if err = tx.QueryRowContext(ctx, "SELECT clock_timestamp()").Scan(&asOf); err != nil {
		t.Fatal(err)
	}
	report, err := reconcileProviderTx(ctx, tx, providerID, now.Add(-2*time.Hour), asOf, asOf)
	if err != nil || report.Matched != 1 {
		t.Fatalf("canonical reconciliation: %+v %v", report, err)
	}
	// Publish only to the dedicated disposable CI database. A new
	// transaction observes the committed bank evidence and reconciliation,
	// as the real administrator does; now() remains the transaction clock.
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	tx, err = db.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if err = tx.QueryRowContext(ctx, "SELECT now()").Scan(&asOf); err != nil {
		t.Fatal(err)
	}
	// The bounded admin projection must retain the canonical financial status,
	// including a missing documentary closure. No contribution is inferred.
	checkAdminContribution := func(wantStatus string, reviewed bool) {
		t.Helper()
		// Use the same interpreted transaction mode as PlatformAdminOperations
		// for these two projections, then restore the admission test's setting.
		var jit string
		if err := tx.QueryRowContext(ctx, "SHOW jit").Scan(&jit); err != nil {
			t.Fatal(err)
		}
		exec("SET LOCAL jit = off")
		defer exec("SELECT set_config('jit',$1,true)", jit)
		var actual, expected string
		query := `SELECT to_jsonb(q)::text FROM (` + platformAdminContributionRowsSQL + `) q WHERE order_id=$1::uuid`
		if err := tx.QueryRowContext(ctx, query, financeTestOrderID).Scan(&actual); err != nil {
			t.Fatal(err)
		}
		const canonical = `SELECT to_jsonb(q)::text FROM (
			SELECT order_id,currency,status,contribution_minor::text AS contribution_minor,
			CASE WHEN platform_fee_minor>0 THEN round(100*contribution_minor/platform_fee_minor,2)::text END AS contribution_percent
			FROM finance_attested_order_contribution ORDER BY created_at DESC,order_id LIMIT 100
		) q WHERE order_id=$1::uuid`
		if err := tx.QueryRowContext(ctx, canonical, financeTestOrderID).Scan(&expected); err != nil || actual != expected {
			t.Fatalf("bounded contribution differs from canonical owner: got %s want %s err %v", actual, expected, err)
		}
		var row struct {
			Status string  `json:"status"`
			Minor  *string `json:"contribution_minor"`
		}
		if err := json.Unmarshal([]byte(actual), &row); err != nil || row.Status != wantStatus || (row.Minor != nil) != reviewed {
			t.Fatalf("incorrect contribution evidence: %s %v", actual, err)
		}
	}
	checkAdminContribution("DOCUMENT_REVIEW_REQUIRED", false)
	// Independent documentary closures bind actual current source sets.
	exec(`INSERT INTO audit_records(id,actor_id,action,scope,resource_ref,new_state,reason,policy_version)
		VALUES('00000000-0000-0000-0000-00000000a981','00000000-0000-0000-0000-00000000a905','platform.admin.booking.coverage.review','apgic/platform-admin','booking-coverage/'||$1,jsonb_build_object('document_ref','ci://booking-review'),'CI independent source review','test-v1'),
		('00000000-0000-0000-0000-00000000a982','00000000-0000-0000-0000-00000000a905','platform.admin.finance.contribution.close','apgic/platform-admin','finance-contribution/'||$2,jsonb_build_object('document_ref','ci://finance-review'),'CI independent source review','test-v1')`, bookingID, financeTestOrderID)
	exec(`INSERT INTO booking_service_coverage_reviews(id,booking_id,source_set,document_ref,reviewed_at)
		SELECT '00000000-0000-0000-0000-00000000a981',booking_id,source_set,'ci://booking-review',now()
		FROM booking_service_report_source_sets WHERE booking_id=$1::uuid`, bookingID)
	exec(`INSERT INTO finance_contribution_closures(id,order_id,source_set,document_ref,closed_at)
		SELECT '00000000-0000-0000-0000-00000000a982',order_id,source_set,'ci://finance-review',now()
		FROM finance_contribution_sources WHERE order_id=$1::uuid`, financeTestOrderID)
	checkAdminContribution("DOCUMENT_REVIEWED", true)
	thresholds, err := json.Marshal(marketcell.Thresholds{
		EligibleVerifiedSupplyMin: 1, ActiveSpecialistsMin: 1, BookableSlotCoverageMinPercent: 100,
		DutySupplyMin: 1, TimeToAvailableSlotMedianMaxMinutes: 1500, TimeToAvailableSlotP95MaxMinutes: 1500,
		FillConversionMinPercent: 100, BookingConversionMinPercent: 1, ResponseTimeP95MaxMinutes: 5,
		AcceptanceTimeP95MaxMinutes: 5, ContributionMarginMinPercent: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	const cell = "ci-primary-sources-career"
	exec(`INSERT INTO market_cell_production_policies(market_cell_id,policy_version,approval_ref,approved_at,max_age_seconds,thresholds,source_scope)
		VALUES($1,'ci-primary-v1','ci://marketcell-policy',now()-interval '1 hour',3600,$2::jsonb,
		'{"jurisdiction":"RU","format":"ONLINE","age_group":"ADULT","language":"ru","time_window":"ALL","topic":"career"}')`, cell, string(thresholds))
	if err = recordMarketCellSourcesTx(ctx, tx); err != nil {
		t.Fatal(err)
	}
	got, err := paidGrowthAdmissionTx(ctx, tx, cell, asOf)
	if err != nil || !got.Eligible || got.ReasonCode != marketcell.ReasonScaleReady || len(got.SourceMeasurements) != 16 {
		t.Fatalf("real source admission failed: %+v %v", got, err)
	}
	exec(`INSERT INTO booking_service_reports(id,booking_id,kind)
		VALUES('00000000-0000-0000-0000-00000000a983',$1::uuid,'SAFETY_REPORT')`, bookingID)
	got, err = paidGrowthAdmissionTx(ctx, tx, cell, asOf)
	if !errors.Is(err, growth.ErrPaidScaleDenied) || got.Eligible {
		t.Fatalf("new safety report did not invalidate admission: %+v %v", got, err)
	}
}
