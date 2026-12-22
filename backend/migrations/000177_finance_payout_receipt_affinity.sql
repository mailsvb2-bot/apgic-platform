-- A provider payout receipt identifies one outgoing payout, not a batch or
-- the incoming acquisition. Repeated observations of that same receipt
-- for the same settlement are permitted, but cannot prove a second payout.
-- Historical conflicts stay immutable and are explicitly excluded from the
-- authorized projection; no historical ledger or evidence row is rewritten.
CREATE VIEW finance_payout_receipt_candidates AS
SELECT e.id,e.settlement_instruction_id,e.occurred_at,e.received_at,
       e.provider_instance_id,btrim(e.provider_reference) AS receipt_reference
FROM finance_provider_evidence e
JOIN finance_settlement_instructions s ON s.id=e.settlement_instruction_id
JOIN payment_provider_config_versions p ON p.id=s.provider_config_id
JOIN finance_verified_payout_authorizations d ON d.settlement_instruction_id=s.id
WHERE e.evidence_kind='PAYOUT_EXECUTED'
  AND e.provider_instance_id=p.provider_instance_id AND e.currency=s.currency
  AND e.gross_amount_minor=s.beneficiary_amount_minor
  AND d.decided_at<=e.occurred_at AND e.occurred_at<=e.received_at;
REVOKE ALL ON finance_payout_receipt_candidates FROM PUBLIC;

-- An immutable uniqueness index for the existing evidence owner. A NULL
-- settlement is reserved for an ambiguous historical reference: it cannot
-- be claimed by either competing settlement or a new provider event.
CREATE TABLE finance_payout_receipt_bindings (
  provider_instance_id uuid NOT NULL REFERENCES connector_instances(id),
  receipt_reference text NOT NULL CHECK (receipt_reference=btrim(receipt_reference) AND receipt_reference<>''),
  settlement_instruction_id uuid REFERENCES finance_settlement_instructions(id),
  PRIMARY KEY(provider_instance_id,receipt_reference)
);
INSERT INTO finance_payout_receipt_bindings(provider_instance_id,receipt_reference,settlement_instruction_id)
SELECT provider_instance_id,receipt_reference,
       CASE WHEN count(DISTINCT settlement_instruction_id)=1 THEN min(settlement_instruction_id::text)::uuid END
FROM finance_payout_receipt_candidates
GROUP BY provider_instance_id,receipt_reference;
REVOKE ALL ON finance_payout_receipt_bindings FROM PUBLIC;
CREATE TRIGGER finance_payout_receipt_binding_append_only
 BEFORE UPDATE OR DELETE ON finance_payout_receipt_bindings
 FOR EACH ROW EXECUTE FUNCTION apgic_reject_mutation();

-- The primary key is the serialization fence even for concurrent provider
-- streams in separate DB transactions. On conflict, compare the pinned
-- owner; never rewrite or silently appropriate the existing receipt.
CREATE FUNCTION apgic_finance_bind_payout_receipt() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
  receipt finance_payout_receipt_candidates%ROWTYPE;
  bound uuid;
BEGIN
  IF NEW.evidence_kind<>'PAYOUT_EXECUTED' THEN RETURN NEW; END IF;
  SELECT * INTO receipt FROM finance_payout_receipt_candidates WHERE id=NEW.id;
  IF NOT FOUND THEN RETURN NEW; END IF;
  INSERT INTO finance_payout_receipt_bindings(provider_instance_id,receipt_reference,settlement_instruction_id)
  VALUES(receipt.provider_instance_id,receipt.receipt_reference,receipt.settlement_instruction_id)
  ON CONFLICT(provider_instance_id,receipt_reference) DO NOTHING;
  SELECT settlement_instruction_id INTO bound FROM finance_payout_receipt_bindings
  WHERE provider_instance_id=receipt.provider_instance_id AND receipt_reference=receipt.receipt_reference;
  IF bound IS DISTINCT FROM receipt.settlement_instruction_id THEN
    RAISE check_violation USING CONSTRAINT='finance_payout_receipt_affinity',
      MESSAGE='provider payout receipt already bound to another or ambiguous settlement';
  END IF;
  RETURN NEW;
END;
$$;
CREATE TRIGGER finance_payout_receipt_affinity
 AFTER INSERT ON finance_provider_evidence
 FOR EACH ROW EXECUTE FUNCTION apgic_finance_bind_payout_receipt();

CREATE OR REPLACE VIEW finance_authorized_payout_evidence AS
SELECT e.id,e.settlement_instruction_id,e.occurred_at,e.received_at
FROM finance_payout_receipt_candidates e
JOIN finance_payout_receipt_bindings b ON b.provider_instance_id=e.provider_instance_id
  AND b.receipt_reference=e.receipt_reference AND b.settlement_instruction_id=e.settlement_instruction_id;
REVOKE ALL ON finance_authorized_payout_evidence FROM PUBLIC;

CREATE VIEW finance_conflicted_payout_receipts AS
SELECT DISTINCT e.settlement_instruction_id
FROM finance_payout_receipt_candidates e
JOIN finance_payout_receipt_bindings b ON b.provider_instance_id=e.provider_instance_id
  AND b.receipt_reference=e.receipt_reference
WHERE b.settlement_instruction_id IS NULL;
REVOKE ALL ON finance_conflicted_payout_receipts FROM PUBLIC;
