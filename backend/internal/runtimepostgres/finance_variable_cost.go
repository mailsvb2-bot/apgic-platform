package runtimepostgres

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/finance"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/persistentid"
)

// AttributeFinanceVariableCost never creates a ledger entry or transfers money.
// It rechecks the existing operator grant and records an audited attribution.
func (c *Checker) AttributeFinanceVariableCost(ctx context.Context, actor, grant, authorization, ledgerID, orderID, category, reason string, at time.Time) error {
	reason = strings.TrimSpace(reason)
	if !financeUUIDPattern.MatchString(actor) || !financeUUIDPattern.MatchString(grant) ||
		!financeUUIDPattern.MatchString(authorization) || !financeUUIDPattern.MatchString(ledgerID) ||
		!financeUUIDPattern.MatchString(orderID) || len(reason) < 10 || len(reason) > 500 || at.IsZero() {
		return finance.ErrResolutionInvalid
	}
	switch category {
	case "MEDIA", "MESSAGING", "ACQUISITION", "OTHER_DIRECT":
	default:
		return finance.ErrResolutionInvalid
	}
	ctx, cancel := context.WithTimeout(ctx, financeTimeout)
	defer cancel()
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('finance-cost:'||$1,0))`, ledgerID); err != nil {
		return err
	}
	// Lock both immutable grants in a stable order against the existing
	// revocation owner's FOR UPDATE lock. Re-read after acquiring locks so
	// a revocation committed while waiting cannot authorize this write.
	rows, err := tx.QueryContext(ctx, `SELECT id::text FROM finance_operator_grants
		WHERE identity_id=$1::uuid AND capability IN ($2,$3)
		ORDER BY id FOR SHARE`, actor, finance.CapabilityDiscrepancyResolve, finance.CapabilityVariableCost)
	if err != nil {
		return err
	}
	for rows.Next() {
		var lockedID string
		if err = rows.Scan(&lockedID); err != nil {
			rows.Close()
			return err
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	var checkedAt time.Time
	if err = tx.QueryRowContext(ctx, "SELECT clock_timestamp()").Scan(&checkedAt); err != nil {
		return err
	}
	active, ok, err := activeFinanceCapabilityGrant(ctx, tx, actor, finance.CapabilityVariableCost, checkedAt)
	if err != nil {
		return err
	}
	if !ok || active != grant {
		return finance.ErrOperatorNotGranted
	}
	if _, ok, err = activeFinanceOperatorGrant(ctx, tx, actor, checkedAt); err != nil {
		return err
	} else if !ok {
		return finance.ErrOperatorNotGranted
	}
	var authorized bool
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM audit_records a
		WHERE a.id=$1::uuid AND a.actor_id=$2 AND a.action='authorization.decision'
		AND a.scope='apgic/finance-operations'
		AND a.resource_ref='tenant/apgic/finance-operations/resource/ledger/'||$3
		AND a.new_state->>'decision'='ALLOW' AND a.new_state->>'action'='finance.variable_cost.attribute'
		AND a.new_state->>'risk'='HIGH_RISK'
		AND a.occurred_at<=$4 AND a.occurred_at>=$4::timestamptz-interval '1 minute')`, authorization, actor, ledgerID, checkedAt).Scan(&authorized); err != nil {
		return err
	}
	if !authorized {
		return finance.ErrOperatorNotGranted
	}
	var allowed bool
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM ledger_entries l JOIN orders o ON o.id=$2::uuid
		WHERE l.id=$1::uuid AND l.currency=o.currency
		AND l.debit_account_ref='platform/variable-cost/'||lower($3)
		AND starts_with(l.economic_event_ref,'order/'||o.id::text||'/variable-cost/')
		AND length(l.economic_event_ref)>length('order/'||o.id::text||'/variable-cost/') AND btrim(l.provider_evidence_ref)<>''
		AND l.occurred_at<=now())`, ledgerID, orderID, category).Scan(&allowed); err != nil {
		return err
	}
	if !allowed {
		return finance.ErrResolutionInvalid
	}
	var existingOrder, existingCategory, existingReason string
	err = tx.QueryRowContext(ctx, `SELECT a.order_id::text,a.category,r.reason FROM finance_variable_cost_attributions a
		JOIN audit_records r ON r.id=a.audit_id WHERE a.ledger_entry_id=$1::uuid`, ledgerID).
		Scan(&existingOrder, &existingCategory, &existingReason)
	if err == nil {
		if existingOrder == orderID && existingCategory == category && existingReason == reason {
			return nil
		}
		return finance.ErrResolutionConflict
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	id, err := persistentid.New()
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO audit_records
		(id,actor_id,action,scope,resource_ref,new_state,reason,policy_version,correlation_id)
		VALUES($1::uuid,$2,'finance.variable_cost.attribute','apgic/finance-operations','ledger/'||$3,
		jsonb_build_object('order_id',$4::text,'category',$5::text,'grant_id',$6::text,'authorization_audit',$7::text),
		$8,'finance-variable-cost-v1',$9)`, id, actor, ledgerID, orderID, category, grant, authorization, reason, "finance-cost:"+id); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO finance_variable_cost_attributions(ledger_entry_id,order_id,category,audit_id,recorded_at)
		VALUES($1::uuid,$2::uuid,$3,$4::uuid,clock_timestamp())`, ledgerID, orderID, category, id); err != nil {
		return err
	}
	return tx.Commit()
}
