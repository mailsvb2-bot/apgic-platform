package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/commerce"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/runtimepostgres"
)

type testSubscriptionHistoryStore struct {
	testFinanceStore
	owner      string
	calls      int
	wrongOwner bool
}

func (s *testSubscriptionHistoryStore) ReadStoreSubscriptionHistory(_ context.Context, owner, after string, limit int) (commerce.StoreSubscriptionHistory, error) {
	s.calls++
	s.owner = owner
	if after == "foreign" {
		return commerce.StoreSubscriptionHistory{}, commerce.ErrSubscriptionHistoryCursor
	}
	if s.wrongOwner {
		owner = "00000000-0000-4000-8000-000000000099"
	}
	return commerce.StoreSubscriptionHistory{IdentityID: owner, Scope: "EXTERNAL_STORE_SUBSCRIPTIONS", Items: []commerce.StoreSubscriptionItem{}, ObservedAt: time.Now()}, nil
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
	if rec := read(handler, "?limit=20", true); rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-store" || s.owner != owner || s.calls != 2 || !strings.Contains(rec.Body.String(), `"items":[]`) || !strings.Contains(rec.Body.String(), `"identity_id":"`+owner+`"`) {
		t.Fatalf("valid page %d %s", rec.Code, rec.Body.String())
	}
	s.wrongOwner = true
	if rec := read(handler, "", true); rec.Code != http.StatusServiceUnavailable || strings.Contains(rec.Body.String(), "00000000-0000-4000-8000-000000000099") {
		t.Fatalf("foreign owner projection was not rejected: %d %s", rec.Code, rec.Body.String())
	}
}

// Actual canonical signed HTTPS owner read over the isolated CI migration and
// store fixtures; no provider calls, payment writes, or production records.
func TestStoreSubscriptionHistorySignedPostgres(t *testing.T) {
	dsn := os.Getenv("APGIC_FINANCE_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("isolated migrated PostgreSQL required")
	}
	ctx := context.Background()
	store, err := runtimepostgres.Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	key := []byte(strings.Repeat("s", 32))
	manager, err := newClientSessionManager(key, time.Now)
	if err != nil {
		t.Fatal(err)
	}
	owner := "00000000-0000-0000-0000-00000000b003"
	foreign := "00000000-0000-0000-0000-00000000b002"
	entitlement := "00000000-0000-0000-0000-00000000a902"
	primary, err := manager.issue(owner)
	if err != nil {
		t.Fatal(err)
	}
	another, err := manager.issue(foreign)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewTLSServer(New(Options{Finance: store, ClientSessionKey: key}))
	defer server.Close()
	read := func(cookie *http.Cookie, query string, status int) commerce.StoreSubscriptionHistory {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+"/v1/finance/subscriptions"+query, nil)
		if err != nil {
			t.Fatal(err)
		}
		if cookie != nil {
			req.AddCookie(cookie)
		}
		res, err := server.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		if res.StatusCode != status || res.Header.Get("Cache-Control") != "no-store" {
			t.Fatalf("status %d expected %d", res.StatusCode, status)
		}
		var result commerce.StoreSubscriptionHistory
		if status == http.StatusOK {
			if err = json.NewDecoder(res.Body).Decode(&result); err != nil {
				t.Fatal(err)
			}
		}
		return result
	}
	own := read(primary, "", 200)
	if own.IdentityID != owner || own.Scope != "EXTERNAL_STORE_SUBSCRIPTIONS" || own.ObservedAt.IsZero() {
		t.Fatalf("owner snapshot invalid %+v", own)
	}
	found := false
	for _, item := range own.Items {
		if item.EntitlementID == entitlement {
			found = true
			if item.AccessAllowed || item.Management.BillingCancelledByAPGIC || item.PeriodEndKnown {
				t.Fatal("fixture rights or cancellation fabricated")
			}
		}
	}
	if !found {
		t.Fatal("canonical subscription was not returned")
	}
	second := read(another, "", 200)
	if second.IdentityID != foreign {
		t.Fatal("account switch retained previous owner")
	}
	for _, item := range second.Items {
		if item.EntitlementID == entitlement {
			t.Fatal("foreign subscription leaked")
		}
	}
	read(another, "?after="+entitlement, 404)
	read(nil, "", 401)
}
