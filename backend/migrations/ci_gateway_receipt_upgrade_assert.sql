-- Run AFTER the corrected 165 and all subsequent migrations.
DO $$
BEGIN
 IF (SELECT count(*) FROM ci_gateway_receipt_upgrade_expected WHERE event_type='academy.offer.updated')<>4
 OR EXISTS (
   SELECT * FROM ci_gateway_receipt_upgrade_expected
   EXCEPT SELECT event_id,idempotency_key,event_type,aggregate_ref,payload_digest,consumed_at
     FROM event_gateway_receipts
 ) OR (SELECT count(*) FROM event_gateway_receipts WHERE idempotency_key LIKE 'ci-receipt-upgrade:%')<>19
 THEN RAISE EXCEPTION 'legacy gateway receipts changed during upgrade'; END IF;
END $$;

BEGIN;
-- Actual migrated table must accept an offer receipt and all five new finance
-- kinds, but not a receipt for unrecognized events. Roll back this probe.
DO $$
DECLARE kind text; id uuid; bad uuid; blocked boolean:=false;
BEGIN
 FOREACH kind IN ARRAY ARRAY['academy.offer.updated','finance.settlement_instruction.requested',
 'finance.payout_instruction.requested','finance.dispute_effect.recorded',
 'finance.reconciliation_discrepancy.opened','finance.reconciliation_discrepancy.resolved',
 'academy.unknown.event'] LOOP
  id := md5('ci-receipt-upgrade:new:'||kind)::uuid;
  INSERT INTO outbox_events(event_id,idempotency_key,event_type,schema_version,aggregate_ref,aggregate_version,
   correlation_id,occurred_at,producer,payload)
  VALUES(id,'ci-probe:'||kind,kind,'1','ci-probe/'||kind,1,id::text,now(),'ci-isolated-fixture','{}');
  BEGIN
   INSERT INTO event_gateway_receipts(event_id,idempotency_key,event_type,aggregate_ref,payload_digest)
   VALUES(id,'ci-probe:'||kind,kind,'ci-probe/'||kind,repeat('a',64));
  EXCEPTION WHEN check_violation THEN
   IF kind<>'academy.unknown.event' THEN RAISE; END IF;
   blocked:=true;
  END;
 END LOOP;
 IF NOT blocked THEN RAISE EXCEPTION 'unknown receipt kind accepted'; END IF;
END $$;
ROLLBACK;
