package runtimepostgres

// The operator sees immutable intent receipts and current evidence separately.
// Creation-time learning proof uses xmin and must never be replayed as a
// historical read predicate. Current learning visibility is the same owner and
// preference authority as AcademyLearningNotices. No new delivery or retry owner.
const platformAdminNotificationPageSQL = `WITH scoped AS (
 SELECT i.*,
 CASE WHEN i.academy_learning_enrollment_id IS NOT NULL THEN 'ACADEMY_LEARNING'
 WHEN i.academy_order_id IS NOT NULL THEN 'ACADEMY_ORDER'
 WHEN i.store_lifecycle_event_id IS NOT NULL THEN 'STORE'
 WHEN i.live_event_id IS NOT NULL THEN 'LIVE_EVENT'
 WHEN i.finance_evidence_id IS NOT NULL THEN 'FINANCE'
 WHEN i.refund_request_id IS NOT NULL THEN 'BOOKING_REFUND'
 WHEN i.waitlist_id IS NOT NULL THEN 'WAITLIST' ELSE 'BOOKING' END AS notice_scope,
 COALESCE(i.academy_learning_enrollment_id,i.academy_order_id,i.store_lifecycle_event_id,i.live_event_id,i.finance_evidence_id,i.refund_request_id,i.waitlist_id,i.booking_id) AS resource_id,
 COALESCE(i.academy_learning_lesson_id,i.academy_learning_attempt_id,i.academy_learning_certificate_id,i.academy_refund_request_id,i.live_event_refund_request_id,i.live_event_reminder_id,i.live_event_registration_id) AS related_id
 FROM notification_intents i WHERE i.purpose IN (
 'FINANCE_SETTLEMENT_CONFIRMED_SPECIALIST','FINANCE_PAYOUT_CONFIRMED_SPECIALIST','FINANCE_PAYOUT_REVIEW_SPECIALIST',
 'BOOKING_CONFIRMED','BOOKING_CANCELLED','BOOKING_CANCELLED_SPECIALIST','BOOKING_RESCHEDULED','BOOKING_RESCHEDULED_SPECIALIST','BOOKING_REFUND_CONFIRMED','WAITLIST_AVAILABLE',
 'STORE_SUBSCRIPTION_GRACE','STORE_SUBSCRIPTION_HOLD','STORE_SUBSCRIPTION_EXPIRED','STORE_SUBSCRIPTION_REVOKED',
 'LIVE_EVENT_REGISTERED','LIVE_EVENT_REMINDER','LIVE_EVENT_CANCELLED','LIVE_EVENT_REFUND_REQUESTED','LIVE_EVENT_REFUND_CONFIRMED',
 'ACADEMY_ORDER_CREATED','ACADEMY_PAYMENT_CONFIRMED','ACADEMY_ACCESS_GRANTED','ACADEMY_REFUND_CONFIRMED',
 'ACADEMY_LEARNER_ENROLLED','ACADEMY_LESSON_COMPLETED','ACADEMY_LEARNING_COMPLETED','ACADEMY_ASSESSMENT_REVIEWED','ACADEMY_CERTIFICATE_ISSUED','ACADEMY_CERTIFICATE_REVOKED')
), page AS MATERIALIZED (
 SELECT * FROM scoped i WHERE ($1='' OR i.id>NULLIF($1,'')::uuid)
 AND ($2='' OR CASE $2 WHEN 'id' THEN lower(i.id::text) WHEN 'resource_id' THEN lower(i.resource_id::text)
 WHEN 'related_id' THEN lower(i.related_id::text) WHEN 'booking_id' THEN lower(i.booking_id::text)
 WHEN 'order_id' THEN lower(i.academy_order_id::text) WHEN 'scope' THEN lower(i.notice_scope) END=lower($3))
 ORDER BY i.id LIMIT 51
), visible AS (
 SELECT i.id,jsonb_build_object('id',i.id,'scope',i.notice_scope,'action',i.purpose,
 'booking_id',i.booking_id,'order_id',i.academy_order_id,'resource_id',i.resource_id,'related_id',i.related_id,
 'resource_ref',(CASE i.notice_scope WHEN 'ACADEMY_LEARNING' THEN 'academy-enrollment' WHEN 'ACADEMY_ORDER' THEN 'academy-order'
 WHEN 'STORE' THEN 'store-lifecycle' WHEN 'LIVE_EVENT' THEN 'live-event' WHEN 'FINANCE' THEN 'finance-evidence'
 WHEN 'BOOKING_REFUND' THEN 'refund' WHEN 'WAITLIST' THEN 'waitlist' ELSE 'booking' END)||':'||i.resource_id::text,
 'created_at',i.created_at,
 'status',CASE WHEN i.notice_scope IN ('ACADEMY_LEARNING','ACADEMY_ORDER','STORE','LIVE_EVENT','FINANCE','BOOKING_REFUND') THEN
 CASE WHEN i.channel_preferences IS DISTINCT FROM '{"PUSH":false,"EMAIL":false,"SMS":false}'::jsonb
 OR EXISTS(SELECT 1 FROM notification_deliveries d WHERE d.intent_id=i.id) THEN 'DELIVERY_EVIDENCE_CONFLICT'
 WHEN apgic_account_restricted(i.recipient_identity_id) OR EXISTS(SELECT 1 FROM delete_account_requests d WHERE d.identity_id=i.recipient_identity_id AND d.state<>'REQUESTED') THEN 'SUPPRESSED_ACCOUNT'
 WHEN i.notice_scope='ACADEMY_LEARNING' THEN
 CASE WHEN NOT EXISTS(SELECT 1 FROM academy_enrollments e WHERE e.id=i.academy_learning_enrollment_id AND e.identity_id=i.recipient_identity_id) THEN 'SUPPRESSED_STALE'
 WHEN NOT EXISTS(SELECT 1 FROM academy_notification_preferences p WHERE p.identity_id=i.recipient_identity_id AND apgic_academy_learning_notice_preference(p,i.purpose)) THEN 'SUPPRESSED_PREFERENCE'
 ELSE 'TRANSPORT_NOT_CONFIGURED' END
 WHEN CASE i.notice_scope
 WHEN 'ACADEMY_ORDER' THEN EXISTS(SELECT 1 FROM apgic_academy_order_notice_basis(i.academy_order_id,i.academy_refund_request_id,i.purpose) b WHERE b.recipient_identity_id=i.recipient_identity_id)
 WHEN 'STORE' THEN EXISTS(SELECT 1 FROM apgic_store_subscription_notice_basis(i.store_lifecycle_event_id) b WHERE b.recipient_identity_id=i.recipient_identity_id AND b.purpose=i.purpose)
 WHEN 'LIVE_EVENT' THEN EXISTS(SELECT 1 FROM apgic_live_event_notice_basis(i.live_event_id,i.live_event_registration_id,i.live_event_registration_at,i.live_event_reminder_id,i.live_event_refund_request_id,i.purpose) b WHERE b.recipient_identity_id=i.recipient_identity_id)
 WHEN 'FINANCE' THEN EXISTS(SELECT 1 FROM apgic_specialist_finance_notice_basis(i.finance_evidence_id,i.purpose) b WHERE b.recipient_identity_id=i.recipient_identity_id AND b.booking_id=i.booking_id)
 WHEN 'BOOKING_REFUND' THEN EXISTS(SELECT 1 FROM apgic_live_refund_notice_basis(i.refund_request_id) b WHERE b.recipient_identity_id=i.recipient_identity_id AND b.booking_id=i.booking_id)
 ELSE false END THEN 'TRANSPORT_NOT_CONFIGURED' ELSE 'SUPPRESSED_STALE' END
 WHEN EXISTS(SELECT 1 FROM notification_deliveries d WHERE d.intent_id=i.id AND d.state='DELIVERED') THEN 'DELIVERED'
 WHEN EXISTS(SELECT 1 FROM notification_deliveries d WHERE d.intent_id=i.id) THEN 'DELIVERY_RECORDED' ELSE 'INTENT_CREATED' END) AS item
 FROM (SELECT * FROM page ORDER BY id LIMIT 50) i
)
SELECT jsonb_build_object('items',COALESCE((SELECT jsonb_agg(item ORDER BY id) FROM visible),'[]'::jsonb),
 'next_cursor',CASE WHEN (SELECT count(*) FROM page)>50 THEN (SELECT id::text FROM visible ORDER BY id DESC LIMIT 1) ELSE '' END)`

func validAdminNotificationFilter(field, value string) bool {
	switch field {
	case "":
		return value == ""
	case "id", "resource_id", "related_id", "booking_id", "order_id":
		return financeUUIDPattern.MatchString(value)
	case "scope":
		switch value {
		case "ACADEMY_LEARNING", "ACADEMY_ORDER", "STORE", "LIVE_EVENT", "FINANCE", "BOOKING_REFUND", "WAITLIST", "BOOKING":
			return true
		}
	}
	return false
}
