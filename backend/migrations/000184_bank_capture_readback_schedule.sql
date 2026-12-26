-- A missing webhook may leave a known immutable payment reference unresolved.
-- Readback is diagnostic only: the signed webhook and canonical writer remain
-- mandatory for capture, entitlement, commission and any external execution.
CREATE TABLE bank_capture_readback_schedule (
 attempt_id uuid PRIMARY KEY REFERENCES payment_attempts(id),
 retry_after timestamptz NOT NULL DEFAULT clock_timestamp(),
 attempts integer NOT NULL DEFAULT 0 CHECK(attempts BETWEEN 0 AND 12),
 last_result text NOT NULL DEFAULT 'NOT_CHECKED' CHECK(last_result IN
 ('NOT_CHECKED','CHECKING','BANK_CONFIGURATION_UNAVAILABLE','NO_CONFIRMED_READBACK','CONFIRMED_WEBHOOK_MISSING')),
 confirmed_at timestamptz,
 CHECK((confirmed_at IS NOT NULL) = (last_result='CONFIRMED_WEBHOOK_MISSING'))
);
CREATE INDEX bank_capture_readback_due_idx ON bank_capture_readback_schedule(retry_after,attempt_id)
 WHERE confirmed_at IS NULL AND attempts<12;
CREATE FUNCTION apgic_bank_capture_readback_guard() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF TG_OP='DELETE' THEN RAISE EXCEPTION 'capture diagnostic history is immutable'; END IF;
 IF NEW.attempt_id<>OLD.attempt_id OR NEW.attempts<OLD.attempts OR
    (OLD.confirmed_at IS NOT NULL AND NEW IS DISTINCT FROM OLD) THEN
  RAISE EXCEPTION 'capture diagnostic evidence is immutable';
 END IF;
 RETURN NEW;
END;
$$;
CREATE TRIGGER bank_capture_readback_guard BEFORE UPDATE OR DELETE ON bank_capture_readback_schedule
 FOR EACH ROW EXECUTE FUNCTION apgic_bank_capture_readback_guard();
REVOKE ALL ON bank_capture_readback_schedule FROM PUBLIC;

-- 000113 predates these real worker loops. A closed name set is still
-- mandatory, but all deployed worker component names must be representable.
ALTER TABLE platform_worker_observations DROP CONSTRAINT platform_worker_observations_component_check;
ALTER TABLE platform_worker_observations ADD CONSTRAINT platform_worker_observations_component_check
 CHECK(component IN ('outbox','calendar','finance-settlement','finance-refunds','finance-reconciliation','live-reminders',
 'finance-payout-recovery','finance-refund-recovery','finance-refund-readback','finance-capture-recovery',
 'finance-capture-readback','finance-bank-reference-recovery','finance-entitlement-recovery',
 'market-liquidity','waitlist-availability','waitlist-email'));
