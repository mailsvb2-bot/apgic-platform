package runtimepostgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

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
	var thresholds []byte
	var maxAgeSeconds int64
	err := tx.QueryRowContext(ctx, `SELECT policy_version,approval_ref,max_age_seconds,thresholds
		FROM market_cell_production_policies WHERE market_cell_id=$1
		AND approved_at<=$2 AND revoked_at IS NULL`, cellID, now).
		Scan(&policy.Version, &policy.ApprovalRef, &maxAgeSeconds, &thresholds)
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
	// Until exact cell observations exist, the canonical owner receives an
	// absent evidence package and denies admission. Topic aggregates must not
	// be converted into a fictitious full-cell measurement.
	return marketcell.EvaluateProductionReadiness(&policy, evidence, now)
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
		decision, err := marketScaleDecisionTx(ctx, tx, cell, now)
		if err != nil {
			return nil, err
		}
		out = append(out, decision)
	}
	return json.Marshal(out)
}
