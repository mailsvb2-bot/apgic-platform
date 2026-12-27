package httpapi

import (
	"context"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/finance"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type storeSubscriptionReadbackStore struct {
	testFinanceOpsStore
	reads   int
	failure error
}

func (s *storeSubscriptionReadbackStore) FinanceStoreSubscriptionReadback(_ context.Context, actor, grant, session, auditID, id string) (finance.StoreSubscriptionReadback, error) {
	s.reads++
	if actor != s.operator || grant == "" || session == "" || auditID == "" || len(s.audits) == 0 {
		panic("missing exact evidence")
	}
	return finance.StoreSubscriptionReadback{OperatorIdentityID: actor, EntitlementID: id, ObservedAt: time.Now()}, s.failure
}
func TestFinanceStoreSubscriptionReadbackRequiresExactTOTPAndOwner(t *testing.T) {
	now := time.Now().UTC()
	key := []byte(strings.Repeat("x", 32))
	const operator = "00000000-0000-4000-8000-0000000000b1"
	const foreign = "00000000-0000-4000-8000-0000000000b2"
	const path = "/v1/finance/operations/store-subscriptions/00000000-0000-4000-8000-0000000000d1"
	store := &storeSubscriptionReadbackStore{testFinanceOpsStore: testFinanceOpsStore{operator: operator, factorActive: true}}
	handler := New(Options{ClientSessionKey: key, FinanceOperations: store, Now: func() time.Time { return now }})
	sessions, _ := newClientSessionManager(key, func() time.Time { return now })
	stepUps, _ := newStepUpManager(key, func() time.Time { return now })
	user, _ := sessions.issue(operator)
	stranger, _ := sessions.issue(foreign)
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.AddCookie(user)
	_, ref, _ := sessions.identityAndReferenceFromRequest(req)
	mfa, _ := stepUps.issue(operator, ref, "TOTP", now)
	passkey, _ := stepUps.issue(operator, ref, "PASSKEY", now)
	call := func(target, expected string, status int, cookies ...*http.Cookie) {
		t.Helper()
		r := httptest.NewRequest(http.MethodGet, target, nil)
		r.Header.Set("X-Finance-Identity", expected)
		for _, c := range cookies {
			r.AddCookie(c)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != status || !strings.Contains(w.Header().Get("Cache-Control"), "no-store") {
			t.Fatalf("status %d expected %d: %s", w.Code, status, w.Body.String())
		}
	}
	call(path, operator, 401)
	call(path, foreign, 403, stranger)
	call(path, operator, 428, user)
	call(path, operator, 428, user, passkey)
	call(path, "", 403, user, mfa)
	call(path, foreign, 403, user, mfa)
	call(path+"?other="+foreign, operator, 400, user, mfa)
	if store.reads != 0 {
		t.Fatal("unprivileged exact read")
	}
	call(path, operator, 200, user, mfa)
	store.failure = finance.ErrOperatorNotGranted
	call(path, operator, 403, user, mfa)
	store.failure = nil
	store.factorActive = false
	call(path, operator, 428, user, mfa)
	if store.reads != 2 {
		t.Fatalf("reads %d", store.reads)
	}
}
