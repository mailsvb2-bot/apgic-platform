package runtimepostgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/specialist"
)

// PlatformAdminRecords exposes only operational metadata, not contact details,
// documents, messages, clinical content, payment identifiers or credentials.
func (c *Checker) PlatformAdminRecords(ctx context.Context, actor, kind, after string) (json.RawMessage, error) {
	return c.PlatformAdminFilteredRecords(ctx, actor, kind, after, "", "")
}

// PlatformAdminFilteredRecords applies exact relationship filters before pagination.
func (c *Checker) PlatformAdminFilteredRecords(ctx context.Context, actor, kind, after, field, value string) (json.RawMessage, error) {
	if kind == "notifications" {
		if !validAdminNotificationFilter(field, value) {
			return nil, specialist.ErrOfferNotAuthorized
		}
	} else if field != "" || value != "" {
		switch field {
		case "id", "specialist_identity_id", "client_identity_id", "slot_id", "booking_id", "organization_id", "order_id", "payment_attempt_id", "identity_id", "direction_id":
		default:
			return nil, specialist.ErrOfferNotAuthorized
		}
		if !financeUUIDPattern.MatchString(value) {
			return nil, specialist.ErrOfferNotAuthorized
		}
	}
	var query string
	switch kind {
	case "users":
		query = `SELECT i.id, jsonb_build_object('id',i.id,'created_at',i.created_at,
			'registration_state',CASE WHEN e.identity_id IS NULL THEN 'LEGACY' ELSE 'VERIFIED_EMAIL' END,
			'verified_at',e.verified_at,'email_hint',CASE WHEN e.identity_id IS NULL THEN NULL ELSE left(e.email,1)||'***@'||split_part(e.email,'@',2) END,
			'active_sessions',(SELECT count(*) FROM account_paired_sessions s WHERE s.identity_id=i.id AND s.revoked_at IS NULL AND s.expires_at>now()),
			'status',CASE WHEN apgic_account_restricted(i.id) THEN 'RESTRICTED' ELSE 'ACTIVE' END,'roles',COALESCE((SELECT jsonb_agg(r.role_code ORDER BY r.role_code)
			FROM identity_roles r WHERE r.identity_id=i.id),'[]'::jsonb)) AS item
			FROM identities i LEFT JOIN account_email_credentials e ON e.identity_id=i.id WHERE NOT EXISTS(SELECT 1 FROM delete_account_requests d WHERE d.identity_id=i.id AND d.state<>'REQUESTED')`
	case "specialists":
		query = `SELECT p.id, jsonb_build_object('id',p.id,'name',p.display_name,
			'status',p.review_state,'profession',p.profession_code,'specialist_identity_id',p.identity_id) AS item
			FROM specialist_profiles p WHERE NOT EXISTS(SELECT 1 FROM delete_account_requests d WHERE d.identity_id=p.identity_id AND d.state<>'REQUESTED')`
	case "organizations":
		query = `SELECT id, jsonb_build_object('id',id,'name',name,'status',status,'created_at',created_at) AS item
			FROM organizations`
	case "organization_members":
		query = `SELECT md5(m.organization_id::text||':'||m.identity_id::text)::uuid AS id,
			jsonb_build_object('id',md5(m.organization_id::text||':'||m.identity_id::text)::uuid,
			'organization_id',m.organization_id,'organization_name',o.name,'identity_id',m.identity_id,
			'status',m.status,'action',CASE WHEN EXISTS(SELECT 1 FROM organization_ownerships w
			WHERE w.organization_id=m.organization_id AND w.identity_id=m.identity_id AND w.status='ACTIVE') THEN 'OWNER' ELSE 'MEMBER' END,
			'created_at',m.created_at) AS item
			FROM organization_memberships m JOIN organizations o ON o.id=m.organization_id
			WHERE NOT EXISTS(SELECT 1 FROM delete_account_requests d WHERE d.identity_id=m.identity_id AND d.state<>'REQUESTED')`
	case "organization_products":
		query = `SELECT p.id,jsonb_build_object('id',p.id,'name',p.name,'status',p.status,
			'organization_id',p.owner_id,'organization_name',o.name,'direction_id',p.organization_direction_id,
			'created_at',p.created_at) AS item FROM products p JOIN organizations o ON o.id=p.owner_id
			WHERE p.owner_type='ORGANIZATION'`
	case "directions":
		query = `SELECT d.id, jsonb_build_object('id',d.id,'name',d.name,'status',d.status,
			'organization_id',o.id,'organization_name',o.name) AS item
			FROM organization_directions d JOIN organizations o ON o.id=d.organization_id`
	case "slots":
		query = `SELECT s.id, jsonb_build_object('id',s.id,'specialist_identity_id',s.specialist_identity_id,'starts_at',s.starts_at,'ends_at',s.ends_at,
			'status',CASE WHEN EXISTS(SELECT 1 FROM bookings b WHERE b.slot_id=s.id  ) THEN 'BOOKED'
			WHEN EXISTS(SELECT 1 FROM booking_holds h WHERE h.slot_id=s.id) THEN 'HELD'
			WHEN s.starts_at<=now()+interval '15 minutes' THEN 'TOO_LATE' ELSE 'UNBOOKED' END) AS item
			FROM booking_slots s WHERE s.tenant_scope='specialist/live' AND s.starts_at>now() AND NOT EXISTS(SELECT 1 FROM delete_account_requests d WHERE d.identity_id=s.specialist_identity_id AND d.state<>'REQUESTED')`
	case "bookings":
		query = `SELECT b.id, jsonb_build_object('id',b.id,'status',b.state,'starts_at',b.starts_at,'ends_at',b.ends_at,
			'slot_id',b.slot_id,'client_identity_id',b.client_identity_id,'specialist_identity_id',source.specialist_identity_id,
			'cancellation_blocker',CASE
			WHEN source.tenant_scope<>'specialist/live' OR b.starts_at<=clock_timestamp() THEN 'NOT_FUTURE_LIVE_BOOKING'
			WHEN NOT apgic_reschedule_media_idle(b.id) THEN 'CONSULTATION_ACTIVE'
			WHEN NOT apgic_reschedule_calendar_ready(b.id) THEN 'CALENDAR_UNSETTLED'
			WHEN b.state IN ('HELD','PENDING_PAYMENT') AND EXISTS(SELECT 1 FROM orders o WHERE o.booking_id=b.id) THEN 'PAYMENT_REVIEW'
			WHEN b.state='CONFIRMED' AND b.id NOT IN (SELECT b.id ` + undeliveredBankRefundCandidatesSQL + ` GROUP BY b.id HAVING count(*)=1) THEN 'REFUND_UNAVAILABLE'
			ELSE '' END,'can_cancel',source.tenant_scope='specialist/live' AND b.starts_at>clock_timestamp()
			AND apgic_reschedule_media_idle(b.id) AND apgic_reschedule_calendar_ready(b.id) AND (CASE WHEN b.state IN ('HELD','PENDING_PAYMENT')
			THEN NOT EXISTS(SELECT 1 FROM orders o WHERE o.booking_id=b.id)
			WHEN b.state='CONFIRMED' THEN b.id IN (SELECT b.id ` + undeliveredBankRefundCandidatesSQL + ` GROUP BY b.id HAVING count(*)=1)
			ELSE false END),'transfer_candidates',CASE WHEN b.state='CONFIRMED' AND b.starts_at>now()+interval '15 minutes' AND source.tenant_scope='specialist/live'
			AND NOT apgic_account_restricted(b.client_identity_id)
			AND NOT EXISTS(SELECT 1 FROM delete_account_requests d WHERE d.identity_id IN (b.client_identity_id,source.specialist_identity_id) AND d.state<>'REQUESTED')
			AND apgic_live_offer_valid(source.specialist_offer_id)
			AND NOT EXISTS(SELECT 1 FROM instant_booking_links WHERE booking_id=b.id)
			AND apgic_reschedule_media_idle(b.id)
			AND apgic_reschedule_calendar_ready(b.id)
			AND NOT EXISTS(SELECT 1 FROM refund_requests WHERE booking_id=b.id)
			AND EXISTS(SELECT 1 FROM orders o JOIN payment_attempts a ON a.order_id=o.id JOIN payment_effects e ON e.attempt_id=a.id AND e.effect_kind='CAPTURED' WHERE o.booking_id=b.id AND apgic_live_consultation_payment_authorized(b.id,'ledger/'||e.ledger_entry_id::text,now())) THEN COALESCE((SELECT jsonb_agg(candidate.item ORDER BY candidate.starts_at) FROM (
				SELECT target.starts_at,jsonb_build_object('id',target.id,'starts_at',target.starts_at,'ends_at',target.ends_at) AS item
				FROM booking_slots target WHERE target.id<>source.id AND target.tenant_scope=source.tenant_scope
				AND target.specialist_identity_id=source.specialist_identity_id AND target.specialist_offer_id=source.specialist_offer_id
				AND target.exclusive AND target.starts_at>now()+interval '15 minutes'
				AND apgic_schedule_allows(target.specialist_identity_id,target.starts_at,target.ends_at,target.id)
				AND target.ends_at-target.starts_at=b.ends_at-b.starts_at
				AND apgic_reschedule_entitlements_valid(b.id,clock_timestamp())
				AND NOT EXISTS(SELECT 1 FROM bookings occupied WHERE occupied.slot_id=target.id AND occupied.state IN ('HELD','PENDING_PAYMENT','CONFIRMED'))
				AND NOT EXISTS(SELECT 1 FROM booking_holds h WHERE h.slot_id=target.id AND h.state='ACTIVE' AND h.expires_at>now())
				AND NOT EXISTS(SELECT 1 FROM bookings other WHERE other.client_identity_id=b.client_identity_id AND other.id<>b.id
				AND other.state IN ('HELD','PENDING_PAYMENT','CONFIRMED') AND other.starts_at<target.ends_at AND other.ends_at>target.starts_at)
				ORDER BY target.starts_at,target.id LIMIT 10
			) candidate),'[]'::jsonb) ELSE '[]'::jsonb END) AS item
			FROM bookings b JOIN booking_slots source ON source.id=b.slot_id`
	case "waitlist":
		query = `SELECT w.id,jsonb_build_object('id',w.id,'action',w.mode,'client_identity_id',w.identity_id,
			'booking_id',w.booking_id,'specialist_identity_id',p.identity_id,'created_at',w.created_at,
			'ends_at',w.before_at,'availability_checked_at',w.availability_checked_at,'availability_notified_at',w.availability_notified_at,'status',CASE WHEN EXISTS(SELECT 1 FROM booking_reschedules r WHERE r.id=w.id) THEN 'RESCHEDULED'
			WHEN EXISTS(SELECT 1 FROM booking_holds h LEFT JOIN bookings b ON b.hold_id=h.id WHERE h.waitlist_id=w.id
			 AND (b.state='CONFIRMED' OR (h.expires_at>clock_timestamp() AND (h.state='ACTIVE' OR b.state='PENDING_PAYMENT')))) THEN 'RESERVED'
			WHEN w.before_at<=clock_timestamp() THEN 'EXPIRED' ELSE 'WAITING' END) AS item
			FROM client_waitlist w LEFT JOIN specialist_profiles p ON p.id=w.specialist_id
			WHERE NOT EXISTS(SELECT 1 FROM delete_account_requests d WHERE d.identity_id=w.identity_id AND d.state<>'REQUESTED')`
	case "consultations":
		query = `SELECT c.id, jsonb_build_object('id',c.id,'status',c.state,'created_at',c.created_at,'updated_at',c.updated_at,
			'booking_id',c.booking_id,'client_identity_id',b.client_identity_id,'specialist_identity_id',s.specialist_identity_id) AS item
			FROM consultation_sessions c JOIN bookings b ON b.id=c.booking_id JOIN booking_slots s ON s.id=b.slot_id`
	case "payments":
		query = `SELECT p.id, jsonb_build_object('id',p.id,'status',p.state,'amount_minor',p.amount_minor,'currency',p.currency,
			'created_at',p.created_at,'updated_at',p.updated_at,'order_id',p.order_id,'booking_id',o.booking_id,
 'bank_capture_readback',EXISTS(SELECT 1 FROM payment_routing_decisions r JOIN payment_provider_config_versions c ON c.id=r.provider_config_id JOIN connector_instances ci ON ci.id=c.provider_instance_id WHERE r.id=p.routing_decision_id AND p.currency='RUB' AND ci.provider_kind='TBANK' AND ci.capability_class='PAYMENT_PROVIDER' AND r.selected_rail_code='APGIC_PAYMENT_PROVIDER' AND r.selected_method_code='BANK_CARD'),
			'client_identity_id',b.client_identity_id,'specialist_identity_id',s.specialist_identity_id) AS item
			FROM payment_attempts p LEFT JOIN orders o ON o.id=p.order_id
			LEFT JOIN bookings b ON b.id=o.booking_id LEFT JOIN booking_slots s ON s.id=b.slot_id`
	case "store_subscriptions":
		query = `SELECT e.id,jsonb_build_object('id',e.id,'status',apgic_store_subscription_access_status(e.id),'action',r.selected_method_code,'created_at',v.verified_at) AS item
  FROM store_entitlements e JOIN store_transaction_verifications v ON v.id=e.verification_id AND v.identity_id=e.identity_id AND v.product_ref=e.product_ref AND v.entitlement_kind=e.kind
  JOIN payment_attempts pa ON pa.id=v.payment_attempt_id JOIN payment_routing_decisions r ON r.id=pa.routing_decision_id
  WHERE e.kind='SUBSCRIPTION' AND r.selected_rail_code='STORE_BILLING' AND r.selected_method_code IN ('APPLE_IAP','GOOGLE_PLAY_BILLING')`
	case "refunds":
		query = `SELECT r.id, jsonb_build_object('id',r.id,'status',r.state,'amount_minor',r.amount_minor,'currency',r.currency,
			'created_at',r.created_at,'updated_at',r.updated_at,'order_id',r.order_id,'booking_id',r.booking_id,
			'payment_attempt_id',r.original_payment_attempt_id,'live_event_refund',r.policy_version IN ('live-event-late-capture-v1','live-event-organizer-cancellation-v1'),'client_identity_id',b.client_identity_id,
			'specialist_identity_id',s.specialist_identity_id) AS item FROM refund_requests r
			LEFT JOIN bookings b ON b.id=r.booking_id LEFT JOIN booking_slots s ON s.id=b.slot_id`
	case "outbox":
		query = `SELECT e.event_id AS id,jsonb_build_object('id',e.event_id,'status',e.delivery_status,
			'action',e.event_type,'attempts',e.attempts,'created_at',e.produced_at,
			'retry_queued',e.operator_retry_requested_at IS NOT NULL,
			'can_retry',e.delivery_status='PENDING' AND e.attempts>0 AND e.operator_retry_requested_at IS NULL
			AND NOT EXISTS(SELECT 1 FROM outbox_events earlier WHERE earlier.aggregate_ref=e.aggregate_ref
			AND earlier.delivery_status='PENDING' AND (earlier.aggregate_version,earlier.produced_at,earlier.event_id)<(e.aggregate_version,e.produced_at,e.event_id))) AS item
			FROM outbox_events e WHERE e.delivery_status='PENDING'`
	case "connectors":
		query = `SELECT id,jsonb_build_object('id',id,'name',provider_kind,'status',status,'action',capability_class,'created_at',created_at) AS item
			FROM connector_instances`
	case "notification_deliveries":
		query = `SELECT d.id,jsonb_build_object('id',d.id,'status',d.state,'action',d.channel,
			'booking_id',i.booking_id,'created_at',d.created_at,'updated_at',d.updated_at) AS item
			FROM notification_deliveries d JOIN notification_intents i ON i.id=d.intent_id
			WHERE d.state IN ('PENDING','SENT','FAILED_RETRYABLE')`
	case "calendar":
		query = `SELECT j.id, jsonb_build_object('id',j.id,'status',j.state,'booking_id',j.booking_id,'resource_ref','booking:'||j.booking_id::text,
			'action','CALENDAR_VERSION_'||j.booking_version::text,'created_at',j.created_at,'updated_at',j.updated_at,
			'retry_queued',j.operator_retry_requested_at IS NOT NULL,'can_retry',j.state='FAILED_RETRYABLE' AND j.operator_retry_requested_at IS NULL
			AND (j.idempotency_key LIKE 'calendar-reschedule:%' OR j.idempotency_key LIKE 'calendar-cancel:%')
			AND EXISTS(SELECT 1 FROM connector_instances ci WHERE ci.id=j.provider_instance_id AND ci.status='ACTIVE')
			AND NOT EXISTS(SELECT 1 FROM calendar_sync_jobs newer WHERE newer.booking_id=j.booking_id AND newer.provider_instance_id=j.provider_instance_id AND newer.target_ref=j.target_ref AND newer.booking_version>j.booking_version)) AS item
			FROM calendar_sync_jobs j`
	case "notifications":
		// Exact scoped pagination occurs before any current-evidence predicates.
		query = platformAdminNotificationPageSQL
	case "audit":
		query = `SELECT id, jsonb_build_object('id',id,'status',COALESCE(new_state->>'decision','RECORDED'),'action',action,'resource_ref',resource_ref,'created_at',occurred_at) AS item
			FROM audit_records WHERE action LIKE 'platform.admin.%' OR action='client.booking.reschedule' OR (action='BOOKING_WITHDRAWAL' AND policy_version IN ('platform-admin-undelivered-v1','client-unfunded-withdrawal-v1'))`
	case "deletions":
		query = `SELECT id, jsonb_build_object('id',id,'status',state,'created_at',created_at,'updated_at',updated_at) AS item FROM delete_account_requests WHERE state NOT IN ('COMPLETED','PARTIALLY_RETAINED_WITH_REASON')`
	default:
		return nil, specialist.ErrOfferNotAuthorized
	}
	if after != "" && !financeUUIDPattern.MatchString(after) {
		return nil, errors.New("invalid admin cursor")
	}
	ctx, cancel := context.WithTimeout(ctx, specialistWriteTimeout)
	defer cancel()
	tx, err := c.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	resource := kind
	if kind == "notifications" && field != "" {
		resource += "/" + field + "/" + value
	}
	if err = authorizePlatformAdminRead(ctx, tx, actor, resource); err != nil {
		return nil, err
	}
	// The SQL fragment is selected exclusively by the fixed switch above.
	var result []byte
	if kind == "notifications" {
		if _, err = tx.ExecContext(ctx, "SET LOCAL jit = off"); err != nil {
			return nil, err
		}
		err = tx.QueryRowContext(ctx, query, after, field, value).Scan(&result)
	} else {
		err = tx.QueryRowContext(ctx, `WITH records AS (`+query+`),
		page AS (SELECT id,item FROM records WHERE ($1='' OR id>NULLIF($1,'')::uuid)
		AND ($2='' OR lower(item->>$2)=lower($3)) ORDER BY id LIMIT 51),
		visible AS (SELECT id,item FROM page ORDER BY id LIMIT 50)
		SELECT jsonb_build_object('items',COALESCE((SELECT jsonb_agg(item ORDER BY id) FROM visible),'[]'::jsonb),
			'next_cursor',CASE WHEN (SELECT count(*) FROM page)>50 THEN (SELECT id::text FROM visible ORDER BY id DESC LIMIT 1) ELSE '' END)`, after, field, value).Scan(&result)
	}
	if err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return json.RawMessage(result), nil
}
