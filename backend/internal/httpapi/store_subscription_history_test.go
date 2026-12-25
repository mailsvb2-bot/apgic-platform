package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/commerce"
)

type testSubscriptionHistoryStore struct {
	testFinanceStore
	owner string
	calls int
}

func (s *testSubscriptionHistoryStore) ReadStoreSubscriptionHistory(_ context.Context, owner, after string, limit int) (commerce.StoreSubscriptionHistory, error) {
	s.calls++
	s.owner = owner
	if after == "foreign" {
		return commerce.StoreSubscriptionHistory{}, commerce.ErrSubscriptionHistoryCursor
	}
	return commerce.StoreSubscriptionHistory{Scope: "EXTERNAL_STORE_SUBSCRIPTIONS", Items: []commerce.StoreSubscriptionItem{}, ObservedAt: time.Now()}, nil
}
func TestStoreSubscriptionHistoryRequiresTrustedOwner(t *testing.T) {
	key := []byte(strings.Repeat("x", 32))
	s := &testSubscriptionHistoryStore{}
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
		r := httptest.NewRequest(http.MethodGet, "/v1/finance/subscriptions"+query, nil)
		if auth {
			r.AddCookie(cookie)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		return rec
	}
	if rec := read(handler, "", false); rec.Code != http.StatusUnauthorized || s.calls != 0 {
		t.Fatal("anonymous subscription history accepted")
	}
	if rec := read(New(Options{Finance: s}), "", true); rec.Code != http.StatusServiceUnavailable || s.calls != 0 {
		t.Fatal("session configuration bypassed")
	}
	for _, q := range []string{"?identity_id=foreign", "?after=one&after=two", "?limit=%zz", "?limit=51"} {
		if rec := read(handler, q, true); rec.Code != http.StatusBadRequest || s.calls != 0 {
			t.Fatalf("invalid query %q reached owner: %d", q, rec.Code)
		}
	}
	if rec := read(handler, "?after=foreign", true); rec.Code != http.StatusNotFound || s.calls != 1 {
		t.Fatalf("foreign cursor: %d", rec.Code)
	}
	if rec := read(handler, "?limit=20", true); rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-store" || s.owner != owner || s.calls != 2 || !strings.Contains(rec.Body.String(), `"items":[]`) {
		t.Fatalf("valid page %d %s", rec.Code, rec.Body.String())
	}
}
