-- Finance R4 events share the durable receipt gateway. Receipt means local
-- transport acknowledgement only: it is not settlement or payout evidence.
-- Preserve every previously accepted booking and Academy kind.
ALTER TABLE event_gateway_receipts
  DROP CONSTRAINT event_gateway_receipts_event_type_check;

ALTER TABLE event_gateway_receipts
  ADD CONSTRAINT event_gateway_receipts_event_type_check CHECK (
    event_type = 'booking.ledger_committed'
    OR event_type IN (
      'academy.course.created',
      'academy.version.drafted',
      'academy.module.added',
      'academy.lesson.added',
      'academy.media.assigned',
      'academy.cohort.created',
      'academy.cohort.joined',
      'academy.original_rights.attested',
      'academy.version.published',
      'academy.offer.updated',
      'academy.enrollment.created',
      'academy.lesson.completed',
      'academy.learning.completed',
      'academy.assessment.submitted',
      'academy.assessment.evaluated',
      'finance.settlement_instruction.requested',
      'finance.payout_instruction.requested',
      'finance.dispute_effect.recorded',
      'finance.reconciliation_discrepancy.opened',
      'finance.reconciliation_discrepancy.resolved'
    )
  );
