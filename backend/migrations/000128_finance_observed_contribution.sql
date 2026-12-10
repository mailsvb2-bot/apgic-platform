-- An order-cohort diagnostic, not realized profit or production margin.
-- All known direct costs follow the order rather than their posting date.
-- Provider fee responsibility and external statement completeness still
-- require independent evidence; never authorize scaling from this view.
CREATE VIEW finance_observed_order_contribution AS
SELECT f.order_id,f.currency,f.created_at,f.reconciliation_id,f.decided_at,
       f.platform_fee_minor,f.provider_fee_minor,
       c.cost_entries,c.attributed_cost_minor,c.unresolved_entries,
       CASE WHEN f.outcome='MATCHED' AND f.decided_at<=now()
         AND f.provider_fee_minor>=0 AND c.unresolved_entries=0
         AND c.cost_entries>0 AND NOT EXISTS(
           SELECT 1 FROM refund_requests r WHERE r.order_id=f.order_id
         ) AND NOT EXISTS(
           SELECT 1 FROM finance_dispute_effects d WHERE d.settlement_instruction_id=f.settlement_id
         ) AND NOT EXISTS(
           SELECT 1 FROM finance_reconciliation_discrepancies d
           JOIN finance_reconciliation_results r ON r.id=d.result_id
           WHERE r.settlement_instruction_id=f.settlement_id
           AND NOT EXISTS(SELECT 1 FROM finance_discrepancy_resolutions x WHERE x.discrepancy_id=d.id)
         )
       THEN f.platform_fee_minor::numeric-f.provider_fee_minor::numeric-c.attributed_cost_minor
       ELSE NULL END AS observed_residual_minor
FROM finance_current_settlement_reconciliation f
CROSS JOIN LATERAL (
 SELECT count(*) AS cost_entries,
        sum(v.amount_minor) FILTER(WHERE v.coverage_state='ATTRIBUTED'
          AND v.recorded_at<=now()) AS attributed_cost_minor,
        count(*) FILTER(WHERE v.coverage_state<>'ATTRIBUTED'
          OR v.recorded_at>now() OR v.occurred_at>now() OR v.currency<>f.currency) AS unresolved_entries
 FROM finance_variable_cost_coverage v WHERE v.order_id=f.order_id
) c;
REVOKE ALL ON finance_observed_order_contribution FROM PUBLIC;
