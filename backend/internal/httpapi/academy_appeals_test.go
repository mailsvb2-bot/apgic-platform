package httpapi

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/academy"
)

type academyAppealStub struct {
	academyStoreStub
	calls int
	actor string
}

func (s *academyAppealStub) AcademySubmitAppeal(actor, attempt, reason string) (academy.Appeal, error) {
	s.calls++
	s.actor = actor
	return academy.Appeal{ID: attempt, AttemptID: attempt, Reason: reason, State: "SUBMITTED"}, nil
}

func (s *academyAppealStub) AcademyMyAppeals(actor string) ([]academy.Appeal, error) {
	s.calls++
	s.actor = actor
	return []academy.Appeal{}, nil
}

func (s *academyAppealStub) AcademyAppealReviewQueue(actor string) ([]academy.AppealReviewWork, error) {
	s.calls++
	s.actor = actor
	return []academy.AppealReviewWork{}, nil
}
func (s *academyAppealStub) AcademyReviewAppealReceipt(actor, appealID, decision, evidence string) (academy.AppealReviewReceipt, error) {
	s.calls++
	s.actor = actor
	if decision != "UNDER_REVIEW" && evidence == "" {
		return academy.AppealReviewReceipt{}, academy.ErrInvalid
	}
	return academy.AppealReviewReceipt{ID: appealID, State: decision}, nil
}

func TestAcademyAppealsRequireSignedLearner(t *testing.T) {
	key := []byte(strings.Repeat("y", 48))
	store := &academyAppealStub{}
	handler := New(Options{Academy: store, ClientSessionKey: key})
	path := "/v1/academy/attempts/00000000-0000-0000-0000-000000000011/appeals"
	body := `{"reason":"Оценка выставлена ошибочно, прошу пересмотр."}`
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodPost, path, strings.NewReader(body)))
	if w.Code != http.StatusUnauthorized || store.calls != 0 {
		t.Fatalf("anonymous appeal reached store: %d", w.Code)
	}
	sessions, err := newClientSessionManager(key, nil)
	if err != nil {
		t.Fatal(err)
	}
	cookie, err := sessions.issue("00000000-0000-0000-0000-00000000b001")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		method string
		path   string
		body   string
		status int
	}{
		{method: http.MethodPost, path: "/v1/academy/attempts/wrong/appeals", body: body, status: http.StatusBadRequest},
		{method: http.MethodPost, path: path, body: body, status: http.StatusCreated},
		{method: http.MethodGet, path: "/v1/academy/me/appeals", status: http.StatusOK},
		{method: http.MethodGet, path: "/v1/academy/review/appeals", status: http.StatusOK},
		{method: http.MethodPost, path: "/v1/academy/review/appeals/invalid", body: `{"decision":"UNDER_REVIEW"}`, status: http.StatusBadRequest},
		{method: http.MethodPost, path: "/v1/academy/review/appeals/00000000-0000-0000-0000-000000000012", body: `{"decision":"UNDER_REVIEW"}`, status: http.StatusOK},
	} {
		req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
		req.AddCookie(cookie)
		w = httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != tc.status {
			t.Fatalf("unexpected %s %s status %d: %s", tc.method, tc.path, w.Code, w.Body.String())
		}
	}
	if store.calls != 4 || store.actor != "00000000-0000-0000-0000-00000000b001" {
		t.Fatalf("signed appeal was not bound to learner")
	}
}

type academyAppealPageStub struct {
	academyAppealStub
	after string
}

func (s *academyAppealPageStub) AcademyAppealReviewPage(actor, after string) ([]academy.AppealReviewWork, string, error) {
	s.calls++
	s.actor = actor
	s.after = after
	return []academy.AppealReviewWork{}, "", nil
}
func (s *academyAppealPageStub) AcademyReviewAppealReceiptExpected(actor, id, attempt, decision, evidence string) (academy.AppealReviewReceipt, error) {
	return academy.AppealReviewReceipt{}, academy.ErrUnavailable
}
func (s *academyAppealPageStub) AcademyReadAppealReviewReceipt(actor, id string) (academy.AppealReviewReceipt, error) {
	return academy.AppealReviewReceipt{}, academy.ErrUnavailable
}
func TestAcademyAppealContinuationUsesSignedQueue(t *testing.T) {
	key := []byte(strings.Repeat("q", 48))
	store := &academyAppealPageStub{}
	handler := New(Options{Academy: store, ClientSessionKey: key})
	sessions, err := newClientSessionManager(key, nil)
	if err != nil {
		t.Fatal(err)
	}
	actor := "00000000-0000-0000-0000-00000000b001"
	cookie, err := sessions.issue(actor)
	if err != nil {
		t.Fatal(err)
	}
	path := "/v1/academy/review/appeals/confirmed-owner"
	after := "SUBMITTED:00000000-0000-0000-0000-000000000012"
	for _, tc := range []struct {
		query, expected string
		status          int
		calls           int
	}{
		{"", "", 200, 1}, {"?after=" + after, actor, 200, 2}, {"?after=" + after, "", 403, 2}, {"?after=" + after, "foreign", 403, 2}, {"?after=" + after + "&after=" + after, actor, 400, 2}, {"?ignored=value", actor, 400, 2},
	} {
		r := httptest.NewRequest("GET", path+tc.query, nil)
		r.AddCookie(cookie)
		if tc.expected != "" {
			r.Header.Set("X-Academy-Identity", tc.expected)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != tc.status || store.calls != tc.calls {
			t.Fatalf("%s status:%d calls:%d", tc.query, w.Code, store.calls)
		}
	}
	if store.actor != actor || store.after != after {
		t.Fatal("wrong queue continuation")
	}
}
