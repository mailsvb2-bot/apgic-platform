package runtimepostgres

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base32"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	execCommand "os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/finance"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/httpapi"
)

type eventRefundOperatorFixture struct {
	browserOwner         *eventRefundOperatorFixture
	browserState         string
	t                    *testing.T
	store                *Checker
	actor, grant, secret string
	api                  http.Handler
	session, step        *http.Cookie
	key                  []byte
	mfaKey               FinanceMFAKey
}

func newEventRefundOperator(t *testing.T, store *Checker, actor string) *eventRefundOperatorFixture {
	t.Helper()
	ctx := context.Background()
	f := &eventRefundOperatorFixture{t: t, store: store, actor: actor, key: []byte(strings.Repeat("r", 48))}
	for i := range f.mfaKey {
		f.mfaKey[i] = byte(i + 1)
	}
	var e error
	f.grant, e = store.GrantFinanceOperator(ctx, actor, "synthetic/approval", "isolated-event-refund", time.Now().UTC())
	if e != nil {
		t.Fatal(e)
	}
	provisionedAt := time.Now().UTC()
	f.secret, e = store.ProvisionFinanceMFA(ctx, actor, "synthetic/approval", "isolated-factor", f.mfaKey, provisionedAt)
	if e != nil {
		t.Fatal(e)
	}
	// Signed step-up cookie timestamps have whole-second precision. Wait for
	// an actual later clock second after controlled enrollment; do not loosen
	// the current-factor fence or fabricate a timestamp.
	time.Sleep(time.Until(provisionedAt.Truncate(time.Second).Add(time.Second)) + 10*time.Millisecond)
	f.api = httpapi.New(httpapi.Options{ClientSessionKey: f.key, FinanceOperations: store, FinanceMFA: store, FinanceMFAKey: f.mfaKey, ClientPersonal: store, Specialists: store, Organizations: store})
	f.session = f.signedCookie(actor)
	return f
}
func (f *eventRefundOperatorFixture) signedCookie(actor string) *http.Cookie {
	f.t.Helper()
	nonce, e := academyID()
	if e != nil {
		f.t.Fatal(e)
	}
	payload := base64.RawURLEncoding.EncodeToString([]byte(actor + "|" + nonce + "|" + strconv.FormatInt(time.Now().Add(time.Hour).Unix(), 10)))
	data := "v2." + payload
	mac := hmac.New(sha256.New, f.key)
	_, _ = mac.Write([]byte(data))
	return &http.Cookie{Name: "__Host-apgic_session", Value: data + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))}
}
func (f *eventRefundOperatorFixture) verify() {
	f.t.Helper()
	secret, e := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(f.secret)
	if e != nil {
		f.t.Fatal(e)
	}
	code := financeMFACode(secret, time.Now().Unix()/30)
	req := httptest.NewRequest(http.MethodPost, "https://localhost/v1/finance/mfa/verify", strings.NewReader(`{"code":"`+code+`"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-APGIC-MFA", "totp-v1")
	req.AddCookie(f.session)
	w := httptest.NewRecorder()
	f.api.ServeHTTP(w, req)
	if w.Code != 204 {
		f.t.Fatalf("actual TOTP %d %s", w.Code, w.Body.String())
	}
	for _, cookie := range w.Result().Cookies() {
		f.step = cookie
	}
	if f.step == nil {
		f.t.Fatal("no step-up cookie")
	}
}
func (f *eventRefundOperatorFixture) read(refund, expected string, want int, cookies ...*http.Cookie) finance.LiveEventRefundReadback {
	f.t.Helper()
	req := httptest.NewRequest(http.MethodGet, "https://localhost/v1/finance/operations/live-event-refunds/"+refund, nil)
	req.Header.Set("X-Finance-Identity", expected)
	for _, cookie := range cookies {
		req.AddCookie(cookie)
	}
	w := httptest.NewRecorder()
	f.api.ServeHTTP(w, req)
	if w.Code != want || !strings.Contains(w.Header().Get("Cache-Control"), "no-store") {
		f.t.Fatalf("refund status %d want %d %s", w.Code, want, w.Body.String())
	}
	var result finance.LiveEventRefundReadback
	if want == 200 {
		if e := json.Unmarshal(w.Body.Bytes(), &result); e != nil {
			f.t.Fatal(e)
		}
	}
	return result
}
func (f *eventRefundOperatorFixture) assert(refund, order, attempt, event, hold, status, proof, obs string, amount int64) {
	f.t.Helper()
	r := f.read(refund, f.actor, 200, f.session, f.step)
	if r.OperatorIdentityID != f.actor || r.RefundID != refund || r.OrderID != order || r.AttemptID != attempt || r.EventID != event || r.HoldID != hold || r.RefundState != status || r.RefundProof != proof || r.ObservationStatus != obs || r.AmountMinor != amount || r.CapturedMinor == nil || *r.CapturedMinor != amount {
		f.t.Fatalf("exact refund mismatch %+v", r)
	}
	if proof == "SIGNED_REFUND_RECORDED" {
		if r.VerifiedRefundMinor == nil || *r.VerifiedRefundMinor != amount || r.VerifiedRefundAt == nil {
			f.t.Fatalf("signed refund missing %+v", r)
		}
	} else if r.VerifiedRefundMinor != nil || r.VerifiedRefundAt != nil {
		f.t.Fatalf("unproven refund represented as money %+v", r)
	}
	if (obs == "BANK_REFUNDED_AT_OBSERVATION") != (r.BankObservedRefundedAt != nil) {
		f.t.Fatalf("observation mixed %+v", r)
	}
	if proof == "SIGNED_RECOVERY_QUEUED" && r.RecoveryReceivedAt == nil {
		f.t.Fatal("recovery receipt missing")
	}
}
func (f *eventRefundOperatorFixture) browser(refund, foreign, phase, admin string) {
	f.t.Helper()
	if os.Getenv("APGIC_RUN_REFUND_OPERATOR_BROWSER") != "1" {
		return
	}
	// The production platform has a single owner. Use its already established
	// synthetic admin identity, with one real TOTP session across viewports
	// and later exact historical readback, not a second platform administrator.
	if f.browserOwner == nil {
		f.browserOwner = newEventRefundOperator(f.t, f.store, admin)
		f.browserState = filepath.Join(f.t.TempDir(), "signed-browser-state.json")
	}
	b := f.browserOwner
	users := []map[string]string{{"identity": b.actor, "cookie": b.session.Name + "=" + b.session.Value, "secret": b.secret}}
	server := httptest.NewServer(f.api)
	defer server.Close()
	data, _ := json.Marshal(users)
	stranger := f.signedCookie(foreign)
	harness, e := filepath.Abs("../../../apps/web/e2e/live-event-refund-operator-real.mjs")
	if e != nil {
		f.t.Fatal(e)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := execCommand.CommandContext(ctx, "node", harness)
	cmd.Env = append(os.Environ(), "APGIC_REFUND_OPERATOR_ORIGIN="+server.URL, "APGIC_REFUND_OPERATOR_USERS="+string(data), "APGIC_REFUND_OPERATOR_ID="+refund, "APGIC_REFUND_OPERATOR_FOREIGN="+stranger.Name+"="+stranger.Value, "APGIC_REFUND_OPERATOR_FOREIGN_ID="+foreign, "APGIC_REFUND_OPERATOR_PHASE="+phase, "APGIC_REFUND_OPERATOR_STATE="+f.browserState)
	output, e := cmd.CombinedOutput()
	if e != nil {
		f.t.Fatalf("actual signed refund operator journey: %v %s", e, output)
	}
	f.t.Logf("%s", output)
}
