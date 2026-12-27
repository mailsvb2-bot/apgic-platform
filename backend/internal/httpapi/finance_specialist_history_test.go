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

type testSpecialistFinanceHistory struct {
	testFinanceStore
	seen  string
	calls int
}

func (s *testSpecialistFinanceHistory) ReadSpecialistFinanceHistory(_ context.Context, id, after string, limit int) (finance.SpecialistHistory, error) {
	s.calls++
	s.seen = id
	if after == "foreign" {
		return finance.SpecialistHistory{}, finance.ErrHistoryCursorNotOwned
	}
	return finance.SpecialistHistory{IdentityID: id, Scope: "SPECIALIST_CONSULTATIONS", ObservedAt: time.Now(), Items: []finance.SpecialistHistoryItem{}}, nil
}

func TestSpecialistFinanceHistoryRequiresSignedSessionAndValidPage(t *testing.T) {
	key := []byte(strings.Repeat("x", 32))
	s := &testSpecialistFinanceHistory{}
	h := New(Options{Finance: s, ClientSessionKey: key})
	sessions, err := newClientSessionManager(key, time.Now)
	if err != nil {
		t.Fatal(err)
	}
	owner := "00000000-0000-4000-8000-0000000000a2"
	cookie, err := sessions.issue(owner)
	if err != nil {
		t.Fatal(err)
	}
	read := func(handler http.Handler, query string, auth bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, "/v1/finance/specialist/orders"+query, nil)
		if auth {
			r.AddCookie(cookie)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, r)
		return rec
	}
	if rec := read(h, "", false); rec.Code != http.StatusUnauthorized || s.calls != 0 {
		t.Fatalf("anonymous reached store: %d %d", rec.Code, s.calls)
	}
	if rec := read(New(Options{Finance: s}), "", true); rec.Code != http.StatusServiceUnavailable || s.calls != 0 {
		t.Fatalf("unconfigured session reached store: %d %d", rec.Code, s.calls)
	}
	for _, query := range []string{"?limit=0", "?limit=%zz", "?limit=51", "?limit=abc", "?limit=1&limit=2", "?after=a&after=b", "?identity_id=foreign"} {
		if rec := read(h, query, true); rec.Code != http.StatusBadRequest || s.calls != 0 {
			t.Fatalf("invalid query %q reached store: %d %d", query, rec.Code, s.calls)
		}
	}
	mismatch := httptest.NewRequest(http.MethodGet, "/v1/finance/specialist/orders", nil)
	mismatch.AddCookie(cookie)
	mismatch.Header.Set("X-Finance-Identity", "00000000-0000-4000-8000-0000000000a3")
	mismatchResponse := httptest.NewRecorder()
	h.ServeHTTP(mismatchResponse, mismatch)
	if mismatchResponse.Code != 403 || s.calls != 0 {
		t.Fatalf("mismatched expected identity reached history owner")
	}
	if rec := read(h, "?after=foreign", true); rec.Code != http.StatusNotFound || s.calls != 1 {
		t.Fatalf("foreign cursor: %d %d", rec.Code, s.calls)
	}
	rec := read(h, "?limit=1", true)
	if rec.Code != http.StatusOK || s.seen != owner || s.calls != 2 || rec.Header().Get("Cache-Control") != "no-store" || !strings.Contains(rec.Body.String(), `"scope":"SPECIALIST_CONSULTATIONS"`) || !strings.Contains(rec.Body.String(), `"items":[]`) {
		t.Fatalf("signed seller page: %d %s", rec.Code, rec.Body.String())
	}
}

func (s *testSpecialistFinanceHistory) ReadSpecialistFinanceReport(_ context.Context, id, from, until string) (finance.SpecialistReport, error) {
	s.calls++
	s.seen = id
	if from == "2026-01-02" {
		return finance.SpecialistReport{}, finance.ErrReportTooLarge
	}
	return finance.SpecialistReport{IdentityID: id, Scope: "SPECIALIST_CONSULTATIONS", ObservedAt: time.Now(), FromDate: from, UntilDate: until, Items: []finance.SpecialistHistoryItem{}}, nil
}

func TestSpecialistFinanceReportSignedRangeAndOverflow(t *testing.T) {
	key := []byte(strings.Repeat("x", 32))
	s := &testSpecialistFinanceHistory{}
	h := New(Options{Finance: s, ClientSessionKey: key})
	sessions, err := newClientSessionManager(key, time.Now)
	if err != nil {
		t.Fatal(err)
	}
	owner := "00000000-0000-4000-8000-0000000000a2"
	cookie, err := sessions.issue(owner)
	if err != nil {
		t.Fatal(err)
	}
	read := func(query, expected string, auth bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, "/v1/finance/specialist/report"+query, nil)
		if auth {
			r.AddCookie(cookie)
		}
		if expected != "" {
			r.Header.Set("X-Finance-Identity", expected)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	valid := "?from=2026-01-01&until=2026-02-01"
	if r := read(valid, "", false); r.Code != 401 || s.calls != 0 {
		t.Fatal("unsigned report reached owner")
	}
	if r := read(valid, "foreign", true); r.Code != 403 || s.calls != 0 {
		t.Fatal("foreign expected identity reached owner")
	}
	for _, q := range []string{"", "?from=2026-01-01&from=2026-01-02&until=2026-02-01", "?from=2026-02-30&until=2026-03-01", "?from=2026-01-01&until=2028-01-01", valid + "&identity_id=foreign"} {
		if r := read(q, owner, true); r.Code != 400 || s.calls != 0 {
			t.Fatalf("invalid report %s: %d %d", q, r.Code, s.calls)
		}
	}
	if r := read("?from=2026-01-02&until=2026-02-01", owner, true); r.Code != 409 || strings.Contains(r.Body.String(), `"items"`) {
		t.Fatalf("partial report exported %d %s", r.Code, r.Body.String())
	}
	if r := read(valid, owner, true); r.Code != 200 || s.seen != owner || r.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("signed report %d %s", r.Code, r.Body.String())
	}
}
