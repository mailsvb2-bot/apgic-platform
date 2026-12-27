package runtimepostgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/audit"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/persistentid"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/finance"
)

// FinanceCaptureReadback revalidates the specific authorization evidence and
// current TOTP factor in the same repeatable-read snapshot as the payment.
func (c *Checker) FinanceCaptureReadback(ctx context.Context, actor, grant, sessionRef, auditID, attemptID string) (finance.CaptureReadback, error) {
	var out finance.CaptureReadback
	if c == nil || c.db == nil {
		return out, finance.ErrOperatorNotGranted
	}
	if !financeUUIDPattern.MatchString(actor) || !financeUUIDPattern.MatchString(grant) || !financeUUIDPattern.MatchString(auditID) {
		return out, finance.ErrOperatorNotGranted
	}
	if !financeUUIDPattern.MatchString(attemptID) {
		return out, finance.ErrResolutionInvalid
	}
	ctx, cancel := context.WithTimeout(ctx, financeTimeout)
	defer cancel()
	tx, err := c.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	return financeCaptureReadbackTx(ctx, tx, actor, grant, sessionRef, auditID, attemptID)
}

func financeCaptureReadbackTx(ctx context.Context, tx *sql.Tx, actor, grant, sessionRef, auditID, attemptID string) (finance.CaptureReadback, error) {
	var out finance.CaptureReadback
	if err := financeReadbackAuthorizationTx(ctx, tx, actor, grant, sessionRef, auditID, "capture-attempt/"+attemptID, finance.CaptureReadbackAction); err != nil {
		return out, err
	}
	return readFinanceCaptureSnapshot(ctx, tx, actor, attemptID)
}

// RequestFinanceCaptureObservation seeds only the existing worker schedule. It
// must not reset a prior generation, expedite a retry, or read the bank.
func (c *Checker) RequestFinanceCaptureObservation(ctx context.Context, actor, grant, sessionRef, auditID, attemptID string) (finance.CaptureReadback, error) {
	var out finance.CaptureReadback
	if c == nil || c.db == nil || !financeUUIDPattern.MatchString(actor) || !financeUUIDPattern.MatchString(grant) || !financeUUIDPattern.MatchString(auditID) {
		return out, finance.ErrOperatorNotGranted
	}
	if !financeUUIDPattern.MatchString(attemptID) {
		return out, finance.ErrResolutionInvalid
	}
	ctx, cancel := context.WithTimeout(ctx, financeTimeout)
	defer cancel()
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	if err = financeReadbackAuthorizationTx(ctx, tx, actor, grant, sessionRef, auditID, "capture-attempt/"+attemptID, finance.CaptureObservationRequestAction); err != nil {
		return out, err
	}
	seed, err := tx.ExecContext(ctx, captureReadbackSeedExactSQL, attemptID)
	if err != nil {
		return out, err
	}
	inserted, err := seed.RowsAffected()
	if err != nil {
		return out, err
	}
	out, err = readFinanceCaptureSnapshot(ctx, tx, actor, attemptID)
	if err != nil {
		return out, err
	}
	outcome := "NOT_ELIGIBLE"
	if inserted == 1 {
		outcome = "SCHEDULE_CREATED"
	} else if out.ObservationScheduleState == "SCHEDULED" {
		outcome = "ALREADY_SCHEDULED"
	}
	if err = financeReadbackAuthorizationTx(ctx, tx, actor, grant, sessionRef, auditID, "capture-attempt/"+attemptID, finance.CaptureObservationRequestAction); err != nil {
		return out, err
	}
	recordID, err := persistentid.New()
	if err != nil {
		return out, err
	}
	raw, err := json.Marshal(map[string]string{"authorization_audit": auditID, "outcome": outcome})
	if err != nil {
		return out, err
	}
	at := time.Now().UTC()
	if err = appendAuditRecord(ctx, tx, audit.Record{ID: recordID, ActorID: actor, Action: "finance.capture.observation.requested", Scope: "apgic/finance-operations", ResourceRef: "capture-attempt/" + attemptID, NewState: raw, Reason: "read-only existing schedule request", PolicyVersion: "finance-capture-observation-v1", OccurredAt: at, CorrelationID: auditID}); err != nil {
		return out, err
	}
	out.LastOperatorRequestAt = &at
	out.LastOperatorRequestOutcome = outcome
	if err = tx.Commit(); err != nil {
		return out, err
	}
	return out, nil
}

func readFinanceCaptureSnapshot(ctx context.Context, tx *sql.Tx, actor, attemptID string) (finance.CaptureReadback, error) {
	out := finance.CaptureReadback{OperatorIdentityID: actor}
	err := tx.QueryRowContext(ctx, `
 SELECT p.id::text,p.order_id::text,p.state,clock_timestamp(),p.amount_minor,p.currency,
 CASE WHEN proof.capture_valid THEN 'SIGNED_CAPTURE_RECORDED'
 WHEN e.id IS NOT NULL OR p.state='SUCCEEDED' THEN 'REVIEW_REQUIRED'
 WHEN n.attempt_id IS NOT NULL THEN 'SIGNED_RECOVERY_QUEUED'
 ELSE 'NOT_PROVEN' END,
 CASE WHEN proof.capture_valid THEN e.occurred_at END,
 n.received_at,
 CASE WHEN q.confirmed_at IS NOT NULL THEN 'BANK_CONFIRMED_AT_OBSERVATION'
 WHEN q.attempts>=12 AND q.retry_after<=clock_timestamp() THEN 'CHECKS_EXHAUSTED'
 WHEN q.last_result='CHECKING' AND q.retry_after<=clock_timestamp() THEN 'CHECK_INTERRUPTED'
 ELSE coalesce(q.last_result,'NOT_CHECKED') END,
 q.confirmed_at,coalesce(q.attempts,0),
 CASE WHEN q.confirmed_at IS NULL AND p.state IN ('SENT','PENDING','AMBIGUOUS')
       AND n.attempt_id IS NULL AND q.attempts<12 THEN q.retry_after END,
 CASE WHEN EXISTS(SELECT 1 `+captureReadbackEligibleSQL+` AND pa.id=p.id)
 THEN CASE WHEN q.attempt_id IS NULL THEN 'ELIGIBLE' WHEN q.confirmed_at IS NULL AND q.attempts<12 THEN 'SCHEDULED' ELSE 'NOT_ELIGIBLE' END
 ELSE 'NOT_ELIGIBLE' END, operator_request.occurred_at,coalesce(operator_request.outcome,'')
 FROM payment_attempts p
 JOIN payment_routing_decisions route ON route.id=p.routing_decision_id
 JOIN payment_provider_config_versions cfg ON cfg.id=route.provider_config_id
 JOIN connector_instances ci ON ci.id=cfg.provider_instance_id
 LEFT JOIN bank_capture_readback_schedule q ON q.attempt_id=p.id
 LEFT JOIN bank_capture_notification_recovery n ON n.attempt_id=p.id
 LEFT JOIN LATERAL(SELECT a.occurred_at,a.new_state->>'outcome' AS outcome FROM audit_records a WHERE a.action='finance.capture.observation.requested' AND a.scope='apgic/finance-operations' AND a.resource_ref='capture-attempt/'||p.id::text AND a.policy_version='finance-capture-observation-v1' ORDER BY a.occurred_at DESC,a.id DESC LIMIT 1) operator_request ON true
 LEFT JOIN payment_effects e ON e.attempt_id=p.id AND e.effect_kind='CAPTURED'
 LEFT JOIN payment_webhook_receipts w ON w.id=e.receipt_id
 LEFT JOIN ledger_entries l ON l.id=e.ledger_entry_id
 CROSS JOIN LATERAL (SELECT p.state='SUCCEEDED' AND e.id IS NOT NULL AND w.signature_verified
 AND w.provider_instance_id=cfg.provider_instance_id AND w.received_at<=clock_timestamp()
 AND l.amount_minor=p.amount_minor AND l.currency=p.currency
 AND l.occurred_at<=clock_timestamp() AND e.occurred_at<=clock_timestamp()
 AND btrim(e.provider_evidence_ref)<>'' AND l.provider_evidence_ref=e.provider_evidence_ref
 AND p.provider_evidence_ref=e.provider_evidence_ref AS capture_valid) proof
 WHERE p.id=$1::uuid AND p.currency='RUB' AND ci.provider_kind='TBANK' AND ci.capability_class='PAYMENT_PROVIDER'
 AND route.selected_rail_code='APGIC_PAYMENT_PROVIDER' AND route.selected_method_code='BANK_CARD'`, attemptID).
		Scan(&out.AttemptID, &out.OrderID, &out.AttemptState, &out.ObservedAt, &out.AmountMinor, &out.Currency,
			&out.CaptureProof, &out.CapturedAt, &out.RecoveryReceivedAt, &out.ObservationStatus, &out.BankObservedConfirmedAt, &out.ObservationAttempts, &out.RetryAfter, &out.ObservationScheduleState, &out.LastOperatorRequestAt, &out.LastOperatorRequestOutcome)
	if errors.Is(err, sql.ErrNoRows) {
		return out, finance.ErrCaptureAttemptNotFound
	}
	return out, err
}
func financeReadbackAuthorizationTx(ctx context.Context, tx *sql.Tx, actor, grant, sessionRef, auditID, resource, action string) error {
	var allowed bool
	// Only the exact just-audited high-risk read, tied to the signed caller
	// session and a current factor, may reveal any attempt. The original
	// authorization is not a reusable generic permission or a fabricated receipt.
	err := tx.QueryRowContext(ctx, `
 SELECT EXISTS(SELECT 1 FROM audit_records a
 JOIN finance_operator_mfa_factors f ON f.identity_id=$1::uuid
 WHERE a.id=$4::uuid AND a.actor_id=$1::text AND a.action='authorization.decision'
 AND a.scope='apgic/finance-operations'
 AND a.resource_ref='tenant/apgic/finance-operations/resource/'||$5
 AND NOT apgic_account_restricted(f.identity_id)
 AND NOT EXISTS(SELECT 1 FROM delete_account_requests d WHERE d.identity_id=f.identity_id AND d.state<>'REQUESTED')
 AND a.policy_version='authz-policy-v1' AND a.new_state->>'decision'='ALLOW'
 AND a.new_state->>'action'=$6 AND a.new_state->>'risk'='HIGH_RISK'
 AND a.new_state#>>'{security_evidence,principal_id}'=$1::text
 AND a.new_state#>>'{security_evidence,session_ref}'=$3
 AND a.new_state#>>'{security_evidence,method}'='TOTP'
 AND a.new_state#>>'{security_evidence,decision}'='ALLOW'
 AND a.occurred_at BETWEEN clock_timestamp()-interval '1 minute' AND clock_timestamp()
 AND f.revoked_at IS NULL
 AND (a.new_state#>>'{security_evidence,step_up_at}')::timestamptz
     BETWEEN GREATEST(f.provisioned_at,clock_timestamp()-interval '10 minutes') AND a.occurred_at
 AND EXISTS(SELECT 1 FROM audit_records m WHERE m.actor_id=a.actor_id
 AND m.action='finance.mfa.verify' AND m.scope=a.scope AND m.resource_ref='identity/'||a.actor_id
 AND m.policy_version='finance-mfa-v1' AND m.reason='verified factor for '||$3
 AND m.new_state->>'factor'='TOTP' AND m.new_state->>'verified'='true'
 AND m.occurred_at>=f.provisioned_at AND m.occurred_at>=clock_timestamp()-interval '10 minutes'
 AND m.occurred_at BETWEEN (a.new_state#>>'{security_evidence,step_up_at}')::timestamptz-interval '30 seconds'
 AND LEAST(a.occurred_at,(a.new_state#>>'{security_evidence,step_up_at}')::timestamptz+interval '1 second'))
 AND EXISTS(SELECT 1 FROM finance_operator_grants g WHERE g.id=$2::uuid AND g.identity_id=f.identity_id
 AND g.capability='FINANCE_DISCREPANCY_RESOLVE' AND g.granted_at<=clock_timestamp()
 AND NOT EXISTS(SELECT 1 FROM finance_operator_grant_revocations r WHERE r.grant_id=g.id AND r.revoked_at<=clock_timestamp())))`,
		actor, grant, sessionRef, auditID, resource, action).Scan(&allowed)
	if err != nil {
		return err
	}
	if !allowed {
		return finance.ErrOperatorNotGranted
	}
	return nil
}
