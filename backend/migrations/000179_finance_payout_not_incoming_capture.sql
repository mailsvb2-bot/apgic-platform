-- An incoming acquisition (or the same bank payment ID without its envelope)
-- cannot prove an outgoing disbursement. Retain prior evidence unchanged;
-- remove only its authority to project a confirmed payout.
CREATE FUNCTION apgic_finance_is_incoming_payout_reference(instruction uuid, receipt text)
RETURNS boolean LANGUAGE sql STABLE AS $$
 SELECT EXISTS (
   SELECT 1 FROM finance_settlement_instructions s
   JOIN payment_attempts a ON a.id=s.payment_attempt_id
   JOIN payment_provider_config_versions cfg ON cfg.id=s.provider_config_id
   JOIN connector_instances ci ON ci.id=cfg.provider_instance_id
   WHERE s.id=instruction AND btrim(COALESCE(a.provider_reference,''))<>''
   AND (
     btrim(a.provider_reference)=btrim(receipt)
     OR (ci.provider_kind='TBANK' AND a.provider_reference ~ '^tbank/[^/]+/[0-9]+$'
         AND btrim(receipt) ~ '^[0-9]+$'
         AND ltrim(split_part(a.provider_reference,'/',3),'0')=ltrim(btrim(receipt),'0'))
   )
 );
$$;
REVOKE ALL ON FUNCTION apgic_finance_is_incoming_payout_reference(uuid,text) FROM PUBLIC;

CREATE FUNCTION apgic_finance_reject_incoming_payout_reference() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF NEW.evidence_kind='PAYOUT_EXECUTED'
    AND apgic_finance_is_incoming_payout_reference(NEW.settlement_instruction_id,NEW.provider_reference) THEN
   RAISE check_violation USING CONSTRAINT='finance_payout_incoming_reference',
     MESSAGE='incoming payment cannot establish an outgoing payout';
 END IF;
 RETURN NEW;
END;
$$;
CREATE TRIGGER finance_payout_incoming_reference
 BEFORE INSERT ON finance_provider_evidence
 FOR EACH ROW EXECUTE FUNCTION apgic_finance_reject_incoming_payout_reference();

CREATE VIEW finance_incoming_payout_receipts AS
SELECT DISTINCT e.settlement_instruction_id
FROM finance_payout_receipt_candidates e
WHERE apgic_finance_is_incoming_payout_reference(e.settlement_instruction_id,e.receipt_reference);
REVOKE ALL ON finance_incoming_payout_receipts FROM PUBLIC;

CREATE OR REPLACE VIEW finance_authorized_payout_evidence AS
SELECT e.id,e.settlement_instruction_id,e.occurred_at,e.received_at
FROM finance_payout_receipt_candidates e
JOIN finance_payout_receipt_bindings b ON b.provider_instance_id=e.provider_instance_id
 AND b.receipt_reference=e.receipt_reference AND b.settlement_instruction_id=e.settlement_instruction_id
WHERE NOT apgic_finance_is_incoming_payout_reference(e.settlement_instruction_id,e.receipt_reference);
REVOKE ALL ON finance_authorized_payout_evidence FROM PUBLIC;
