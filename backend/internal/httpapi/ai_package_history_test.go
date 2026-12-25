package httpapi

import (
	"context"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/commerce"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type testAIPackageHistoryStore struct {
	testFinanceStore
	owner         string
	calls         int
	foreignResult bool
}

func (s *testAIPackageHistoryStore) ReadAIPackageHistory(_ context.Context, owner, after string, limit int) (commerce.AIPackageHistory, error) {
	s.calls++
	s.owner = owner
	if after == "foreign" {
		return commerce.AIPackageHistory{}, commerce.ErrAIPackageHistoryCursor
	}
	if s.foreignResult {
		owner = "00000000-0000-4000-8000-000000000099"
	}
	return commerce.AIPackageHistory{Scope: "VERIFIED_AI_SESSION_PACKAGES", IdentityID: owner, CheckoutState: commerce.AIPackageCheckoutUnavailable, Items: []commerce.AIPackageItem{}, ObservedAt: time.Now()}, nil
}
func TestAIPackageHistoryRequiresTrustedOwner(t *testing.T) {
	key := []byte(strings.Repeat("x", 32))
	s := &testAIPackageHistoryStore{}
	handler := New(Options{Finance: s, ClientSessionKey: key})
	manager, err := newClientSessionManager(key, time.Now)
	if err != nil {
		t.Fatal(err)
	}
	owner := "00000000-0000-4000-8000-000000000001"
	cookie, err := manager.issue(owner)
	if err != nil {
		t.Fatal(err)
	}
	read := func(h http.Handler, query string, auth bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, "/v1/finance/ai-packages"+query, nil)
		if auth {
			r.AddCookie(cookie)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		return rec
	}
	if rec := read(handler, "", false); rec.Code != 401 || s.calls != 0 {
		t.Fatal("anonymous package read")
	}
	if rec := read(New(Options{Finance: s}), "", true); rec.Code != 503 || s.calls != 0 {
		t.Fatal("unconfigured session bypass")
	}
	for _, q := range []string{"?identity_id=foreign", "?after=one&after=two", "?limit=%zz", "?limit=51"} {
		if rec := read(handler, q, true); rec.Code != 400 || s.calls != 0 {
			t.Fatalf("invalid query %q reached owner: %d", q, rec.Code)
		}
	}
	if rec := read(handler, "?after=foreign", true); rec.Code != 404 || s.calls != 1 {
		t.Fatalf("foreign cursor: %d", rec.Code)
	}
	if rec := read(handler, "?limit=20", true); rec.Code != 200 || rec.Header().Get("Cache-Control") != "no-store" || s.owner != owner || s.calls != 2 || !strings.Contains(rec.Body.String(), `"items":[]`) {
		t.Fatalf("valid page %d %s", rec.Code, rec.Body.String())
	}
	s.foreignResult = true
	if rec := read(handler, "", true); rec.Code != 503 || strings.Contains(rec.Body.String(), "00000000-0000-4000-8000-000000000099") {
		t.Fatalf("foreign adapter result leaked: %d %s", rec.Code, rec.Body.String())
	}
}
