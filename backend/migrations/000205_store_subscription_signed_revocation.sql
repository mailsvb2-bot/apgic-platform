-- Nonfinancial revocation reuses the existing subscription lifecycle and
-- notification owners. It never requests cancellation, refund or payment.
-- Preserve every existing booking/live/academy notification scope.
ALTER TABLE notification_intents DROP CONSTRAINT notification_resource_scope;
ALTER TABLE notification_intents ADD CONSTRAINT notification_resource_scope CHECK (
 (academy_learning_enrollment_id IS NULL AND academy_learning_lesson_id IS NULL AND academy_learning_attempt_id IS NULL AND academy_learning_certificate_id IS NULL
 AND purpose NOT IN ('ACADEMY_LEARNER_ENROLLED','ACADEMY_LESSON_COMPLETED','ACADEMY_LEARNING_COMPLETED','ACADEMY_ASSESSMENT_REVIEWED','ACADEMY_CERTIFICATE_ISSUED','ACADEMY_CERTIFICATE_REVOKED')
 AND ((academy_order_id IS NULL AND academy_refund_request_id IS NULL
  AND purpose NOT IN ('ACADEMY_ORDER_CREATED','ACADEMY_PAYMENT_CONFIRMED','ACADEMY_ACCESS_GRANTED','ACADEMY_REFUND_CONFIRMED')
  AND ( (live_event_id IS NULL AND live_event_registration_id IS NULL AND live_event_registration_at IS NULL AND live_event_reminder_id IS NULL AND live_event_refund_request_id IS NULL
  AND purpose NOT IN ('LIVE_EVENT_REGISTERED','LIVE_EVENT_REMINDER','LIVE_EVENT_CANCELLED','LIVE_EVENT_REFUND_REQUESTED','LIVE_EVENT_REFUND_CONFIRMED')
  AND ((booking_id IS NOT NULL AND waitlist_id IS NULL AND waitlist_notice_at IS NULL AND store_lifecycle_event_id IS NULL AND purpose NOT IN ('WAITLIST_AVAILABLE','STORE_SUBSCRIPTION_GRACE','STORE_SUBSCRIPTION_HOLD','STORE_SUBSCRIPTION_EXPIRED','STORE_SUBSCRIPTION_REVOKED'))
  OR (booking_id IS NULL AND waitlist_id IS NOT NULL AND waitlist_notice_at IS NOT NULL AND store_lifecycle_event_id IS NULL AND purpose='WAITLIST_AVAILABLE')
  OR (booking_id IS NULL AND waitlist_id IS NULL AND waitlist_notice_at IS NULL AND store_lifecycle_event_id IS NOT NULL AND purpose IN ('STORE_SUBSCRIPTION_GRACE','STORE_SUBSCRIPTION_HOLD','STORE_SUBSCRIPTION_EXPIRED','STORE_SUBSCRIPTION_REVOKED'))))
 OR (live_event_id IS NOT NULL AND booking_id IS NULL AND waitlist_id IS NULL AND waitlist_notice_at IS NULL AND store_lifecycle_event_id IS NULL AND refund_request_id IS NULL
  AND ((purpose IN ('LIVE_EVENT_REGISTERED','LIVE_EVENT_CANCELLED') AND live_event_registration_id IS NOT NULL AND live_event_registration_at IS NOT NULL AND live_event_reminder_id IS NULL AND live_event_refund_request_id IS NULL)
    OR (purpose='LIVE_EVENT_REMINDER' AND live_event_registration_id IS NOT NULL AND live_event_registration_at IS NOT NULL AND live_event_reminder_id IS NOT NULL AND live_event_refund_request_id IS NULL)
    OR (purpose IN ('LIVE_EVENT_REFUND_REQUESTED','LIVE_EVENT_REFUND_CONFIRMED') AND live_event_registration_id IS NULL AND live_event_registration_at IS NULL AND live_event_reminder_id IS NULL AND live_event_refund_request_id IS NOT NULL)))))
 OR (academy_order_id IS NOT NULL AND booking_id IS NULL AND refund_request_id IS NULL
  AND waitlist_id IS NULL AND waitlist_notice_at IS NULL AND store_lifecycle_event_id IS NULL
  AND live_event_id IS NULL AND live_event_registration_id IS NULL AND live_event_registration_at IS NULL
  AND live_event_reminder_id IS NULL AND live_event_refund_request_id IS NULL
  AND ((purpose IN ('ACADEMY_ORDER_CREATED','ACADEMY_PAYMENT_CONFIRMED','ACADEMY_ACCESS_GRANTED') AND academy_refund_request_id IS NULL)
    OR (purpose='ACADEMY_REFUND_CONFIRMED' AND academy_refund_request_id IS NOT NULL)))))
 OR (academy_learning_enrollment_id IS NOT NULL AND academy_order_id IS NULL AND academy_refund_request_id IS NULL
 AND booking_id IS NULL AND refund_request_id IS NULL AND waitlist_id IS NULL AND waitlist_notice_at IS NULL AND store_lifecycle_event_id IS NULL
 AND live_event_id IS NULL AND live_event_registration_id IS NULL AND live_event_registration_at IS NULL AND live_event_reminder_id IS NULL AND live_event_refund_request_id IS NULL
 AND ((purpose IN ('ACADEMY_LEARNER_ENROLLED','ACADEMY_LEARNING_COMPLETED') AND academy_learning_lesson_id IS NULL AND academy_learning_attempt_id IS NULL AND academy_learning_certificate_id IS NULL)
 OR (purpose='ACADEMY_LESSON_COMPLETED' AND academy_learning_lesson_id IS NOT NULL AND academy_learning_attempt_id IS NULL AND academy_learning_certificate_id IS NULL)
 OR (purpose='ACADEMY_ASSESSMENT_REVIEWED' AND academy_learning_lesson_id IS NULL AND academy_learning_attempt_id IS NOT NULL AND academy_learning_certificate_id IS NULL)
 OR (purpose IN ('ACADEMY_CERTIFICATE_ISSUED','ACADEMY_CERTIFICATE_REVOKED') AND academy_learning_lesson_id IS NULL AND academy_learning_attempt_id IS NULL AND academy_learning_certificate_id IS NOT NULL))));

CREATE OR REPLACE FUNCTION apgic_store_subscription_notice_basis(p_event uuid)
RETURNS TABLE(recipient_identity_id uuid, purpose text) LANGUAGE sql STABLE AS $$
 SELECT e.identity_id,CASE e.event_type WHEN 'GRACE_STARTED' THEN 'STORE_SUBSCRIPTION_GRACE' WHEN 'HOLD_STARTED' THEN 'STORE_SUBSCRIPTION_HOLD' WHEN 'REVOCATION' THEN 'STORE_SUBSCRIPTION_REVOKED' ELSE 'STORE_SUBSCRIPTION_EXPIRED' END
 FROM store_subscription_lifecycle_events e
 JOIN store_entitlements t ON t.id=e.entitlement_id AND t.identity_id=e.identity_id AND t.kind='SUBSCRIPTION'
 JOIN store_transaction_verifications v ON v.id=t.verification_id AND v.identity_id=t.identity_id AND v.provider_instance_id=e.provider_instance_id
 JOIN store_lifecycle_effects f ON f.lifecycle_event_id=e.id AND f.applied_at=e.occurred_at AND f.ledger_effect='NONE' AND f.ledger_entry_id IS NULL
 JOIN store_subscription_projections p ON p.last_event_id=e.id AND p.entitlement_id=e.entitlement_id AND p.identity_id=e.identity_id
  AND p.provider_instance_id=e.provider_instance_id AND p.subscription_ref=e.subscription_ref AND p.last_provider_sequence=e.provider_sequence
 JOIN connector_delivery_receipts r ON r.connector_instance_id=e.provider_instance_id AND r.external_event_id=e.provider_event_id
   AND r.stream_id='store-subscription/'||t.id::text AND r.state IN ('READY','APPLIED')
   AND r.payload->>'entitlement_id'=t.id::text AND r.payload->>'original_transaction_id'=v.external_transaction_id
   AND r.payload->>'external_transaction_id'=e.external_transaction_id AND r.payload->>'subscription_ref'=e.subscription_ref
   AND r.payload->>'provider_sequence'=e.provider_sequence::text AND r.payload->>'event_type'=e.event_type
   AND r.payload->>'provider_evidence_ref'=e.provider_evidence_ref
   AND (r.payload->>'occurred_at')::timestamptz=e.occurred_at
 WHERE e.id=p_event AND e.event_type IN ('GRACE_STARTED','HOLD_STARTED','EXPIRED','REVOCATION')
   AND e.amount_minor IS NULL AND e.currency IS NULL AND e.ledger_entry_id IS NULL
   AND f.entitlement_effect=CASE e.event_type WHEN 'EXPIRED' THEN 'EXPIRE' WHEN 'REVOCATION' THEN 'REVOKE' ELSE 'KEEP' END
   AND apgic_store_subscription_access_status(t.id)=CASE e.event_type WHEN 'GRACE_STARTED' THEN 'GRACE' WHEN 'HOLD_STARTED' THEN 'HOLD' WHEN 'REVOCATION' THEN 'REVOKED' ELSE 'EXPIRED' END
   AND NOT apgic_account_restricted(e.identity_id)
   AND NOT EXISTS(SELECT 1 FROM delete_account_requests d WHERE d.identity_id=e.identity_id AND d.state<>'REQUESTED');
$$;
