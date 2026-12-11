package runtimepostgres

import (
	"context"
	"encoding/json"
	"errors"
	"os"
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
