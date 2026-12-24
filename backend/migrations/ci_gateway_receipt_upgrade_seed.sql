-- Isolated upgrade database only: seed EVERY type accepted at migration 164.
-- The four offer receipts reproduce the previously accepted legacy records
-- which made migration 165 fail on an otherwise healthy database.
CREATE TABLE ci_gateway_receipt_upgrade_expected AS
WITH kinds(event_type) AS (VALUES
 ('booking.ledger_committed'),('academy.course.created'),('academy.version.drafted'),
 ('academy.module.added'),('academy.lesson.added'),('academy.media.assigned'),
 ('academy.cohort.created'),('academy.cohort.joined'),('academy.original_rights.attested'),
 ('academy.version.published'),('academy.offer.updated'),('academy.offer.updated'),
 ('academy.offer.updated'),('academy.offer.updated'),('academy.enrollment.created'),
 ('academy.lesson.completed'),('academy.learning.completed'),('academy.assessment.submitted'),
 ('academy.assessment.evaluated')
), numbered AS (SELECT event_type,row_number() OVER () AS n FROM kinds)
SELECT md5('ci-receipt-upgrade:'||n)::uuid AS event_id,
       'ci-receipt-upgrade:'||n AS idempotency_key,event_type,
       'ci-receipt-upgrade/'||n AS aggregate_ref,
       md5('payload:'||n)||md5('payload:'||n) AS payload_digest,
       '2026-01-01T00:00:00Z'::timestamptz AS consumed_at
FROM numbered;

INSERT INTO outbox_events(event_id,idempotency_key,event_type,schema_version,aggregate_ref,aggregate_version,
 correlation_id,occurred_at,produced_at,producer,payload,delivery_status,attempts,delivered_at)
SELECT event_id,idempotency_key,event_type,'1',aggregate_ref,1,event_id::text,consumed_at,consumed_at,
 'ci-isolated-fixture',jsonb_build_object('synthetic',true),'DELIVERED',1,consumed_at
FROM ci_gateway_receipt_upgrade_expected;
INSERT INTO event_gateway_receipts(event_id,idempotency_key,event_type,aggregate_ref,payload_digest,consumed_at)
SELECT event_id,idempotency_key,event_type,aggregate_ref,payload_digest,consumed_at
FROM ci_gateway_receipt_upgrade_expected;
