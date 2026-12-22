-- A2C final outcomes are mutually exclusive. Preserve both signed reports
-- when they contradict one another; neither can prove the current payout.
-- The same authorized payout and provider identity were already checked by
-- finance_bank_payout_observation; never merge different payout identities.
CREATE INDEX finance_bank_payout_final_lookup
 ON finance_provider_evidence(settlement_instruction_id,provider_instance_id,
    bank_payout_decision_id,bank_deal_id,bank_order_id,bank_payment_id,bank_status)
 WHERE bank_observation_source='GET_STATE'
   AND evidence_kind IN ('PAYOUT_EXECUTED','PAYOUT_FAILED');

CREATE VIEW finance_conflicted_bank_payout_observations AS
SELECT DISTINCT settlement_instruction_id
FROM (
 SELECT settlement_instruction_id,provider_instance_id,bank_payout_decision_id,
        bank_deal_id,bank_order_id,bank_payment_id
 FROM finance_provider_evidence
 WHERE bank_payout_decision_id IS NOT NULL AND bank_observation_source='GET_STATE'
   AND ((evidence_kind='PAYOUT_EXECUTED' AND bank_status='COMPLETED')
     OR (evidence_kind='PAYOUT_FAILED' AND bank_status='REJECTED'))
 GROUP BY settlement_instruction_id,provider_instance_id,bank_payout_decision_id,
          bank_deal_id,bank_order_id,bank_payment_id
 HAVING count(DISTINCT bank_status)>1
) conflicting_identity;
REVOKE ALL ON finance_conflicted_bank_payout_observations FROM PUBLIC;

-- Existing specialist, admin and reconciliation projections consume this
-- view. Historical statements/ledger/evidence remain intact and visible for
-- audit; no second payout instruction, automatic correction or money movement.
CREATE OR REPLACE VIEW finance_verified_bank_payout_observations AS
SELECT e.id,e.settlement_instruction_id,e.evidence_kind
FROM finance_provider_evidence e
WHERE e.bank_payout_decision_id IS NOT NULL AND e.bank_observation_source='GET_STATE'
 AND ((e.evidence_kind='PAYOUT_EXECUTED' AND e.bank_status='COMPLETED')
   OR (e.evidence_kind='PAYOUT_FAILED' AND e.bank_status='REJECTED'))
 AND NOT EXISTS(SELECT 1 FROM finance_conflicted_bank_payout_observations c
                WHERE c.settlement_instruction_id=e.settlement_instruction_id);
REVOKE ALL ON finance_verified_bank_payout_observations FROM PUBLIC;
