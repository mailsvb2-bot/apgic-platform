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
	var approvedAt time.Time
	var maxAgeSeconds int64
	err := tx.QueryRowContext(ctx, `SELECT policy_version,approval_ref,max_age_seconds,thresholds,source_scope,approved_at
		FROM market_cell_production_policies WHERE market_cell_id=$1
		AND approved_at<=$2 AND revoked_at IS NULL`, cellID, now).
		Scan(&policy.Version, &policy.ApprovalRef, &maxAgeSeconds, &thresholds, &scope, &approvedAt)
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
	// Imported snapshots and partial live measurements never authorize scale.
	// Read the latest actual collector record, not an independently recomputed
	// diagnostic. Policy equality includes scope, approval, age and thresholds.
	decision := marketcell.ScaleDecision{MarketCellID: cellID, PolicyVersion: policy.Version,
		ReasonCode: marketcell.ReasonSourceEvidenceRequired, MissingSourceMetrics: marketcell.ProductionMetricNames()}
	if len(scope) == 0 {
		return decision, nil
	}
	var raw, refs, metricRefs []byte
	var kind string
	var observed time.Time
	err = tx.QueryRowContext(ctx, `SELECT e.id::text,e.observed_at,e.metrics,to_jsonb(e.evidence_refs),e.metric_refs,e.source_kind
		FROM market_cell_evidence e JOIN market_cell_production_policies p
		ON p.market_cell_id=e.market_cell_id AND p.policy_version=e.policy_version
		AND p.approval_ref=e.approval_ref AND p.thresholds=e.policy_thresholds
		AND p.source_scope=e.source_scope AND p.approved_at=e.source_approved_at
		AND p.max_age_seconds=e.source_max_age_seconds
		WHERE e.market_cell_id=$1 AND e.policy_version=$2 AND e.approval_ref=$3
		AND e.policy_thresholds=$4::jsonb AND e.source_scope=$5::jsonb
		AND e.source_approved_at=$6 AND e.source_max_age_seconds=$7
		AND e.observed_at>=p.approved_at AND e.observed_at<=$8
		AND p.revoked_at IS NULL AND e.recorded_at<=$8
		AND NOT EXISTS (SELECT 1 FROM market_cell_production_policies other
		 WHERE other.market_cell_id<>p.market_cell_id AND other.source_scope=p.source_scope
		 AND other.approved_at<=$8
		 AND (other.revoked_at IS NULL OR other.revoked_at>e.observed_at))
		AND e.source_kind IN ('LIVE_PARTIAL_V1','LIVE_VERIFIED_V2')
		ORDER BY e.observed_at DESC,e.id DESC LIMIT 1`,
		cellID, policy.Version, policy.ApprovalRef, string(thresholds), string(scope),
		approvedAt, maxAgeSeconds, now).Scan(&decision.EvidenceID, &observed, &raw, &refs, &metricRefs, &kind)
	if errors.Is(err, sql.ErrNoRows) {
		return decision, nil
	}
	if err != nil {
		return decision, err
	}
	decision.SourceObservedAt = &observed
	if now.Sub(observed) > policy.MaxAge {
		decision.ReasonCode = marketcell.ReasonEvidenceStale
		return decision, nil
	}
	values, err := marketcell.DecodeSourceMeasurements(raw)
	if err != nil {
		decision.ReasonCode = marketcell.ReasonInvalidScaleInput
		return decision, nil
	}
	evidence.Snapshot.ID = decision.EvidenceID
	evidence.Snapshot.ObservedAt = observed
	if json.Unmarshal(refs, &evidence.Snapshot.EvidenceRefs) != nil ||
		json.Unmarshal(metricRefs, &evidence.MetricRefs) != nil {
		decision.ReasonCode = marketcell.ReasonInvalidScaleInput
		return decision, nil
	}
	// An observation can become invalid before the next hourly collection.
	// Recheck the same source owner before granting any paid admission.
	if kind == "LIVE_VERIFIED_V2" {
		var binding struct {
			Topic string `json:"topic"`
		}
		if json.Unmarshal(scope, &binding) != nil || binding.Topic == "" {
			return decision, nil
		}
		current, err := marketLiquidityScopedTx(ctx, tx, "ru")
		if err != nil {
			return decision, err
		}
		matched := false
		for _, item := range current.Items {
			if item.Topic != binding.Topic {
				continue
			}
			matched = true
			live := marketcell.ExactCellSourceMeasurements(item)
			liveDecision, err := marketcell.EvaluateVerifiedSourceReadiness(&policy, evidence, live, true, now)
			if err != nil || !liveDecision.Eligible {
				return liveDecision, err
			}
		}
		if !matched {
			return decision, nil
		}
	}
	decision, err = marketcell.EvaluateVerifiedSourceReadiness(&policy, evidence, values, kind == "LIVE_VERIFIED_V2", now)
	if errors.Is(err, marketcell.ErrInvalidScaleInput) {
		return decision, nil
	}
	return decision, err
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
