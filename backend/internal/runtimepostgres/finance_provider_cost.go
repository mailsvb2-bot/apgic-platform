package runtimepostgres

import (
	"context"
	"database/sql"
	"strings"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/persistentid"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/specialist"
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

// AdminSetProviderCostPermission governs receipt ingestion, not payment execution.
func (c *Checker) AdminSetProviderCostPermission(ctx context.Context, actor, provider, settlement, category, reason, code string, revoke bool, key [32]byte, now time.Time) error {
	reason = strings.TrimSpace(reason)
	if !financeUUIDPattern.MatchString(actor) || !financeUUIDPattern.MatchString(provider) ||
		!financeUUIDPattern.MatchString(settlement) || !validFinanceCostCategory(category) ||
		key == ([32]byte{}) || len(reason) < 10 || len(reason) > 500 {
		return specialist.ErrOfferNotAuthorized
	}
	ctx, cancel := context.WithTimeout(ctx, financeTimeout)
	defer cancel()
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	resource := "finance-provider-cost/" + provider + "/" + settlement + "/" + category
	if err = authorizePlatformAdminRead(ctx, tx, actor, resource); err != nil {
		return err
	}
	if err = consumeModeratorProofTx(ctx, tx, actor, code, key, now); err != nil {
		return err
	}
	id, err := persistentid.New()
	if err != nil {
		return err
	}
	action := "APPROVE"
	if revoke {
		action = "REVOKE"
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO audit_records
		(id,actor_id,action,scope,resource_ref,new_state,reason,policy_version,correlation_id)
		VALUES($1::uuid,$2,'platform.admin.finance.provider.cost.permission','apgic/platform-admin',$3,
		jsonb_build_object('action',$4::text,'provider',$5::text,'settlement',$6::text,'category',$7::text),
		$8,'finance-provider-cost-v1',$9)`, id, actor, resource, action, provider, settlement, category, reason, "finance-cost-permission:"+id); err != nil {
		return err
	}
	var result sql.Result
	if revoke {
		result, err = tx.ExecContext(ctx, `UPDATE finance_provider_cost_permissions
			SET revoked_at=clock_timestamp(),revocation_ref=$4
			WHERE provider_instance_id=$1::uuid AND settlement_instruction_id=$2::uuid AND category=$3 AND revoked_at IS NULL`,
			provider, settlement, category, "audit:"+id)
	} else {
		result, err = tx.ExecContext(ctx, `INSERT INTO finance_provider_cost_permissions
			(provider_instance_id,settlement_instruction_id,category,approval_ref,approved_at)
			SELECT c.id,s.id,$3,$4,clock_timestamp() FROM connector_instances c
			CROSS JOIN finance_settlement_instructions s
			WHERE c.id=$1::uuid AND c.status='ACTIVE' AND s.id=$2::uuid
			ON CONFLICT DO NOTHING`, provider, settlement, category, "audit:"+id)
	}
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return specialist.ErrSlotConflict
	}
	return tx.Commit()
}
