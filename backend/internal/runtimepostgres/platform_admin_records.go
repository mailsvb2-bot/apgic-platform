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
	var query string
	switch kind {
	case "users":
		query = `SELECT i.id, jsonb_build_object('id',i.id,'created_at',i.created_at,
			'status',CASE WHEN apgic_account_restricted(i.id) THEN 'RESTRICTED' ELSE 'ACTIVE' END,'roles',COALESCE((SELECT jsonb_agg(r.role_code ORDER BY r.role_code)
			FROM identity_roles r WHERE r.identity_id=i.id),'[]'::jsonb)) AS item
			FROM identities i WHERE NOT EXISTS(SELECT 1 FROM delete_account_requests d WHERE d.identity_id=i.id AND d.state<>'REQUESTED')`
	case "specialists":
		query = `SELECT p.id, jsonb_build_object('id',p.id,'name',p.display_name,
			'status',p.review_state,'profession',p.profession_code) AS item
			FROM specialist_profiles p WHERE NOT EXISTS(SELECT 1 FROM delete_account_requests d WHERE d.identity_id=p.identity_id AND d.state<>'REQUESTED')`
	case "organizations":
		query = `SELECT id, jsonb_build_object('id',id,'name',name,'status',status,'created_at',created_at) AS item
			FROM organizations`
	case "directions":
		query = `SELECT d.id, jsonb_build_object('id',d.id,'name',d.name,'status',d.status,
			'organization_id',o.id,'organization_name',o.name) AS item
			FROM organization_directions d JOIN organizations o ON o.id=d.organization_id`
	case "slots":
		query = `SELECT s.id, jsonb_build_object('id',s.id,'starts_at',s.starts_at,'ends_at',s.ends_at,
			'status',CASE WHEN EXISTS(SELECT 1 FROM bookings b WHERE b.slot_id=s.id  ) THEN 'BOOKED'
			WHEN EXISTS(SELECT 1 FROM booking_holds h WHERE h.slot_id=s.id) THEN 'HELD'
			WHEN s.starts_at<=now()+interval '15 minutes' THEN 'TOO_LATE' ELSE 'UNBOOKED' END) AS item
			FROM booking_slots s WHERE s.tenant_scope='specialist/live' AND s.starts_at>now() AND NOT EXISTS(SELECT 1 FROM delete_account_requests d WHERE d.identity_id=s.specialist_identity_id AND d.state<>'REQUESTED')`
	case "bookings":
		query = `SELECT id, jsonb_build_object('id',id,'status',state,'starts_at',starts_at,'ends_at',ends_at) AS item FROM bookings`
	case "consultations":
		query = `SELECT id, jsonb_build_object('id',id,'status',state,'created_at',created_at,'updated_at',updated_at) AS item FROM consultation_sessions`
	case "payments":
		query = `SELECT id, jsonb_build_object('id',id,'status',state,'amount_minor',amount_minor,'currency',currency,'created_at',created_at,'updated_at',updated_at) AS item FROM payment_attempts`
	case "refunds":
		query = `SELECT id, jsonb_build_object('id',id,'status',state,'amount_minor',amount_minor,'currency',currency,'created_at',created_at,'updated_at',updated_at) AS item FROM refund_requests`
	case "notifications":
		query = `SELECT i.id, jsonb_build_object('id',i.id,'status',CASE WHEN EXISTS(SELECT 1 FROM notification_deliveries d WHERE d.intent_id=i.id AND d.state='DELIVERED') THEN 'DELIVERED'
			WHEN EXISTS(SELECT 1 FROM notification_deliveries d WHERE d.intent_id=i.id) THEN 'DELIVERY_RECORDED' ELSE 'INTENT_CREATED' END,
			'action',i.purpose,'resource_ref','booking:'||i.booking_id::text,'created_at',i.created_at) AS item
			FROM notification_intents i WHERE i.purpose='BOOKING_CANCELLED'`
	case "audit":
		query = `SELECT id, jsonb_build_object('id',id,'status',COALESCE(new_state->>'decision','RECORDED'),'action',action,'resource_ref',resource_ref,'created_at',occurred_at) AS item
			FROM audit_records WHERE action LIKE 'platform.admin.%' OR (action='BOOKING_WITHDRAWAL' AND policy_version='platform-admin-undelivered-v1')`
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
	if err = authorizePlatformAdminRead(ctx, tx, actor, kind); err != nil {
		return nil, err
	}
	// The SQL fragment is selected exclusively by the fixed switch above.
	var result []byte
	err = tx.QueryRowContext(ctx, `WITH records AS (`+query+`),
		page AS (SELECT id,item FROM records WHERE ($1='' OR id>NULLIF($1,'')::uuid) ORDER BY id LIMIT 51),
		visible AS (SELECT id,item FROM page ORDER BY id LIMIT 50)
		SELECT jsonb_build_object('items',COALESCE((SELECT jsonb_agg(item ORDER BY id) FROM visible),'[]'::jsonb),
			'next_cursor',CASE WHEN (SELECT count(*) FROM page)>50 THEN (SELECT id::text FROM visible ORDER BY id DESC LIMIT 1) ELSE '' END)`, after).Scan(&result)
	if err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return json.RawMessage(result), nil
}
