-- A document review cannot override the latest provider evidence.
CREATE OR REPLACE VIEW finance_contribution_sources AS
SELECT f.order_id,f.settlement_id,f.currency,f.created_at,f.reconciliation_id,
 f.platform_fee_minor, p.platform_paid_fee_minor,
 c.cost_minor,c.unresolved, jsonb_build_object(
 'reconciliation',f.reconciliation_id,
 'provider_evidence',(SELECT coalesce(jsonb_agg(e.id ORDER BY e.id),'[]'::jsonb)
   FROM finance_provider_evidence e WHERE e.settlement_instruction_id=f.settlement_id),
 'permissions',(SELECT coalesce(jsonb_agg(to_jsonb(g) ORDER BY g.provider_instance_id,g.category),'[]'::jsonb)
   FROM finance_provider_cost_permissions g WHERE g.settlement_instruction_id=f.settlement_id),
 'costs',c.entries) AS source_set,
 (f.outcome='MATCHED' AND f.decided_at<=now() AND p.platform_paid_fee_minor IS NOT NULL
 AND EXISTS (
   SELECT 1 FROM finance_reconciliation_results r
   WHERE r.id=f.reconciliation_id
   AND r.statement_evidence_id=(SELECT e.id FROM finance_provider_evidence e
      WHERE e.settlement_instruction_id=f.settlement_id AND e.evidence_kind='STATEMENT_LINE'
      ORDER BY e.occurred_at DESC,e.received_at DESC,e.id DESC LIMIT 1)
   AND r.settlement_evidence_id=(SELECT e.id FROM finance_provider_evidence e
      WHERE e.settlement_instruction_id=f.settlement_id AND e.evidence_kind='SETTLEMENT_EXECUTED'
      ORDER BY e.occurred_at DESC,e.received_at DESC,e.id DESC LIMIT 1)
   AND r.payout_evidence_id=(SELECT e.id FROM finance_provider_evidence e
      WHERE e.settlement_instruction_id=f.settlement_id AND e.evidence_kind='PAYOUT_EXECUTED'
      ORDER BY e.occurred_at DESC,e.received_at DESC,e.id DESC LIMIT 1)
 )
 AND c.unresolved=0 AND NOT EXISTS(SELECT 1 FROM refund_requests r WHERE r.order_id=f.order_id)
 AND NOT EXISTS(SELECT 1 FROM finance_dispute_effects d WHERE d.settlement_instruction_id=f.settlement_id)
 AND NOT EXISTS(SELECT 1 FROM finance_reconciliation_discrepancies d
   JOIN finance_reconciliation_results r ON r.id=d.result_id
   WHERE r.settlement_instruction_id=f.settlement_id AND NOT EXISTS(
     SELECT 1 FROM finance_discrepancy_resolutions x WHERE x.discrepancy_id=d.id))
 AND NOT EXISTS(SELECT 1 FROM finance_provider_evidence e
   WHERE e.settlement_instruction_id=f.settlement_id AND
    (e.received_at>now() OR e.occurred_at>now() OR
     (e.evidence_kind='VARIABLE_COST' AND NOT EXISTS(
       SELECT 1 FROM finance_variable_cost_coverage v JOIN ledger_entries l ON l.id=v.ledger_entry_id
       WHERE v.order_id=f.order_id AND v.coverage_state='ATTRIBUTED'
       AND l.provider_evidence_ref='finance-evidence/'||e.id::text))))
 ) IS TRUE AS ready
FROM finance_current_settlement_reconciliation f
LEFT JOIN finance_reconciled_platform_fee_expense p ON p.order_id=f.order_id AND p.reconciliation_id=f.reconciliation_id
CROSS JOIN LATERAL (
 SELECT coalesce(sum(v.amount_minor) FILTER(WHERE v.coverage_state='ATTRIBUTED'),0) AS cost_minor,
 count(*) FILTER(WHERE v.coverage_state<>'ATTRIBUTED' OR v.recorded_at>now() OR v.occurred_at>now()) AS unresolved,
 coalesce(jsonb_agg(to_jsonb(v) ORDER BY v.ledger_entry_id),'[]'::jsonb) AS entries
 FROM finance_variable_cost_coverage v WHERE v.order_id=f.order_id
) c;
REVOKE ALL ON finance_contribution_sources FROM PUBLIC;

