-- The payment provider must explicitly identify the platform-paid share
-- on its signed statement. Historic statements remain unknown, not zero.
ALTER TABLE finance_provider_evidence ADD COLUMN platform_paid_fee_minor bigint;
ALTER TABLE finance_provider_evidence ADD CONSTRAINT finance_platform_paid_fee_shape
 CHECK (platform_paid_fee_minor IS NULL OR
 (evidence_kind='STATEMENT_LINE' AND platform_paid_fee_minor>=0
 AND platform_paid_fee_minor<=provider_fee_minor AND occurred_at<=received_at));

-- Bind fee responsibility to the exact statement used in the latest
-- reconciliation. Do not select an unrelated or newer unverified statement.
CREATE VIEW finance_reconciled_platform_fee_expense AS
SELECT f.order_id,f.reconciliation_id,e.platform_paid_fee_minor
FROM finance_current_settlement_reconciliation f
JOIN finance_reconciliation_results r ON r.id=f.reconciliation_id
JOIN finance_provider_evidence e ON e.id=r.statement_evidence_id
 AND e.settlement_instruction_id=f.settlement_id AND e.currency=f.currency
 AND e.evidence_kind='STATEMENT_LINE' AND e.provider_fee_minor=f.provider_fee_minor
WHERE f.outcome='MATCHED' AND f.decided_at<=now()
 AND e.received_at<=f.decided_at AND e.occurred_at<=f.decided_at;
REVOKE ALL ON finance_reconciled_platform_fee_expense FROM PUBLIC;
