-- Resolve every attributed expense back to its signed supplier receipt.
-- An attribution alone is not evidence that an external cost was incurred.
-- Keep the existing ledger and contribution projection as canonical owners.
CREATE OR REPLACE VIEW finance_variable_cost_coverage AS
SELECT o.id AS order_id,o.currency,l.id AS ledger_entry_id,l.occurred_at,
       l.amount_minor,a.recorded_at,
       CASE WHEN a.ledger_entry_id IS NULL THEN 'UNATTRIBUTED'
            WHEN a.order_id<>o.id OR l.currency<>o.currency THEN 'CONFLICT'
            WHEN e.id IS NULL THEN 'UNVERIFIED'
            ELSE 'ATTRIBUTED' END AS coverage_state
FROM ledger_entries l
JOIN orders o ON o.id::text=split_part(l.economic_event_ref,'/',2)
LEFT JOIN finance_variable_cost_attributions a ON a.ledger_entry_id=l.id
LEFT JOIN finance_settlement_instructions s ON s.order_id=o.id
LEFT JOIN finance_provider_evidence e ON e.settlement_instruction_id=s.id
 AND e.evidence_kind='VARIABLE_COST'
 AND l.provider_evidence_ref='finance-evidence/'||e.id::text
 AND l.economic_event_ref='order/'||o.id::text||'/variable-cost/'||e.id::text
 AND l.debit_account_ref='platform/variable-cost/'||lower(e.cost_category)
 AND l.credit_account_ref='external-provider/'||e.provider_instance_id::text
 AND a.category=e.cost_category AND l.amount_minor=e.gross_amount_minor
 AND l.currency=e.currency AND l.occurred_at=e.occurred_at
 AND e.received_at<=a.recorded_at
WHERE l.debit_account_ref LIKE 'platform/variable-cost/%'
  AND starts_with(l.economic_event_ref,'order/'||o.id::text||'/variable-cost/');

-- Reuse the same verification rather than counting a second, weaker
-- population in the market and finance cost totals.
CREATE OR REPLACE VIEW finance_attributed_variable_costs AS
SELECT a.order_id,a.category,l.id AS ledger_entry_id,l.amount_minor,
       l.currency,l.occurred_at,a.recorded_at
FROM finance_variable_cost_attributions a
JOIN ledger_entries l ON l.id=a.ledger_entry_id
JOIN finance_variable_cost_coverage c ON c.ledger_entry_id=l.id
 AND c.order_id=a.order_id AND c.coverage_state='ATTRIBUTED';
REVOKE ALL ON finance_variable_cost_coverage FROM PUBLIC;
REVOKE ALL ON finance_attributed_variable_costs FROM PUBLIC;
