package runtimepostgres

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/finance"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/payments"
)

type captureMock func(context.Context, payments.TBankCaptureExpectation) (payments.TBankCapturedEvent, error)

func (f captureMock) GetState(ctx context.Context, want payments.TBankCaptureExpectation) (payments.TBankCapturedEvent, error) {
	return f(ctx, want)
}

// The actual recovery worker SQL and transaction run against the real
// migration chain, with the bank deliberately replaced by an exact mock.
func TestBankCaptureMissingNotificationReadbackIsNotCapture(t *testing.T) {
	url := os.Getenv("APGIC_FINANCE_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("isolated finance integration database not configured")
	}
	ctx := context.Background()
	store, err := Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	raw := seedPendingCaptureForReadback(t, tx)
	const attempt = "00000000-0000-0000-0000-0000000f4470"
	calls := 0
	resolver := func(_ context.Context, order, id, terminal string) (bankCaptureReadback, error) {
		if order != financeTestOrderID || id != attempt || terminal != "CI-terminal" {
			t.Fatal("foreign payment selected")
		}
		return captureMock(func(_ context.Context, want payments.TBankCaptureExpectation) (payments.TBankCapturedEvent, error) {
			calls++
			if want.OrderID != order || want.PaymentID != "123" || want.TerminalKey != terminal || want.AmountMinor != 20000 {
				t.Fatal("incorrect persisted payment identity")
			}
			if calls == 1 {
				return payments.TBankCapturedEvent{}, errors.New("test provider outage")
			}
			return payments.TBankCapturedEvent{OrderID: want.OrderID, PaymentID: want.PaymentID, AmountMinor: want.AmountMinor, ProviderStatus: "CONFIRMED"}, nil
		}), nil
	}
	if n, err := observeUnconfirmedBankCaptures(ctx, tx, 1, resolver); n != 0 || err == nil {
		t.Fatalf("outage wrongly confirmed: %d %v", n, err)
	}
	var status string
	var count int
	var retry time.Time
	var confirmed sql.NullTime
	read := func() {
		t.Helper()
		if err := tx.QueryRowContext(ctx, "SELECT attempts,last_result,retry_after,confirmed_at FROM bank_capture_readback_schedule WHERE attempt_id=$1", attempt).Scan(&count, &status, &retry, &confirmed); err != nil {
			t.Fatal(err)
		}
	}
	read()
	if count != 1 || status != "NO_CONFIRMED_READBACK" || confirmed.Valid || retry.Before(time.Now().Add(4*time.Minute)) {
		t.Fatalf("failure status %d %s %v", count, status, retry)
	}
	if n, err := observeUnconfirmedBankCaptures(ctx, tx, 1, resolver); n != 0 || err != nil || calls != 1 {
		t.Fatalf("retried before durable backoff: %d %v calls=%d", n, err, calls)
	}
	withSavepoint(t, tx, func() {
		mustExec(t, tx, "UPDATE bank_capture_readback_schedule SET retry_after=now()-interval '1 second',attempts=12 WHERE attempt_id='"+attempt+"'")
		if n, err := observeUnconfirmedBankCaptures(ctx, tx, 1, resolver); n != 0 || err != nil || calls != 1 {
			t.Fatalf("exhausted diagnostic unexpectedly called bank %d %v calls=%d", n, err, calls)
		}
	})
	withSavepoint(t, tx, func() {
		mustExec(t, tx, "UPDATE bank_capture_readback_schedule SET retry_after=now()-interval '1 second' WHERE attempt_id='"+attempt+"'")
		// A signed payload already queued belongs to the existing signed
		// recovery owner; the missing-notification loop does not touch it.
		if _, err := tx.ExecContext(ctx, "INSERT INTO bank_capture_notification_recovery(attempt_id,signed_payload) VALUES($1,$2)", attempt, []byte("synthetic signed recovery fixture")); err != nil {
			t.Fatal(err)
		}
		if n, err := observeUnconfirmedBankCaptures(ctx, tx, 1, resolver); n != 0 || err != nil || calls != 1 {
			t.Fatalf("duplicate signed recovery call %d %v", n, err)
		}
	})
	withSavepoint(t, tx, func() {
		mustExec(t, tx, "UPDATE bank_capture_readback_schedule SET retry_after=now()-interval '1 second' WHERE attempt_id='"+attempt+"'")
		var order, id, ref string
		var amount int64
		var generation int
		if err := tx.QueryRowContext(ctx, captureReadbackClaimSQL).Scan(&order, &id, &ref, &amount, &generation); err != nil {
			t.Fatal(err)
		}
		result, err := tx.ExecContext(ctx, captureReadbackResultSQL, id, generation-1, ref, amount, "CONFIRMED_WEBHOOK_MISSING")
		if err != nil {
			t.Fatal(err)
		}
		if n, _ := result.RowsAffected(); n != 0 {
			t.Fatal("stale claim wrote diagnostic")
		}
		// The acquiring worker may be restarted before finishing; the
		// existing future retry deadline prevents blind duplicate calls.
		if n, err := observeUnconfirmedBankCaptures(ctx, tx, 1, resolver); n != 0 || err != nil || calls != 1 {
			t.Fatalf("claimed lease retried %d %v", n, err)
		}
	})
	mustExec(t, tx, "UPDATE bank_capture_readback_schedule SET retry_after=now()-interval '1 second' WHERE attempt_id='"+attempt+"'")
	if n, err := observeUnconfirmedBankCaptures(ctx, tx, 1, resolver); n != 1 || err != nil || calls != 2 {
		t.Fatalf("missing signed proof not diagnosed %d %v calls=%d", n, err, calls)
	}
	read()
	if status != "CONFIRMED_WEBHOOK_MISSING" || !confirmed.Valid || count != 2 {
		t.Fatalf("wrong confirmed diagnostic: %d %v %s", count, confirmed, status)
	}
	if n, err := observeUnconfirmedBankCaptures(ctx, tx, 1, resolver); n != 0 || err != nil || calls != 2 {
		t.Fatalf("duplicate confirmed polling: %d %v calls=%d", n, err, calls)
	}

	// The exact finance-operator read is independent of the bounded admin queue.
	const actor = "00000000-0000-0000-0000-00000000b001"
	const grant = "00000000-0000-0000-0000-0000000f4493"
	const auditID = "00000000-0000-0000-0000-0000000f4494"
	const session = "session:synthetic-finance-operator"
	mustExec(t, tx, `INSERT INTO finance_operator_grants(id,identity_id,capability,granted_by,grant_ref,granted_at)
 VALUES('`+grant+`','`+actor+`','FINANCE_DISCREPANCY_RESOLVE','test','synthetic',clock_timestamp()-interval '1 hour');
 INSERT INTO finance_operator_mfa_factors(identity_id,encrypted_secret,provisioned_by,approval_ref,provisioned_at)
 VALUES('`+actor+`',decode(repeat('00',40),'hex'),'test','synthetic',clock_timestamp()-interval '1 hour');
 INSERT INTO audit_records (id,actor_id,action,scope,resource_ref,new_state,reason,policy_version,occurred_at)
 VALUES('`+auditID+`','`+actor+`','authorization.decision','apgic/finance-operations',
 'tenant/apgic/finance-operations/resource/capture-attempt/`+attempt+`',
 jsonb_build_object('decision','ALLOW','action','finance.capture.readback','risk','HIGH_RISK','security_evidence',
 jsonb_build_object('principal_id','`+actor+`','session_ref','`+session+`','method','TOTP','decision','ALLOW','step_up_at',clock_timestamp()-interval '30 seconds')),
 'AUTH_PERMISSION_GRANTED','authz-policy-v1',clock_timestamp())`)
	exact := func() finance.CaptureReadback {
		t.Helper()
		v, err := financeCaptureReadbackTx(ctx, tx, actor, grant, session, auditID, attempt)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	if _, err := financeCaptureReadbackTx(ctx, tx, actor, grant, session, auditID, attempt); !errors.Is(err, finance.ErrOperatorNotGranted) {
		t.Fatalf("missing MFA verification audit: %v", err)
	}
	mustExec(t, tx, `INSERT INTO audit_records (id,actor_id,action,scope,resource_ref,new_state,reason,policy_version,occurred_at)
 VALUES('00000000-0000-0000-0000-0000000f4496','`+actor+`','finance.mfa.verify','apgic/finance-operations',
 'identity/`+actor+`','{"factor":"TOTP","verified":true}'::jsonb,'verified factor for `+session+`','finance-mfa-v1',clock_timestamp()-interval '30 seconds')`)
	if v := exact(); v.CaptureProof != "NOT_PROVEN" || v.ObservationStatus != "BANK_CONFIRMED_AT_OBSERVATION" || v.BankObservedConfirmedAt == nil || v.CapturedAt != nil {
		t.Fatalf("GetState painted as capture: %+v", v)
	}
	if _, err := financeCaptureReadbackTx(ctx, tx, actor, grant, "session:foreign", auditID, attempt); !errors.Is(err, finance.ErrOperatorNotGranted) {
		t.Fatalf("foreign session: %v", err)
	}
	withSavepoint(t, tx, func() {
		mustExec(t, tx, `UPDATE finance_operator_mfa_factors SET revoked_at=clock_timestamp() WHERE identity_id='`+actor+`'`)
		if _, err := financeCaptureReadbackTx(ctx, tx, actor, grant, session, auditID, attempt); !errors.Is(err, finance.ErrOperatorNotGranted) {
			t.Fatalf("revoked MFA: %v", err)
		}
	})
	withSavepoint(t, tx, func() {
		mustExec(t, tx, `INSERT INTO finance_operator_grant_revocations(id,grant_id,revoked_by,reason,revoked_at)
  VALUES('00000000-0000-0000-0000-0000000f4495','`+grant+`','test','synthetic',clock_timestamp())`)
		if _, err := financeCaptureReadbackTx(ctx, tx, actor, grant, session, auditID, attempt); !errors.Is(err, finance.ErrOperatorNotGranted) {
			t.Fatalf("revoked grant: %v", err)
		}
	})
	withSavepoint(t, tx, func() {
		mustExec(t, tx, `INSERT INTO bank_capture_notification_recovery(attempt_id,signed_payload)
  VALUES('`+attempt+`',convert_to('synthetic signed recovery fixture','UTF8'))`)
		if v := exact(); v.CaptureProof != "SIGNED_RECOVERY_QUEUED" || v.RecoveryReceivedAt == nil || v.CapturedAt != nil {
			t.Fatalf("queued signed proof promoted: %+v", v)
		}
	})
	withSavepoint(t, tx, func() {
		_, rawTail, _ := strings.Cut(string(raw), "UPDATE payment_attempts SET state='SUCCEEDED'")
		signedCapture, _, _ := strings.Cut("UPDATE payment_attempts SET state='SUCCEEDED'"+rawTail, "INSERT INTO consultation_sessions")
		signedCapture = strings.ReplaceAll(signedCapture, "00000000-0000-0000-0000-00000000d002", "00000000-0000-0000-0000-0000000f4498")
		signedCapture = strings.ReplaceAll(signedCapture, "now() + interval '6 minutes'", "clock_timestamp()")
		mustExec(t, tx, signedCapture)
		if v := exact(); v.CaptureProof != "SIGNED_CAPTURE_RECORDED" || v.CapturedAt == nil || v.ObservationStatus != "BANK_CONFIRMED_AT_OBSERVATION" {
			t.Fatalf("signed capture not proven: %+v", v)
		}
	})
	var paymentState string
	var economicEffects int
	if err := tx.QueryRowContext(ctx, "SELECT state,(SELECT count(*) FROM payment_effects WHERE attempt_id=$1) FROM payment_attempts WHERE id=$1", attempt).Scan(&paymentState, &economicEffects); err != nil || paymentState != "SENT" || economicEffects != 0 {
		t.Fatalf("readback executed money: %s %d %v", paymentState, economicEffects, err)
	}
	withSavepointExpectError(t, tx, func() error {
		_, err := tx.ExecContext(ctx, "UPDATE bank_capture_readback_schedule SET confirmed_at=now()+interval '1 hour' WHERE attempt_id=$1", attempt)
		return err
	})
	for _, name := range []string{"finance-refund-recovery", "finance-capture-recovery", "finance-bank-reference-recovery", "finance-payout-recovery", "finance-refund-readback", "finance-capture-readback", "finance-entitlement-recovery", "market-liquidity", "waitlist-availability", "waitlist-email"} {
		if _, err := tx.ExecContext(ctx, "INSERT INTO platform_worker_observations(component,observed_at,status,processed) VALUES($1,now(),'OK',1) ON CONFLICT(component) DO UPDATE SET observed_at=excluded.observed_at", name); err != nil {
			t.Fatalf("real component is not observable %s: %v", name, err)
		}
	}
	// The closed enumeration must reject arbitrary worker names.
	withSavepoint(t, tx, func() {
		if _, err := tx.ExecContext(ctx, "INSERT INTO platform_worker_observations VALUES('untrusted-worker',now(),'OK',1)"); err == nil {
			t.Fatal("unknown component admitted")
		}
	})
}

func seedPendingCaptureForReadback(t *testing.T, tx *sql.Tx) []byte {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "migrations", "ci_r4_finance_fixture.sql"))
	if err != nil {
		t.Fatal(err)
	}
	prefix, _, ok := strings.Cut(string(raw), "UPDATE payment_attempts SET state='SUCCEEDED'")
	if !ok {
		t.Fatal("synthetic fixture missing pending payment")
	}
	prefix = strings.ReplaceAll(prefix, "'SBP'", "'BANK_CARD'")
	prefix = strings.ReplaceAll(prefix, "ci-b/attempt-r4", "tbank/CI-terminal/123")
	prefix = strings.ReplaceAll(prefix, "now()", "(now()-interval '6 minutes')")
	// Original CI config was activated just now; an older attempt needs an
	// actually effective historical config and its own health snapshot.
	mustExec(t, tx, `INSERT INTO connector_instances(id,capability_class,provider_kind,status,config_ref)
      VALUES('00000000-0000-0000-0000-0000000f4498','PAYMENT_PROVIDER','TBANK','ACTIVE','secret://ci/missing-webhook');
      INSERT INTO payment_provider_config_versions(id,provider_instance_id,config_version,status,priority,manifest_version,
      certification_evidence_refs,jurisdiction_codes,currencies,method_codes,rail_codes,execution_owner,credential_version_ref,effective_from)
      SELECT '00000000-0000-0000-0000-0000000f4499','00000000-0000-0000-0000-0000000f4498',
      'capture-readback-ci-v1',status,priority,manifest_version,certification_evidence_refs,jurisdiction_codes,currencies,
      method_codes,rail_codes,execution_owner,credential_version_ref,now()-interval '1 day'
      FROM payment_provider_config_versions WHERE id='00000000-0000-0000-0000-00000000d102';
      INSERT INTO payment_provider_health_snapshots(id,provider_config_id,health,conversion_rate_bps,latency_p95_ms,
      provider_reported_fee_bps,reconciliation_pending_count,reconciliation_mismatch_count,guardrail_action,evidence_refs,observed_at)
      SELECT '00000000-0000-0000-0000-0000000f4409','00000000-0000-0000-0000-0000000f4499',
      health,conversion_rate_bps,latency_p95_ms,provider_reported_fee_bps,reconciliation_pending_count,
      reconciliation_mismatch_count,guardrail_action,evidence_refs,now()-interval '10 minutes'
      FROM payment_provider_health_snapshots WHERE id='00000000-0000-0000-0000-00000000d112'`)
	prefix = strings.ReplaceAll(prefix, "00000000-0000-0000-0000-00000000d102", "00000000-0000-0000-0000-0000000f4499")
	prefix = strings.ReplaceAll(prefix, "00000000-0000-0000-0000-00000000d112", "00000000-0000-0000-0000-0000000f4409")
	mustExec(t, tx, prefix)
	return raw
}
