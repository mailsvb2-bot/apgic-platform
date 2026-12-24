package httpapi

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/academy"
)

type academyReviewScoreStub struct {
	academyStoreStub
	actor string
	score int
}

func (s *academyReviewScoreStub) AcademyEvaluateAttempt(actor, _, _ string, score int) (academy.Attempt, error) {
	s.calls++
	s.actor = actor
	s.score = score
	return academy.Attempt{}, academy.ErrDenied
}
func TestAcademySignedReviewRequiresExplicitScore(t *testing.T) {
	key := []byte(strings.Repeat("x", 48))
	sessions, err := newClientSessionManager(key, nil)
	if err != nil {
		t.Fatal(err)
	}
	actor := "11111111-1111-4111-8111-111111111111"
	cookie, err := sessions.issue(actor)
	if err != nil {
		t.Fatal(err)
	}
	store := &academyReviewScoreStub{}
	handler := New(Options{Academy: store, ClientSessionKey: key})
	path := "/v1/academy/attempts/22222222-2222-4222-8222-222222222222/evaluate"
	for _, tc := range []struct {
		body   string
		status int
	}{{`{"evidence_ref":"review/proof"}`, 400}, {`{"score":null,"evidence_ref":"review/proof"}`, 400}, {`{"score":0,"evidence_ref":"review/proof"}`, 403}} {
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(tc.body))
		req.AddCookie(cookie)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != tc.status {
			t.Fatalf("status=%d expected %d: %s", w.Code, tc.status, w.Body.String())
		}
	}
	if store.calls != 1 || store.actor != actor || store.score != 0 {
		t.Fatalf("missing/null score evaluated or identity changed: %+v", store)
	}
}
