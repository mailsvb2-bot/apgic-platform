-- APGIC does not execute or custody a bank payout. The provider must attest
-- both initiation and an independent final readback for the *same* outgoing
-- payment on the original bank deal and authorized payout decision.
ALTER TABLE finance_provider_evidence DROP CONSTRAINT finance_provider_evidence_evidence_kind_check;
ALTER TABLE finance_provider_evidence ADD CONSTRAINT finance_provider_evidence_evidence_kind_check
 CHECK (evidence_kind IN ('SETTLEMENT_EXECUTED','PAYOUT_ELIGIBILITY','PAYOUT_ACCEPTED','PAYOUT_EXECUTED','PAYOUT_FAILED',
 'STATEMENT_LINE','DISPUTE_CHARGEBACK','DISPUTE_REFUND','DISPUTE_REVERSAL','VARIABLE_COST'));
ALTER TABLE finance_provider_evidence ADD COLUMN bank_payout_decision_id uuid REFERENCES finance_payout_decisions(id),
 ADD COLUMN bank_deal_id text, ADD COLUMN bank_order_id text, ADD COLUMN bank_payment_id text,
 ADD COLUMN bank_status text, ADD COLUMN bank_observation_source text;
ALTER TABLE finance_provider_evidence ADD CONSTRAINT finance_bank_payout_observation_shape CHECK (
 (bank_payout_decision_id IS NULL AND bank_deal_id IS NULL AND bank_order_id IS NULL AND bank_payment_id IS NULL
  AND bank_status IS NULL AND bank_observation_source IS NULL)
 OR (evidence_kind IN ('PAYOUT_ACCEPTED','PAYOUT_EXECUTED','PAYOUT_FAILED') AND bank_payout_decision_id IS NOT NULL
  AND bank_deal_id IS NOT NULL AND bank_order_id IS NOT NULL AND bank_payment_id IS NOT NULL
  AND bank_status IS NOT NULL AND bank_observation_source IS NOT NULL));
CREATE INDEX finance_bank_payout_acceptance_lookup ON finance_provider_evidence(settlement_instruction_id,bank_payout_decision_id,bank_payment_id)
 WHERE evidence_kind='PAYOUT_ACCEPTED';

CREATE FUNCTION apgic_finance_bank_payout_observation_guard() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE deal text; decision finance_payout_decisions%ROWTYPE; bound uuid;
BEGIN
 IF NEW.evidence_kind NOT IN ('PAYOUT_ACCEPTED','PAYOUT_EXECUTED','PAYOUT_FAILED') THEN RETURN NEW; END IF;
 -- The same per-instruction lock is used by sequenced provider ingestion.
 PERFORM 1 FROM finance_settlement_instructions WHERE id=NEW.settlement_instruction_id FOR NO KEY UPDATE;
 SELECT b.deal_id INTO deal FROM finance_settlement_instructions s
 JOIN bank_deal_bindings b ON b.payment_attempt_id=s.payment_attempt_id AND b.provider_config_id=s.provider_config_id
 WHERE s.id=NEW.settlement_instruction_id;
 IF deal IS NULL THEN
   IF NEW.evidence_kind='PAYOUT_ACCEPTED' OR NEW.bank_payout_decision_id IS NOT NULL THEN
     RAISE check_violation USING CONSTRAINT='finance_bank_payout_observation', MESSAGE='bank deal binding required';
   END IF;
   RETURN NEW;
 END IF;
 SELECT d.* INTO decision FROM finance_payout_decisions d
 JOIN finance_verified_payout_authorizations v ON v.id=d.id AND v.settlement_instruction_id=d.settlement_instruction_id
 WHERE d.id=NEW.bank_payout_decision_id AND d.settlement_instruction_id=NEW.settlement_instruction_id AND d.decision='ALLOW';
 IF NOT FOUND OR NEW.bank_deal_id IS DISTINCT FROM deal
 OR NEW.bank_order_id IS DISTINCT FROM decision.id::text
 OR NEW.bank_payment_id IS NULL OR NEW.bank_payment_id !~ '^[1-9][0-9]{0,19}$'
 OR (CASE WHEN NEW.bank_payment_id ~ '^[1-9][0-9]{0,19}$' THEN NEW.bank_payment_id::numeric>18446744073709551615 ELSE TRUE END)
 OR NEW.provider_reference IS DISTINCT FROM NEW.bank_payment_id
 OR apgic_finance_is_incoming_payout_reference(NEW.settlement_instruction_id,NEW.bank_payment_id)
 OR NEW.gross_amount_minor IS DISTINCT FROM decision.amount_minor OR NEW.currency IS DISTINCT FROM decision.currency
 OR NEW.occurred_at<decision.decided_at OR NEW.occurred_at>NEW.received_at OR NEW.received_at>clock_timestamp() THEN
   RAISE check_violation USING CONSTRAINT='finance_bank_payout_observation', MESSAGE='outgoing payout identity or authorization mismatch';
 END IF;
 IF NEW.evidence_kind='PAYOUT_ACCEPTED' THEN
   IF NEW.bank_observation_source IS DISTINCT FROM 'INIT' OR NEW.bank_status NOT IN
      ('NEW','CHECKING','CHECKED','AUTHORIZING','AUTHORIZED','CREDIT_CHECKING','COMPLETING','COMPLETED')
      OR EXISTS(SELECT 1 FROM finance_provider_evidence e WHERE e.evidence_kind='PAYOUT_ACCEPTED'
        AND e.settlement_instruction_id=NEW.settlement_instruction_id AND e.bank_payment_id<>NEW.bank_payment_id) THEN
     RAISE check_violation USING CONSTRAINT='finance_bank_payout_observation', MESSAGE='invalid or conflicting bank initiation observation';
   END IF;
   -- Reuse the canonical payout receipt affinity fence. Two settlements cannot
   -- attach the same bank payment ID even before the final readback arrives.
   INSERT INTO finance_payout_receipt_bindings(provider_instance_id,receipt_reference,settlement_instruction_id)
   VALUES(NEW.provider_instance_id,NEW.bank_payment_id,NEW.settlement_instruction_id)
   ON CONFLICT(provider_instance_id,receipt_reference) DO NOTHING;
   SELECT settlement_instruction_id INTO bound FROM finance_payout_receipt_bindings
   WHERE provider_instance_id=NEW.provider_instance_id AND receipt_reference=NEW.bank_payment_id;
   IF bound IS DISTINCT FROM NEW.settlement_instruction_id THEN
     RAISE check_violation USING CONSTRAINT='finance_payout_receipt_affinity', MESSAGE='bank payout ID has another owner';
   END IF;
 ELSE
   IF NEW.bank_observation_source IS DISTINCT FROM 'GET_STATE'
    OR NEW.bank_status IS DISTINCT FROM (CASE WHEN NEW.evidence_kind='PAYOUT_EXECUTED' THEN 'COMPLETED' ELSE 'REJECTED' END)
    OR NOT EXISTS(SELECT 1 FROM finance_provider_evidence e WHERE e.evidence_kind='PAYOUT_ACCEPTED'
      AND e.provider_instance_id=NEW.provider_instance_id AND e.settlement_instruction_id=NEW.settlement_instruction_id
      AND e.bank_payout_decision_id=NEW.bank_payout_decision_id AND e.bank_deal_id=NEW.bank_deal_id
      AND e.bank_order_id=NEW.bank_order_id AND e.bank_payment_id=NEW.bank_payment_id
      AND e.occurred_at<=NEW.occurred_at AND e.received_at<=NEW.received_at) THEN
     RAISE check_violation USING CONSTRAINT='finance_bank_payout_observation', MESSAGE='final status requires prior bank acceptance of the same outgoing payout';
   END IF;
 END IF;
 RETURN NEW;
END;
$$;
CREATE TRIGGER finance_bank_payout_observation
 BEFORE INSERT ON finance_provider_evidence FOR EACH ROW EXECUTE FUNCTION apgic_finance_bank_payout_observation_guard();

-- Generic certified connector proofs retain their existing contract.
-- Historic untyped bank-deal proofs stay in the ledger but cannot be treated
-- as confirmed outgoing payment evidence. Only new guarded observations can.
CREATE VIEW finance_verified_bank_payout_observations AS
SELECT e.id,e.settlement_instruction_id,e.evidence_kind
FROM finance_provider_evidence e
WHERE e.bank_payout_decision_id IS NOT NULL AND e.bank_observation_source='GET_STATE'
 AND ((e.evidence_kind='PAYOUT_EXECUTED' AND e.bank_status='COMPLETED')
   OR (e.evidence_kind='PAYOUT_FAILED' AND e.bank_status='REJECTED'));
REVOKE ALL ON finance_verified_bank_payout_observations FROM PUBLIC;

CREATE OR REPLACE VIEW finance_authorized_payout_evidence AS
SELECT e.id,e.settlement_instruction_id,e.occurred_at,e.received_at
FROM finance_payout_receipt_candidates e
JOIN finance_payout_receipt_bindings b ON b.provider_instance_id=e.provider_instance_id
 AND b.receipt_reference=e.receipt_reference AND b.settlement_instruction_id=e.settlement_instruction_id
WHERE NOT apgic_finance_is_incoming_payout_reference(e.settlement_instruction_id,e.receipt_reference)
 AND (NOT EXISTS(SELECT 1 FROM finance_settlement_instructions s JOIN bank_deal_bindings d
   ON d.payment_attempt_id=s.payment_attempt_id AND d.provider_config_id=s.provider_config_id WHERE s.id=e.settlement_instruction_id)
 OR EXISTS(SELECT 1 FROM finance_verified_bank_payout_observations v WHERE v.id=e.id));
REVOKE ALL ON finance_authorized_payout_evidence FROM PUBLIC;

CREATE VIEW finance_unverified_bank_payout_receipts AS
SELECT DISTINCT e.settlement_instruction_id FROM finance_payout_receipt_candidates e
JOIN finance_settlement_instructions s ON s.id=e.settlement_instruction_id
JOIN bank_deal_bindings d ON d.payment_attempt_id=s.payment_attempt_id AND d.provider_config_id=s.provider_config_id
WHERE NOT EXISTS(SELECT 1 FROM finance_verified_bank_payout_observations v WHERE v.id=e.id);
REVOKE ALL ON finance_unverified_bank_payout_receipts FROM PUBLIC;
