-- Stable boundary for the canonical finance-operations queue. Discrepancy
-- creation time and ID are append-only and do not change after resolution.
CREATE INDEX finance_discrepancy_queue_created_id_idx
    ON finance_reconciliation_discrepancies(created_at,id);
