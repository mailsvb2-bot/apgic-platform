package runtimepostgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/finance"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/httpapi"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/payments"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestSignedCaptureObservationRequestAndWorker(t *testing.T) {
	dsn := os.Getenv("APGIC_CAPTURE_OBSERVATION_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("isolated fixture required")
	}
	ctx := context.Background()
	store, err := Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	seedPendingCaptureForReadback(t, tx)
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	const attempt = "00000000-0000-0000-0000-0000000f4470"
	const operator = "00000000-0000-0000-0000-00000000b001"
	const foreign = "00000000-0000-0000-0000-00000000b002"
	f := newEventRefundOperator(t, store, operator)
	count := func(q string) int {
		t.Helper()
		var n int
		if e := store.db.QueryRowContext(ctx, q).Scan(&n); e != nil {
			t.Fatal(e)
		}
		return n
	}
	ledgerBefore := count("SELECT count(*) FROM ledger_entries")
	effectsBefore := count("SELECT count(*) FROM payment_effects")
	attemptsBefore := count("SELECT count(*) FROM payment_attempts")
	call := func(method, id, expected, origin string, want int, cookies ...*http.Cookie) finance.CaptureReadback {
		t.Helper()
		path := "https://localhost/v1/finance/operations/capture-attempts/" + id
		if method == http.MethodPost {
			path += "/observation"
		}
		req := httptest.NewRequest(method, path, nil)
		req.Header.Set("X-Finance-Identity", expected)
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		for _, cookie := range cookies {
			req.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		f.api.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("status %d want %d %s", w.Code, want, w.Body.String())
		}
		var result finance.CaptureReadback
		if want == 200 {
			if e := json.Unmarshal(w.Body.Bytes(), &result); e != nil {
				t.Fatal(e)
			}
		}
		return result
	}
	call(http.MethodPost, attempt, operator, "", 401)
	call(http.MethodPost, attempt, operator, "", 428, f.session)
	f.verify()
	call(http.MethodPost, attempt, operator, "https://foreign.example", 403, f.session, f.step)
	call(http.MethodPost, attempt, foreign, "", 403, f.session, f.step)
	call(http.MethodPost, attempt, operator, "", 403, f.signedCookie(foreign), f.step)
	call(http.MethodPost, "00000000-0000-4000-8000-000000000001", operator, "", 404, f.session, f.step)
	if count("SELECT count(*) FROM bank_capture_readback_schedule") != 0 {
		t.Fatal("wrong request seeded")
	}
	first := call(http.MethodGet, attempt, operator, "", 200, f.session, f.step)
	if first.ObservationScheduleState != "ELIGIBLE" || first.CaptureProof != "NOT_PROVEN" || first.ObservationAttempts != 0 {
		t.Fatalf("initial %+v", first)
	}
	// Actual Web path can seed the same durable row before replay checks.
	if os.Getenv("APGIC_RUN_CAPTURE_OBSERVATION_BROWSER") == "1" {
		runCaptureObservationBrowser(t, store, f, foreign, attempt)
	}
	queued := call(http.MethodPost, attempt, operator, "", 200, f.session, f.step)
	if queued.ObservationScheduleState != "SCHEDULED" || queued.ObservationAttempts != 0 || queued.RetryAfter == nil {
		t.Fatalf("queued %+v", queued)
	}
	again := call(http.MethodPost, attempt, operator, "", 200, f.session, f.step)
	if again.LastOperatorRequestOutcome != "ALREADY_SCHEDULED" || again.LastOperatorRequestAt == nil || again.RetryAfter == nil || !again.RetryAfter.Equal(*queued.RetryAfter) || count("SELECT count(*) FROM bank_capture_readback_schedule") != 1 {
		t.Fatal("replay reset schedule")
	}
	calls := 0
	resolver := func(_ context.Context, order, id, terminal string) (bankCaptureReadback, error) {
		if order != financeTestOrderID || id != attempt || terminal != "CI-terminal" {
			t.Fatal("wrong bank owner")
		}
		return captureMock(func(_ context.Context, want payments.TBankCaptureExpectation) (payments.TBankCapturedEvent, error) {
			calls++
			if want.OrderID != order || want.PaymentID != "123" || want.AmountMinor != 20000 {
				t.Fatal("foreign bank evidence")
			}
			return payments.TBankCapturedEvent{OrderID: want.OrderID, PaymentID: want.PaymentID, AmountMinor: want.AmountMinor, ProviderStatus: "CONFIRMED"}, nil
		}), nil
	}
	if n, e := observeUnconfirmedBankCaptures(ctx, store.db, 1, resolver); n != 1 || e != nil || calls != 1 {
		t.Fatalf("worker n=%d calls=%d %v", n, calls, e)
	}
	confirmed := call(http.MethodGet, attempt, operator, "", 200, f.session, f.step)
	if confirmed.LastOperatorRequestOutcome != "ALREADY_SCHEDULED" || confirmed.ObservationScheduleState != "NOT_ELIGIBLE" || confirmed.CaptureProof != "NOT_PROVEN" || confirmed.ObservationStatus != "BANK_CONFIRMED_AT_OBSERVATION" || confirmed.BankObservedConfirmedAt == nil || confirmed.CapturedAt != nil || confirmed.ObservationAttempts != 1 {
		t.Fatalf("confirmed %+v", confirmed)
	}
	noRetry := call(http.MethodPost, attempt, operator, "", 200, f.session, f.step)
	if noRetry.LastOperatorRequestOutcome != "NOT_ELIGIBLE" || noRetry.ObservationAttempts != 1 || noRetry.ObservationScheduleState != "NOT_ELIGIBLE" {
		t.Fatal("confirmed retry reenabled")
	}
	if n, e := observeUnconfirmedBankCaptures(ctx, store.db, 1, resolver); n != 0 || e != nil || calls != 1 {
		t.Fatal("duplicate bank read")
	}
	var state string
	var confirmedAt sql.NullTime
	if e := store.db.QueryRowContext(ctx, "SELECT p.state,q.confirmed_at FROM payment_attempts p JOIN bank_capture_readback_schedule q ON q.attempt_id=p.id WHERE p.id=$1", attempt).Scan(&state, &confirmedAt); e != nil || state != "SENT" || !confirmedAt.Valid {
		t.Fatalf("state %s %v", state, e)
	}
	if count("SELECT count(*) FROM audit_records WHERE action='finance.capture.observation.requested' AND new_state->>'outcome'='SCHEDULE_CREATED'") != 1 {
		t.Fatal("exact schedule creation audit missing or duplicated")
	}
	if count("SELECT count(*) FROM ledger_entries") != ledgerBefore || count("SELECT count(*) FROM payment_effects") != effectsBefore || count("SELECT count(*) FROM payment_attempts") != attemptsBefore {
		t.Fatal("read-only request created economic effects")
	}
	if e := store.RevokeFinanceMFA(ctx, operator, "synthetic/approval", "revoke diagnostic", time.Now().UTC()); e != nil {
		t.Fatal(e)
	}
	call(http.MethodPost, attempt, operator, "", 428, f.session, f.step)
	if e := store.RevokeFinanceOperator(ctx, f.grant, "synthetic/approval", "revoke diagnostic", time.Now().UTC()); e != nil {
		t.Fatal(e)
	}
	call(http.MethodPost, attempt, operator, "", 403, f.session, f.step)
}

func runCaptureObservationBrowser(t *testing.T, store *Checker, f *eventRefundOperatorFixture, foreign, attempt string) {
	t.Helper()
	if err := store.SetPlatformAdminGrant(context.Background(), f.actor, "ci-operator", "capture readback fixture", false); err != nil {
		t.Fatal(err)
	}
	api := httpapi.New(httpapi.Options{Finance: store, FinanceOperations: store, FinanceMFA: store, FinanceMFAKey: f.mfaKey, ClientSessionKey: f.key, ClientPersonal: store, Specialists: store, Organizations: store})
	server := httptest.NewServer(api)
	defer server.Close()
	value := func(c *http.Cookie) string { return c.Name + "=" + c.Value }
	data, _ := json.Marshal(map[string]string{"actor": f.actor, "session": value(f.session), "step": value(f.step), "foreign": value(f.signedCookie(foreign)), "attempt": attempt})
	harness, e := filepath.Abs("../../../apps/web/e2e/capture-observation-real.mjs")
	if e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", harness)
	cmd.Env = append(os.Environ(), "APGIC_CAPTURE_OBSERVATION_ORIGIN="+server.URL, "APGIC_CAPTURE_OBSERVATION_DATA="+string(data))
	output, e := cmd.CombinedOutput()
	if e != nil {
		t.Fatalf("actual capture schedule browser %v %s", e, output)
	}
	t.Logf("%s", output)
}
