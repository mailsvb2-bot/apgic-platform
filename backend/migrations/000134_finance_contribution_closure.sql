-- The existing Finance owner records an independently reviewed document
-- package, not an inference that a finite number of receipts is complete.
-- The exact current source set is retained for reproducibility and invalidation.
CREATE VIEW finance_contribution_sources AS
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

CREATE TABLE finance_contribution_closures (
 id uuid PRIMARY KEY REFERENCES audit_records(id),
 order_id uuid NOT NULL REFERENCES orders(id),
 source_set jsonb NOT NULL CHECK(jsonb_typeof(source_set)='object'),
 document_ref text NOT NULL CHECK(length(btrim(document_ref)) BETWEEN 10 AND 500),
 closed_at timestamptz NOT NULL DEFAULT clock_timestamp()
);
CREATE INDEX finance_contribution_closure_order_idx ON finance_contribution_closures(order_id,closed_at DESC,id);
CREATE TRIGGER finance_contribution_closure_append_only BEFORE UPDATE OR DELETE
 ON finance_contribution_closures FOR EACH ROW EXECUTE FUNCTION apgic_reject_mutation();
REVOKE ALL ON finance_contribution_closures FROM PUBLIC;
CREATE FUNCTION finance_contribution_closure_guard() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF NOT EXISTS(SELECT 1 FROM finance_contribution_sources s JOIN audit_records a ON a.id=NEW.id
   WHERE s.order_id=NEW.order_id AND s.ready AND s.source_set=NEW.source_set
   AND a.action='platform.admin.finance.contribution.close' AND a.scope='apgic/platform-admin'
   AND a.resource_ref='finance-contribution/'||NEW.order_id::text
   AND a.new_state->>'document_ref'=NEW.document_ref) THEN
   RAISE EXCEPTION 'contribution closure requires current complete evidence and admin audit';
 END IF;
 RETURN NEW;
END; $$;
CREATE TRIGGER finance_contribution_closure_guard BEFORE INSERT ON finance_contribution_closures
 FOR EACH ROW EXECUTE FUNCTION finance_contribution_closure_guard();

-- Keep the old diagnostic separate from independently attested contribution.
-- A new receipt, permission, statement or reconciliation invalidates closure.
CREATE VIEW finance_attested_order_contribution AS
SELECT s.order_id,s.currency,s.created_at,s.platform_fee_minor,
 CASE WHEN s.ready AND c.source_set=s.source_set THEN
   s.platform_fee_minor::numeric-s.platform_paid_fee_minor::numeric-s.cost_minor END AS contribution_minor,
 CASE WHEN NOT s.ready THEN 'SOURCE_EVIDENCE_INCOMPLETE'
      WHEN c.id IS NULL THEN 'DOCUMENT_REVIEW_REQUIRED'
      WHEN c.source_set<>s.source_set THEN 'REVIEW_STALE'
      ELSE 'DOCUMENT_REVIEWED' END AS status
FROM finance_contribution_sources s LEFT JOIN LATERAL (
 SELECT x.id,x.source_set FROM finance_contribution_closures x WHERE x.order_id=s.order_id
 ORDER BY x.closed_at DESC,x.id DESC LIMIT 1
) c ON true;
REVOKE ALL ON finance_attested_order_contribution FROM PUBLIC;
