-- Finance owns the current reconciliation status of every settlement.
-- No settlement without evidence disappears from the denominator.
CREATE VIEW finance_current_settlement_reconciliation AS
SELECT s.id AS settlement_id,s.order_id,s.currency,s.created_at,
       s.platform_fee_minor,s.total_amount_minor,
       r.id AS reconciliation_id,r.outcome,r.provider_fee_minor,r.decided_at
FROM finance_settlement_instructions s
LEFT JOIN LATERAL (
  SELECT x.id,x.outcome,x.provider_fee_minor,x.decided_at
  FROM finance_reconciliation_results x
  WHERE x.settlement_instruction_id=s.id AND x.currency=s.currency
    AND x.decided_at<=now()
  ORDER BY x.decided_at DESC,x.id DESC LIMIT 1
) r ON true;
REVOKE ALL ON finance_current_settlement_reconciliation FROM PUBLIC;
