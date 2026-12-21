-- A statement dated after it was received cannot confirm a reconciliation.
-- Leave older invalid rows available for audit without treating them as proof.
ALTER TABLE finance_provider_evidence ADD CONSTRAINT finance_statement_receipt_chronology
  CHECK (evidence_kind <> 'STATEMENT_LINE' OR occurred_at<=received_at) NOT VALID;

CREATE VIEW finance_verified_statement_evidence AS
SELECT e.id,e.settlement_instruction_id,e.occurred_at,e.received_at
FROM finance_provider_evidence e
JOIN finance_settlement_instructions s ON s.id=e.settlement_instruction_id
JOIN payment_provider_config_versions p ON p.id=s.provider_config_id
WHERE e.evidence_kind='STATEMENT_LINE'
  AND e.provider_instance_id=p.provider_instance_id AND e.currency=s.currency
  AND e.occurred_at<=e.received_at;
REVOKE ALL ON finance_verified_statement_evidence FROM PUBLIC;

CREATE OR REPLACE VIEW finance_current_settlement_reconciliation AS
SELECT s.id AS settlement_id,s.order_id,s.currency,s.created_at,
       s.platform_fee_minor,s.total_amount_minor,
       r.id AS reconciliation_id,r.outcome,r.provider_fee_minor,r.decided_at
FROM finance_settlement_instructions s
LEFT JOIN LATERAL (
  SELECT x.id,x.outcome,x.provider_fee_minor,x.decided_at,
         x.settlement_evidence_id,x.payout_evidence_id,x.statement_evidence_id
  FROM finance_reconciliation_results x
  JOIN finance_authorized_payout_evidence e
    ON e.id=x.payout_evidence_id AND e.settlement_instruction_id=s.id
  JOIN finance_verified_statement_evidence stmt
    ON stmt.id=x.statement_evidence_id AND stmt.settlement_instruction_id=s.id
  WHERE x.settlement_instruction_id=s.id AND x.currency=s.currency
  ORDER BY x.decided_at DESC,x.id DESC LIMIT 1
  -- Check freshness after selecting the current result. An older match
  -- must not reappear when a newer result no longer covers the input set.
) r ON r.statement_evidence_id=(
  SELECT e.id FROM finance_verified_statement_evidence e
  WHERE e.settlement_instruction_id=s.id
  ORDER BY e.occurred_at DESC,e.received_at DESC,e.id DESC LIMIT 1
) AND r.settlement_evidence_id=(
  SELECT e.id FROM finance_verified_settlement_evidence e
  WHERE e.settlement_instruction_id=s.id
  ORDER BY e.occurred_at DESC,e.received_at DESC,e.id DESC LIMIT 1
) AND r.payout_evidence_id=(
  SELECT e.id FROM finance_authorized_payout_evidence e
  WHERE e.settlement_instruction_id=s.id
  ORDER BY e.occurred_at DESC,e.received_at DESC,e.id DESC LIMIT 1
);
REVOKE ALL ON finance_current_settlement_reconciliation FROM PUBLIC;

