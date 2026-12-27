package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/finance"
)

type captureReadbackTestStore struct {
	testFinanceOpsStore
	reads    int
	requests int
	failure  error
}

func (s *captureReadbackTestStore) FinanceCaptureReadback(_ context.Context, actor, grant, session, auditID, id string) (finance.CaptureReadback, error) {
	s.reads++
	if actor != s.operator || grant == "" || session == "" || auditID == "" || len(s.audits) == 0 {
		panic("missing exact authorization evidence")
	}
	return finance.CaptureReadback{OperatorIdentityID: actor, AttemptID: id, ObservedAt: time.Now(), CaptureProof: "NOT_PROVEN"}, s.failure
}
func TestFinanceCaptureReadbackRequiresExactMFA(t *testing.T) {
	now := time.Now().UTC()
	key := []byte(strings.Repeat("x", 32))
	const operator = "00000000-0000-4000-8000-0000000000b1"
	const foreign = "00000000-0000-4000-8000-0000000000b2"
	const path = "/v1/finance/operations/capture-attempts/00000000-0000-4000-8000-0000000000d1"
	store := &captureReadbackTestStore{testFinanceOpsStore: testFinanceOpsStore{operator: operator, factorActive: true}}
	handler := New(Options{ClientSessionKey: key, FinanceOperations: store, Now: func() time.Time { return now }})
	sessions, _ := newClientSessionManager(key, func() time.Time { return now })
	stepUps, _ := newStepUpManager(key, func() time.Time { return now })
	cookie, _ := sessions.issue(operator)
	stranger, _ := sessions.issue(foreign)
	probe := httptest.NewRequest(http.MethodGet, "/", nil)
	probe.AddCookie(cookie)
	_, ref, _ := sessions.identityAndReferenceFromRequest(probe)
	mfa, _ := stepUps.issue(operator, ref, "TOTP", now)
	otherMethod, _ := stepUps.issue(operator, ref, "PASSKEY", now)
	do := func(expected int, cookies ...*http.Cookie) {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		for _, c := range cookies {
			req.AddCookie(c)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != expected || rec.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("status %d expected %d: %s", rec.Code, expected, rec.Body)
		}
	}
	do(401)
	do(403, stranger)
	do(428, cookie)
	do(428, cookie, otherMethod)
	do(403, stranger, mfa)
	if store.reads != 0 {
		t.Fatal("unprivileged read")
	}
	do(200, cookie, mfa)
	store.failure = finance.ErrOperatorNotGranted
	do(403, cookie, mfa)
	store.failure = nil
	store.factorActive = false
	do(428, cookie, mfa)
	if store.reads != 2 {
		t.Fatalf("read count %d", store.reads)
	}
}

func (s *captureReadbackTestStore) RequestFinanceCaptureObservation(_ context.Context, actor, grant, session, auditID, id string) (finance.CaptureReadback, error) {
	s.requests++
	if actor != s.operator || grant == "" || session == "" || auditID == "" || len(s.audits) == 0 {
		panic("missing mutation authorization")
	}
	return finance.CaptureReadback{OperatorIdentityID: actor, AttemptID: id, ObservedAt: time.Now(), ObservationScheduleState: "SCHEDULED", CaptureProof: "NOT_PROVEN"}, s.failure
}
func TestFinanceCaptureObservationRequestExactOwnerAndMFA(t *testing.T) {
	now := time.Now().UTC()
	key := []byte(strings.Repeat("x", 32))
	const operator = "00000000-0000-4000-8000-0000000000b1"
	const path = "/v1/finance/operations/capture-attempts/00000000-0000-4000-8000-0000000000d1/observation"
	store := &captureReadbackTestStore{testFinanceOpsStore: testFinanceOpsStore{operator: operator, factorActive: true}}
	handler := New(Options{ClientSessionKey: key, FinanceOperations: store, Now: func() time.Time { return now }})
	sessions, _ := newClientSessionManager(key, func() time.Time { return now })
	steps, _ := newStepUpManager(key, func() time.Time { return now })
	cookie, _ := sessions.issue(operator)
	probe := httptest.NewRequest(http.MethodGet, "/", nil)
	probe.AddCookie(cookie)
	_, ref, _ := sessions.identityAndReferenceFromRequest(probe)
	mfa, _ := steps.issue(operator, ref, "TOTP", now)
	other, _ := steps.issue(operator, ref, "PASSKEY", now)
	do := func(expected int, owner, origin, body, fetchSite string, cookies ...*http.Cookie) {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "https://localhost"+path, strings.NewReader(body))
		req.Header.Set("X-Finance-Identity", owner)
		req.Header.Set("Origin", origin)
		req.Header.Set("Sec-Fetch-Site", fetchSite)
		for _, c := range cookies {
			req.AddCookie(c)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != expected {
			t.Fatalf("status %d expected %d %s", w.Code, expected, w.Body.String())
		}
	}
	do(401, operator, "", "", "")
	do(428, operator, "", "", "", cookie)
	do(428, operator, "", "", "", cookie, other)
	do(403, "", "", "", "", cookie, mfa)
	do(403, operator, "https://foreign.example", "", "", cookie, mfa)
	do(403, operator, "", "", "same-origin", cookie, mfa)
	do(400, operator, "", "{}", "", cookie, mfa)
	if store.requests != 0 {
		t.Fatal("unauthorized scheduling")
	}
	do(200, operator, "https://localhost", "", "same-origin", cookie, mfa)
	store.factorActive = false
	do(428, operator, "", "", "", cookie, mfa)
	if store.requests != 1 || store.reads != 0 {
		t.Fatal("wrong owner invoked")
	}
}
