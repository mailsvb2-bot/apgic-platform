-- Observe ledger coverage without treating absent external statements as zero.
-- An attribution is a classification of a ledger fact, not a proof that all
-- expenses have arrived. This view cannot grant production scale admission.
CREATE VIEW finance_variable_cost_coverage AS
SELECT o.id AS order_id,o.currency,l.id AS ledger_entry_id,l.occurred_at,
       l.amount_minor,a.recorded_at,
       CASE WHEN a.ledger_entry_id IS NULL THEN 'UNATTRIBUTED'
            WHEN a.order_id<>o.id OR l.currency<>o.currency THEN 'CONFLICT'
            ELSE 'ATTRIBUTED' END AS coverage_state
FROM ledger_entries l
JOIN orders o ON o.id::text=split_part(l.economic_event_ref,'/',2)
LEFT JOIN finance_variable_cost_attributions a ON a.ledger_entry_id=l.id
WHERE l.debit_account_ref LIKE 'platform/variable-cost/%'
  AND starts_with(l.economic_event_ref,'order/'||o.id::text||'/variable-cost/');
REVOKE ALL ON finance_variable_cost_coverage FROM PUBLIC;
CREATE INDEX ledger_variable_cost_order_lookup_idx
ON ledger_entries ((split_part(economic_event_ref,'/',2)),occurred_at)
WHERE debit_account_ref LIKE 'platform/variable-cost/%';
