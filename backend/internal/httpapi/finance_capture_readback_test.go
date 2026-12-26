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
	reads   int
	failure error
}

func (s *captureReadbackTestStore) FinanceCaptureReadback(_ context.Context, actor, grant, session, auditID, id string) (finance.CaptureReadback, error) {
	s.reads++
	if actor != s.operator || grant == "" || session == "" || auditID == "" || len(s.audits) == 0 {
		panic("missing exact authorization evidence")
	}
	return finance.CaptureReadback{AttemptID: id, ObservedAt: time.Now(), CaptureProof: "NOT_PROVEN"}, s.failure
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
