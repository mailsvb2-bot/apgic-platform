package runtimepostgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/persistentid"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/specialist"
)

// RecordWorkerObservation records actual completed cycles, not provider health
// guesses. No error strings, credentials or customer payloads enter the panel.
func (c *Checker) RecordWorkerObservation(parent context.Context, component, status string, processed int) error {
	ctx, cancel := context.WithTimeout(parent, 2*time.Second)
	defer cancel()
	_, err := c.db.ExecContext(ctx, `INSERT INTO platform_worker_observations(component,observed_at,status,processed)
		VALUES($1,clock_timestamp(),$2,$3)
		ON CONFLICT(component) DO UPDATE SET observed_at=EXCLUDED.observed_at,status=EXCLUDED.status,processed=EXCLUDED.processed
		WHERE platform_worker_observations.status<>EXCLUDED.status
		OR platform_worker_observations.observed_at<EXCLUDED.observed_at-interval '15 seconds'`, component, status, processed)
	return err
}

// Bound the canonical contribution projection before formatting it. The materialization
// fence prevents PostgreSQL from expanding the evidence-heavy contribution_minor
// expression a second time for the percentage; the latest 100, status and evidence
// semantics stay owned by finance_attested_order_contribution.
const platformAdminContributionRowsSQL = `WITH selected AS MATERIALIZED (
	SELECT order_id,currency,status,contribution_minor,platform_fee_minor,created_at
	FROM finance_attested_order_contribution ORDER BY created_at DESC,order_id LIMIT 100
) SELECT order_id,currency,status,contribution_minor::text AS contribution_minor,
	CASE WHEN platform_fee_minor>0 THEN round(100*contribution_minor/platform_fee_minor,2)::text END AS contribution_percent
FROM selected ORDER BY created_at DESC,order_id`

func (c *Checker) PlatformAdminOperations(ctx context.Context, actor, payoutAfter string) (json.RawMessage, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err = authorizePlatformAdminRead(ctx, tx, actor, "operations"); err != nil {
		return nil, err
	}
	// The dashboard executes many short aggregate subplans. On a freshly
	// migrated database, the nested finance evidence views can have large
	// estimated costs even with no matching rows. LLVM compilation may consume
	// the entire interactive deadline before a single row is read. Use the
	// interpreted executor for this transaction only, retaining the deadline,
	// authorization lock, evidence predicates, and database-wide JIT policy.
	if _, err = tx.ExecContext(ctx, "SET LOCAL jit = off"); err != nil {
		return nil, err
	}
	var raw []byte
	err = tx.QueryRowContext(ctx, `WITH components(name,stale_seconds) AS (VALUES
		('outbox',120),('calendar',120),('finance-settlement',600),('finance-payout-recovery',600),('finance-refunds',600),
		('finance-refund-recovery',600),('finance-refund-readback',600),('finance-capture-recovery',600),('finance-entitlement-recovery',600),('finance-capture-readback',600),('finance-bank-reference-recovery',600),('finance-reconciliation',90000),('live-reminders',120),('market-liquidity',180),('waitlist-availability',180),('waitlist-email',180))
		SELECT jsonb_build_object('observed_at',clock_timestamp(),'database','RESPONDING',
		'workers',(SELECT jsonb_agg(jsonb_build_object('name',c.name,'last_seen',w.observed_at,
		'status',CASE WHEN w.observed_at IS NULL THEN 'UNKNOWN'
		WHEN w.observed_at<clock_timestamp()-make_interval(secs=>c.stale_seconds) THEN 'STALE'
		ELSE w.status END,'processed',w.processed) ORDER BY c.name)
		FROM components c LEFT JOIN platform_worker_observations w ON w.component=c.name),
		'account_email_delivery',(SELECT jsonb_build_object(
		'window_hours',24,'last_attempt_at',max(last_attempt_at),
		'accepted',coalesce(sum(accepted),0),'failed',coalesce(sum(failed),0))
		FROM account_email_delivery_observations WHERE bucket_hour>=date_trunc('hour',now(),'UTC')-interval '23 hours'),
		'finance_contributions',(SELECT coalesce(jsonb_agg(to_jsonb(q)),'[]'::jsonb) FROM (
		`+platformAdminContributionRowsSQL+`) q),
		'finance_cost_permissions',(SELECT coalesce(jsonb_agg(to_jsonb(q)),'[]'::jsonb) FROM (
		SELECT provider_instance_id AS provider_id,settlement_instruction_id AS settlement_id,category,approved_at,revoked_at
		FROM finance_provider_cost_permissions ORDER BY approved_at DESC,provider_instance_id,settlement_instruction_id,category LIMIT 100) q),
		'academy_market_versions',(SELECT coalesce(jsonb_agg(to_jsonb(q)),'[]'::jsonb) FROM (
		SELECT v.id AS version_id,v.title_snapshot AS title,v.version_no,
		(SELECT coalesce(jsonb_agg(jsonb_build_object('topic',m.topic_id,'revoked',m.revoked_at IS NOT NULL)),'[]'::jsonb)
		FROM academy_market_competencies m WHERE m.version_id=v.id) AS mappings
		FROM academy_course_versions v JOIN academy_courses c ON c.id=v.course_id
		WHERE v.state='PUBLISHED' AND c.state='PUBLISHED' ORDER BY v.published_at DESC,v.id LIMIT 100) q),
		'professional_trust',(SELECT coalesce(jsonb_agg(to_jsonb(q)),'[]'::jsonb) FROM (
		SELECT specialist_id,topic_id,accepted_documents,completed_versions
		FROM specialist_topic_trust ORDER BY specialist_id,topic_id LIMIT 100) q),
		'no_show_reviews',(SELECT coalesce(jsonb_agg(to_jsonb(q)),'[]'::jsonb) FROM (
		SELECT c.booking_id,c.ends_at,c.booking_state,coalesce(r.responsibility,'UNKNOWN') AS responsibility,
		coalesce(r.basis,'ATTENDANCE_REVIEW') AS basis,coalesce(r.revision,0) AS revision,c.source_set,
		encode(sha256(convert_to(c.source_set::text,'UTF8')),'hex') AS source_hash
		FROM booking_no_show_candidates c LEFT JOIN booking_no_show_responsibility r USING(booking_id)
		ORDER BY (coalesce(r.responsibility,'UNKNOWN')='UNKNOWN') DESC,c.ends_at DESC,c.booking_id LIMIT 100) q),
		'booking_coverage_queue',(SELECT coalesce(jsonb_agg(to_jsonb(q)),'[]'::jsonb) FROM (
		SELECT b.id AS booking_id,b.updated_at FROM bookings b JOIN booking_slots s ON s.id=b.slot_id
		WHERE b.state='COMPLETED' AND s.tenant_scope='specialist/live'
		AND NOT EXISTS(SELECT 1 FROM booking_service_current_coverage c WHERE c.booking_id=b.id)
		ORDER BY b.updated_at DESC,b.id LIMIT 50) q),
		'booking_report_queue',(SELECT coalesce(jsonb_agg(to_jsonb(q)),'[]'::jsonb) FROM (
		SELECT r.id,r.booking_id,r.kind,r.reporter_role,r.created_at FROM booking_service_reports r
		WHERE NOT EXISTS(SELECT 1 FROM booking_service_report_decisions d WHERE d.report_id=r.id)
		ORDER BY r.created_at,r.id LIMIT 50) q),
        'capture_readback_queue',(SELECT coalesce(jsonb_agg(to_jsonb(q)),'[]'::jsonb) FROM (
        SELECT p.id AS attempt_id,p.order_id,p.state,p.updated_at,q.attempts,q.retry_after,
        CASE WHEN q.confirmed_at IS NOT NULL THEN 'CONFIRMED_WEBHOOK_MISSING'
        WHEN q.attempts>=12 AND q.retry_after<=clock_timestamp() THEN 'CHECKS_EXHAUSTED'
        WHEN q.last_result='CHECKING' AND q.retry_after<=clock_timestamp() THEN 'CHECK_INTERRUPTED'
        ELSE q.last_result END AS reason,q.confirmed_at AS bank_confirmed_at
        FROM bank_capture_readback_schedule q JOIN payment_attempts p ON p.id=q.attempt_id
        WHERE p.state IN ('SENT','PENDING','AMBIGUOUS')
        AND NOT EXISTS(SELECT 1 FROM bank_capture_notification_recovery n WHERE n.attempt_id=p.id)
        ORDER BY (q.confirmed_at IS NOT NULL) DESC,p.updated_at,p.id LIMIT 100) q),
        'refund_recovery_queue',(SELECT coalesce(jsonb_agg(to_jsonb(q)),'[]'::jsonb) FROM (
		SELECT r.id AS refund_id,r.order_id,r.state,r.updated_at,r.policy_version,q.confirmed_at AS bank_refunded_at FROM refund_requests r
		LEFT JOIN bank_refund_readback_schedule q ON q.refund_id=r.id
		WHERE r.state='AMBIGUOUS' OR (r.state IN ('SENT','PENDING','REQUESTED') AND (r.updated_at<now()-interval '15 minutes' OR q.confirmed_at IS NOT NULL))
 OR (r.policy_version IN ('live-event-late-capture-v1','live-event-organizer-cancellation-v1') AND r.state IN ('REQUESTED','SENT','PENDING','FAILED_TERMINAL'))
		ORDER BY (q.confirmed_at IS NOT NULL) DESC,r.updated_at,r.id LIMIT 100) q),
		'counts',jsonb_build_object(
		'finance_bank_deal_settlements',(SELECT count(*) FROM finance_settlement_instructions i JOIN bank_deal_bindings d ON d.payment_attempt_id=i.payment_attempt_id AND d.provider_config_id=i.provider_config_id),
		'finance_bank_deal_payout_unconfirmed',(SELECT count(*) FROM finance_settlement_instructions i JOIN bank_deal_bindings d ON d.payment_attempt_id=i.payment_attempt_id AND d.provider_config_id=i.provider_config_id WHERE NOT EXISTS(SELECT 1 FROM finance_authorized_payout_evidence e WHERE e.settlement_instruction_id=i.id) AND NOT EXISTS(SELECT 1 FROM refund_requests r WHERE r.order_id=i.order_id AND r.state='SUCCEEDED')),
		'finance_payout_refund_blocked',(SELECT count(*) FROM finance_settlement_instructions i WHERE EXISTS(SELECT 1 FROM finance_payout_decisions d WHERE d.settlement_instruction_id=i.id AND d.reason_code='PAYOUT_REFUND_BLOCKED') AND NOT EXISTS(SELECT 1 FROM finance_payout_decisions d WHERE d.settlement_instruction_id=i.id AND d.decision='ALLOW') AND EXISTS(SELECT 1 FROM refund_requests r WHERE r.order_id=i.order_id AND r.state<>'FAILED_TERMINAL')),
		'finance_settlement_held',(SELECT count(DISTINCT h.order_id) FROM finance_settlement_holds h WHERE NOT EXISTS(SELECT 1 FROM finance_settlement_instructions i WHERE i.order_id=h.order_id)),
		'finance_settlement_retry_pending',(SELECT count(*) FROM finance_settlement_retry_schedule r WHERE NOT EXISTS(SELECT 1 FROM finance_settlement_instructions i WHERE i.order_id=r.order_id) AND NOT EXISTS(SELECT 1 FROM finance_settlement_holds h WHERE h.order_id=r.order_id AND h.reason_code='REFUNDED_BEFORE_SETTLEMENT')),
		'finance_cost_unattributed',(SELECT count(*) FROM ledger_entries l WHERE l.debit_account_ref LIKE 'platform/variable-cost/%' AND NOT EXISTS(SELECT 1 FROM finance_variable_cost_attributions a WHERE a.ledger_entry_id=l.id)),
		'booking_confirmed_safety_incidents',(SELECT count(*) FROM booking_service_report_decisions d JOIN booking_service_reports r ON r.id=d.report_id WHERE d.outcome='CONFIRMED' AND r.kind='SAFETY_REPORT'),
		'booking_complaints',(SELECT count(*) FROM booking_service_reports WHERE kind='COMPLAINT'),
		'booking_technical_reports',(SELECT count(*) FROM booking_service_reports WHERE kind='TECHNICAL_FAILURE'),
		'booking_safety_reports',(SELECT count(*) FROM booking_service_reports WHERE kind='SAFETY_REPORT'),
		'outbox_pending',(SELECT count(*) FROM outbox_events WHERE delivery_status='PENDING'),
		'outbox_failed',(SELECT count(*) FROM outbox_events WHERE delivery_status='PENDING' AND attempts>0),
		'outbox_old',(SELECT count(*) FROM outbox_events WHERE delivery_status='PENDING' AND produced_at<now()-interval '5 minutes'),
		'calendar_failed',(SELECT count(*) FROM calendar_sync_jobs WHERE state IN ('FAILED_RETRYABLE','CONFLICT')),
		'notification_unconfirmed',(SELECT count(*) FROM notification_deliveries WHERE state IN ('PENDING','SENT','FAILED_RETRYABLE') AND updated_at<now()-interval '5 minutes'),
        'subscription_notices_transport_blocked',(SELECT count(*) FROM notification_intents WHERE store_lifecycle_event_id IS NOT NULL AND channel_preferences='{"PUSH":false,"EMAIL":false,"SMS":false}'::jsonb),
        'academy_learning_notices_transport_blocked',(SELECT count(*) FROM notification_intents WHERE academy_learning_enrollment_id IS NOT NULL AND channel_preferences='{"PUSH":false,"EMAIL":false,"SMS":false}'::jsonb),
        'academy_order_notices_transport_blocked',(SELECT count(*) FROM notification_intents WHERE academy_order_id IS NOT NULL AND channel_preferences='{"PUSH":false,"EMAIL":false,"SMS":false}'::jsonb),
        'refund_notices_transport_blocked',(SELECT count(*) FROM notification_intents WHERE purpose='BOOKING_REFUND_CONFIRMED' AND channel_preferences='{"PUSH":false,"EMAIL":false,"SMS":false}'::jsonb),
		'payment_uncertain',(SELECT count(*) FROM payment_attempts WHERE state='AMBIGUOUS' OR (state IN ('SENT','PENDING') AND updated_at<now()-interval '15 minutes')),
		'finance_open_discrepancies',(SELECT count(*) FROM finance_reconciliation_discrepancies d WHERE NOT EXISTS(SELECT 1 FROM finance_discrepancy_resolutions x WHERE x.discrepancy_id=d.id)),
		'refund_proof_recovery_pending',(SELECT count(*) FROM bank_refund_notification_recovery),
		'refund_bank_confirmed_webhook_missing',(SELECT count(*) FROM bank_refund_readback_schedule q JOIN refund_requests r ON r.id=q.refund_id WHERE q.confirmed_at IS NOT NULL AND r.state IN ('SENT','PENDING','AMBIGUOUS') AND NOT EXISTS(SELECT 1 FROM bank_refund_notification_recovery n WHERE n.refund_id=r.id)),
		'waitlist_email_uncertain',(SELECT count(*) FROM notification_email_dispatches q JOIN notification_deliveries d ON d.id=q.delivery_id WHERE d.state='PENDING' AND q.reserved_at<clock_timestamp()-interval '1 minute'),
		'capture_proof_recovery_pending',(SELECT count(*) FROM bank_capture_notification_recovery),
        'capture_bank_confirmed_webhook_missing',(SELECT count(*) FROM bank_capture_readback_schedule q JOIN payment_attempts p ON p.id=q.attempt_id WHERE q.confirmed_at IS NOT NULL AND p.state IN ('SENT','PENDING','AMBIGUOUS') AND NOT EXISTS(SELECT 1 FROM bank_capture_notification_recovery n WHERE n.attempt_id=p.id)),
		'bank_reference_recovery_pending',(SELECT count(*) FROM bank_reference_recovery),
		'live_event_late_refund_requested',(SELECT count(*) FROM refund_requests r JOIN orders o ON o.id=r.order_id AND o.live_event_hold_id IS NOT NULL WHERE r.policy_version='live-event-late-capture-v1' AND r.reason_code='CAPTURE_AFTER_LIVE_SEAT_CLOSED' AND r.state='REQUESTED'),
		'live_event_late_refund_uncertain',(SELECT count(*) FROM refund_requests r JOIN orders o ON o.id=r.order_id AND o.live_event_hold_id IS NOT NULL WHERE r.policy_version='live-event-late-capture-v1' AND r.reason_code='CAPTURE_AFTER_LIVE_SEAT_CLOSED' AND r.state IN ('SENT','PENDING','AMBIGUOUS')),
		'live_event_organizer_refund_pending',(SELECT count(*) FROM refund_requests r JOIN orders o ON o.id=r.order_id AND o.live_event_hold_id IS NOT NULL WHERE r.policy_version='live-event-organizer-cancellation-v1' AND r.reason_code='ORGANIZER_CANCELLED_BEFORE_SERVICE' AND r.state IN ('REQUESTED','SENT','PENDING','AMBIGUOUS','FAILED_TERMINAL')),
		'refund_requested_old',(SELECT count(*) FROM refund_requests WHERE state='REQUESTED' AND created_at<now()-interval '15 minutes'),
		'refund_uncertain',(SELECT count(*) FROM refund_requests WHERE state='AMBIGUOUS' OR (state IN ('SENT','PENDING') AND updated_at<now()-interval '15 minutes')),
		'connector_degraded',(SELECT count(*) FROM connector_instances WHERE status='DEGRADED'),
		'consultation_recovering',(SELECT count(*) FROM consultation_sessions WHERE state='RECOVERING'),
		'deletion_delayed',(SELECT count(*) FROM delete_account_requests WHERE state NOT IN ('COMPLETED','PARTIALLY_RETAINED_WITH_REASON') AND updated_at<now()-interval '1 day')
		))`).Scan(&raw)
	if err != nil {
		return nil, err
	}
	liquidity, err := marketLiquidityTx(ctx, tx)
	if err != nil {
		return nil, err
	}
	var snapshot map[string]json.RawMessage
	if err = json.Unmarshal(raw, &snapshot); err != nil {
		return nil, err
	}
	snapshot["market_liquidity"], err = json.Marshal(liquidity)
	if err != nil {
		return nil, err
	}
	snapshot["market_scale_decisions"], err = marketScaleDiagnosticsTx(ctx, tx)
	if err != nil {
		return nil, err
	}
	snapshot["market_liquidity_history"], err = marketLiquidityHistoryTx(ctx, tx)
	if err != nil {
		return nil, err
	}
	review, err := financePayoutReviewTx(ctx, tx, payoutAfter)
	if err != nil {
		return nil, err
	}
	snapshot["payout_review_queue"], err = json.Marshal(review)
	if err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return json.Marshal(snapshot)
}

// AdminPrioritizeRetry only changes scheduling metadata. Existing executors
// still own delivery, ordering, idempotency, provider proof and terminal states.
func (c *Checker) AdminPrioritizeRetry(ctx context.Context, actor, kind, id, code, reason string, key [32]byte, now time.Time) error {
	reason = strings.TrimSpace(reason)
	if key == ([32]byte{}) || !financeUUIDPattern.MatchString(actor) || !financeUUIDPattern.MatchString(id) || len(reason) < 3 || len(reason) > 500 || (kind != "outbox" && kind != "calendar") {
		return specialist.ErrOfferNotAuthorized
	}
	ctx, cancel := context.WithTimeout(ctx, specialistWriteTimeout)
	defer cancel()
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = authorizePlatformAdminRead(ctx, tx, actor, "retry/"+kind); err != nil {
		return err
	}
	if err = consumeModeratorProofTx(ctx, tx, actor, code, key, now); err != nil {
		return err
	}
	var result sql.Result
	switch kind {
	case "outbox":
		var locked bool
		if err = tx.QueryRowContext(ctx, "SELECT pg_try_advisory_xact_lock(hashtextextended($1,0))", "apgic:outbox:"+strings.ToLower(id)).Scan(&locked); err != nil {
			return err
		}
		if !locked {
			return specialist.ErrSlotConflict
		}
		result, err = tx.ExecContext(ctx, `UPDATE outbox_events e SET operator_retry_requested_at=clock_timestamp()
			WHERE event_id=$1::uuid AND delivery_status='PENDING' AND attempts>0 AND operator_retry_requested_at IS NULL
			AND NOT EXISTS(SELECT 1 FROM outbox_events earlier WHERE earlier.aggregate_ref=e.aggregate_ref
			AND earlier.delivery_status='PENDING' AND (earlier.aggregate_version,earlier.produced_at,earlier.event_id)<(e.aggregate_version,e.produced_at,e.event_id))`, id)
	case "calendar":
		result, err = tx.ExecContext(ctx, `UPDATE calendar_sync_jobs j SET operator_retry_requested_at=clock_timestamp()
			WHERE id=$1::uuid AND state='FAILED_RETRYABLE' AND operator_retry_requested_at IS NULL
			AND (idempotency_key LIKE 'calendar-reschedule:%' OR idempotency_key LIKE 'calendar-cancel:%')
			AND EXISTS(SELECT 1 FROM connector_instances ci WHERE ci.id=j.provider_instance_id AND ci.status='ACTIVE')
			AND NOT EXISTS(SELECT 1 FROM calendar_sync_jobs newer WHERE newer.booking_id=j.booking_id
			AND newer.provider_instance_id=j.provider_instance_id AND newer.target_ref=j.target_ref AND newer.booking_version>j.booking_version)`, id)
	}
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return specialist.ErrSlotConflict
	}
	auditID, err := persistentid.New()
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO audit_records(id,actor_id,action,scope,resource_ref,new_state,reason,policy_version,correlation_id)
		VALUES($1::uuid,$2,'platform.admin.operation.retry','apgic/platform-admin',$3,
		'{"decision":"QUEUED"}'::jsonb,$4,'platform-admin-v1',$5)`, auditID, actor, kind+"/"+id, reason, "platform-admin:"+auditID); err != nil {
		return err
	}
	return tx.Commit()
}
