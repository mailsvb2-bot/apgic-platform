package runtimepostgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/growth"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/marketcell"
)

// marketScaleDecisionTx resolves the exact cell's approved policy from storage.
// Topic diagnostics are not sufficient evidence for any individual market cell.
// No external caller can supply either an approval or a fabricated metric.
func marketScaleDecisionTx(ctx context.Context, tx *sql.Tx, cellID string, now time.Time) (marketcell.ScaleDecision, error) {
	evidence := marketcell.ProductionEvidence{
		Snapshot: marketcell.EvidenceSnapshot{MarketCellID: cellID},
	}
	var policy marketcell.ProductionPolicy
	var thresholds, scope []byte
	var maxAgeSeconds int64
	err := tx.QueryRowContext(ctx, `SELECT policy_version,approval_ref,max_age_seconds,thresholds,source_scope
		FROM market_cell_production_policies WHERE market_cell_id=$1
		AND approved_at<=$2 AND revoked_at IS NULL`, cellID, now).
		Scan(&policy.Version, &policy.ApprovalRef, &maxAgeSeconds, &thresholds, &scope)
	if errors.Is(err, sql.ErrNoRows) {
		return marketcell.EvaluateProductionReadiness(nil, evidence, now)
	}
	if err != nil {
		return marketcell.ScaleDecision{}, err
	}
	policy.MarketCellID = cellID
	policy.MaxAge = time.Duration(maxAgeSeconds) * time.Second
	policy.Thresholds, err = marketcell.DecodeProductionThresholds(thresholds)
	if err != nil {
		return marketcell.ScaleDecision{MarketCellID: cellID, PolicyVersion: policy.Version, ReasonCode: marketcell.ReasonInvalidScaleInput}, nil
	}
	// Only immutable evidence matching the exact approved threshold document
	// can enter the canonical evaluator. Never use topic aggregates here.
	var metrics, refs, metricRefs []byte
	err = tx.QueryRowContext(ctx, `SELECT e.id::text,e.observed_at,e.metrics,
		to_jsonb(e.evidence_refs),e.metric_refs
		FROM market_cell_evidence e JOIN market_cell_production_policies p
		ON p.market_cell_id=e.market_cell_id AND p.policy_version=e.policy_version
		AND p.approval_ref=e.approval_ref AND p.thresholds=e.policy_thresholds
		WHERE e.market_cell_id=$1 AND e.policy_version=$2 AND e.approval_ref=$3
		AND e.policy_thresholds=$4::jsonb AND e.observed_at>=p.approved_at
		AND p.revoked_at IS NULL AND e.recorded_at<=$5
		ORDER BY e.observed_at DESC,e.id DESC LIMIT 1`,
		cellID, policy.Version, policy.ApprovalRef, string(thresholds), now).
		Scan(&evidence.Snapshot.ID, &evidence.Snapshot.ObservedAt, &metrics, &refs, &metricRefs)
	if errors.Is(err, sql.ErrNoRows) {
		decision, evalErr := marketcell.EvaluateProductionReadiness(&policy, evidence, now)
		return marketCellSourceCoverageTx(ctx, tx, scope, decision, evalErr)
	}
	if err != nil {
		return marketcell.ScaleDecision{}, err
	}
	evidence.Snapshot.Metrics, err = marketcell.DecodeProductionMetrics(metrics)
	if err != nil || json.Unmarshal(refs, &evidence.Snapshot.EvidenceRefs) != nil ||
		json.Unmarshal(metricRefs, &evidence.MetricRefs) != nil {
		return marketcell.ScaleDecision{MarketCellID: cellID, PolicyVersion: policy.Version, EvidenceID: evidence.Snapshot.ID, ReasonCode: marketcell.ReasonInvalidScaleInput}, nil
	}
	// Imported references cannot establish source completeness. Expose live
	// coverage separately from threshold evaluation, without granting admission.
	decision, err := marketcell.EvaluateProductionReadiness(&policy, evidence, now)
	if err == nil && decision.Eligible {
		decision.Eligible = false
		decision.ReasonCode = marketcell.ReasonSourceEvidenceRequired
	}
	if errors.Is(err, marketcell.ErrInvalidScaleInput) {
		return decision, nil
	}
	return marketCellSourceCoverageTx(ctx, tx, scope, decision, err)
}

// marketCellSourceCoverageTx enriches the existing admission decision, never
// grants eligibility. Scope is read from the approved policy row.
func marketCellSourceCoverageTx(ctx context.Context, tx *sql.Tx, scope []byte, decision marketcell.ScaleDecision, evalErr error) (marketcell.ScaleDecision, error) {
	if evalErr != nil {
		return decision, evalErr
	}
	// Unbound legacy policies and imported snapshots cannot authorize expansion.
	decision.MissingSourceMetrics = marketcell.ProductionMetricNames()
	var dimensions map[string]string
	if json.Unmarshal(scope, &dimensions) != nil || len(dimensions) != 6 ||
		dimensions["jurisdiction"] != "RU" || dimensions["format"] != "ONLINE" ||
		dimensions["age_group"] != "ADULT" || dimensions["language"] != "ru" ||
		dimensions["time_window"] != "ALL" {
		return decision, evalErr
	}
	snapshot, err := marketLiquidityScopedTx(ctx, tx, dimensions["language"])
	if err != nil {
		return decision, err
	}
	for _, item := range snapshot.Items {
		if item.Topic != dimensions["topic"] {
			continue
		}
		decision.MissingSourceMetrics = marketcell.MissingSourceMeasurements(item.SourceMeasurements)
		// Reports are allegations submitted voluntarily. A reviewed-report rate
		// is not proof of complete safety monitoring. The dispatch and slot
		// cohorts are likewise observed proxies, not approved market measures.
		// Keep these gaps explicit even when their diagnostic values exist.
		for _, name := range []string{"fill_conversion_percent", "unfilled_demand_percent",
			"complaint_rate_percent", "safety_incident_rate_percent",
			"time_to_available_slot_median_minutes", "time_to_available_slot_p95_minutes",
			"contribution_margin_percent"} {
			found := false
			for _, missing := range decision.MissingSourceMetrics {
				if missing == name {
					found = true
				}
			}
			if !found {
				decision.MissingSourceMetrics = append(decision.MissingSourceMetrics, name)
			}
		}
		return decision, evalErr
	}
	return decision, evalErr
}

// marketScaleDiagnosticsTx exposes the same admission result in the authorized
// administrative operations response. No policy mutation occurs on a read.
func marketScaleDiagnosticsTx(ctx context.Context, tx *sql.Tx) (json.RawMessage, error) {
	rows, err := tx.QueryContext(ctx, `SELECT market_cell_id FROM market_cell_production_policies
		WHERE approved_at<=now() AND revoked_at IS NULL ORDER BY market_cell_id LIMIT 100`)
	if err != nil {
		return nil, err
	}
	var cells []string
	for rows.Next() {
		var cell string
		if err = rows.Scan(&cell); err != nil {
			rows.Close()
			return nil, err
		}
		cells = append(cells, cell)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	var now time.Time
	if err = tx.QueryRowContext(ctx, "SELECT now()").Scan(&now); err != nil {
		return nil, err
	}
	out := make([]marketcell.ScaleDecision, 0, len(cells))

	for _, cell := range cells {
		decision, err := paidGrowthAdmissionTx(ctx, tx, cell, now)
		if err != nil && !errors.Is(err, growth.ErrPaidScaleDenied) {
			return nil, err
		}
		out = append(out, decision)
	}
	return json.Marshal(out)
}
