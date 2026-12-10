-- Finance owns the attribution of documented variable costs to orders.
-- The ledger remains the sole monetary fact. An approved attribution cannot
-- manufacture a new payment or allocate the same ledger entry twice.
CREATE TABLE finance_variable_cost_attributions (
  ledger_entry_id uuid PRIMARY KEY REFERENCES ledger_entries(id),
  order_id uuid NOT NULL REFERENCES orders(id),
  category text NOT NULL CHECK (category IN ('MEDIA','MESSAGING','ACQUISITION','OTHER_DIRECT')),
  audit_id uuid NOT NULL UNIQUE REFERENCES audit_records(id),
  recorded_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX finance_variable_cost_order_idx ON finance_variable_cost_attributions(order_id);
CREATE TRIGGER finance_variable_cost_attributions_append_only
BEFORE UPDATE OR DELETE ON finance_variable_cost_attributions
FOR EACH ROW EXECUTE FUNCTION apgic_reject_mutation();
REVOKE ALL ON finance_variable_cost_attributions FROM PUBLIC;

-- Only expense-side ledger records with matching order currency are eligible.
-- The account namespace deliberately excludes provider captures, refunds,
-- settlements, and dispute effects. Do not infer expenses from gross turnover.
CREATE FUNCTION finance_variable_cost_attribution_guard() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
 IF NOT EXISTS (
   SELECT 1 FROM ledger_entries l JOIN orders o ON o.id=NEW.order_id
   JOIN audit_records a ON a.id=NEW.audit_id
   WHERE l.id=NEW.ledger_entry_id AND l.currency=o.currency
     AND l.debit_account_ref='platform/variable-cost/'||lower(NEW.category)
     AND l.economic_event_ref='order/'||o.id::text
     AND btrim(l.provider_evidence_ref)<>''
     AND l.occurred_at<=NEW.recorded_at
     AND a.action='finance.variable_cost.attribute'
     AND a.scope='apgic/finance-operations'
     AND a.resource_ref='ledger/'||l.id::text
 ) THEN
   RAISE EXCEPTION 'variable cost requires matching expense ledger and finance audit evidence';
 END IF;
 RETURN NEW;
END;
$$;
CREATE TRIGGER finance_variable_cost_attribution_guard
BEFORE INSERT ON finance_variable_cost_attributions
FOR EACH ROW EXECUTE FUNCTION finance_variable_cost_attribution_guard();

CREATE VIEW finance_attributed_variable_costs AS
SELECT a.order_id,a.category,l.id AS ledger_entry_id,l.amount_minor,
       l.currency,l.occurred_at,a.recorded_at
FROM finance_variable_cost_attributions a
JOIN ledger_entries l ON l.id=a.ledger_entry_id;
REVOKE ALL ON finance_attributed_variable_costs FROM PUBLIC;
