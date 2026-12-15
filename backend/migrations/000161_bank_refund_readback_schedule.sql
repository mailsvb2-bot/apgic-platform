-- Provider readback is a diagnostic fact, not a signed refund receipt.
-- Preserve the first authenticated REFUNDED observation without synthesizing
-- a payment webhook or authorizing another Cancel.
CREATE TABLE bank_refund_readback_schedule (
 refund_id uuid PRIMARY KEY REFERENCES refund_requests(id),
 retry_after timestamptz NOT NULL DEFAULT clock_timestamp(),
 confirmed_at timestamptz
);
CREATE INDEX bank_refund_readback_due_idx ON bank_refund_readback_schedule(retry_after,refund_id) WHERE confirmed_at IS NULL;
CREATE FUNCTION apgic_bank_refund_readback_guard() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF TG_OP='DELETE' THEN RAISE EXCEPTION 'refund readback history is immutable'; END IF;
 IF NEW.refund_id<>OLD.refund_id OR (OLD.confirmed_at IS NOT NULL AND NEW.confirmed_at IS DISTINCT FROM OLD.confirmed_at) THEN
  RAISE EXCEPTION 'refund readback confirmation is immutable';
 END IF;
 RETURN NEW;
END;
$$;
CREATE TRIGGER bank_refund_readback_guard BEFORE UPDATE OR DELETE ON bank_refund_readback_schedule
 FOR EACH ROW EXECUTE FUNCTION apgic_bank_refund_readback_guard();
REVOKE ALL ON bank_refund_readback_schedule FROM PUBLIC;
