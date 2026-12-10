package runtimepostgres

import (
	"context"
	"database/sql"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/persistentid"
)

func validFinanceCostCategory(category string) bool {
	switch category {
	case "MEDIA", "MESSAGING", "ACQUISITION", "OTHER_DIRECT":
		return true
	default:
		return false
	}
}

// The signed receipt and its ledger effect commit with the existing stream
// cursor. Provider authorization is enforced by the finance evidence guard.
// Classification by the finance operator remains a separate audited step.
func recordProviderVariableCostTx(ctx context.Context, tx *sql.Tx, evidenceID, providerID string, payload FinanceEvidencePayload, occurredAt time.Time) error {
	instruction, err := loadInstructionTx(ctx, tx, payload.SettlementInstructionID)
	if err != nil {
		return err
	}
	id, err := persistentid.FromRef("finance-variable-cost-ledger", evidenceID)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO ledger_entries
		(id,debit_account_ref,credit_account_ref,amount_minor,currency,provider_evidence_ref,economic_event_ref,correlation_id,occurred_at)
		VALUES($1::uuid,'platform/variable-cost/'||lower($2),'external-provider/'||$3,$4,$5,$6,$7,$8,$9)`,
		id, payload.CostCategory, providerID, payload.GrossAmountMinor, payload.Currency,
		"finance-evidence/"+evidenceID, "order/"+instruction.OrderID+"/variable-cost/"+evidenceID,
		"finance/"+instruction.ID, occurredAt)
	return err
}
