-- Preserve prior immutable payout decisions while allowing a new evaluation
-- when the missing settlement proof arrives. One ALLOW per settlement remains.
ALTER TABLE finance_payout_decisions DROP CONSTRAINT finance_payout_decisions_eligibility_evidence_id_key;
ALTER TABLE finance_payout_decisions DROP CONSTRAINT finance_payout_decisions_reason_code_check;
ALTER TABLE finance_payout_decisions ADD CONSTRAINT finance_payout_decisions_reason_code_check CHECK (reason_code IN (
 'PAYOUT_INSTRUCTION_READY','PAYOUT_PROVIDER_ELIGIBILITY_NOT_CONFIRMED','PAYOUT_SETTLEMENT_EVIDENCE_MISSING',
 'PAYOUT_PROVIDER_CAPABILITY_MISSING','PAYOUT_REFUND_BLOCKED'));
ALTER TABLE finance_settlement_holds DROP CONSTRAINT finance_settlement_holds_reason_code_check;
ALTER TABLE finance_settlement_holds ADD CONSTRAINT finance_settlement_holds_reason_code_check CHECK (reason_code IN (
 'POLICY_NOT_CONFIGURED','POLICY_SNAPSHOT_MISMATCH','PROVIDER_PROFILE_MISSING','PROVIDER_CAPABILITY_MISSING',
 'PROVIDER_AFFINITY_VIOLATION','REFUNDED_BEFORE_SETTLEMENT','REFUND_PENDING'));
-- Guard direct SQL callers too; refund admission already locks the same attempt.
CREATE FUNCTION apgic_finance_refund_interlock() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE attempt_id uuid; target_order uuid;
BEGIN
 IF TG_TABLE_NAME='finance_settlement_instructions' THEN
  attempt_id := NEW.payment_attempt_id;
  target_order := NEW.order_id;
 ELSE
  IF NEW.decision <> 'ALLOW' THEN RETURN NEW; END IF;
  SELECT payment_attempt_id,order_id INTO attempt_id,target_order FROM finance_settlement_instructions WHERE id=NEW.settlement_instruction_id;
 END IF;
 PERFORM 1 FROM payment_attempts WHERE id=attempt_id FOR UPDATE;
 IF EXISTS (SELECT 1 FROM refund_requests WHERE order_id=target_order AND state<>'FAILED_TERMINAL') THEN
  RAISE EXCEPTION 'finance instruction blocked by refund obligation';
 END IF;
 RETURN NEW;
END;
$$;
CREATE TRIGGER finance_settlement_refund_interlock BEFORE INSERT ON finance_settlement_instructions
 FOR EACH ROW EXECUTE FUNCTION apgic_finance_refund_interlock();
CREATE TRIGGER finance_payout_refund_interlock BEFORE INSERT ON finance_payout_decisions
 FOR EACH ROW EXECUTE FUNCTION apgic_finance_refund_interlock();
