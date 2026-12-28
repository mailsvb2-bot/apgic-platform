package httpapi

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/academy"
)

type academyCertificatesStub struct {
	academyStoreStub
	calls int
	actor string
}

func (s *academyCertificatesStub) AcademyMyCertificates(actor string) ([]academy.LearnerCertificate, error) {
	s.calls++
	s.actor = actor
	return []academy.LearnerCertificate{{
		ID:                     "owned-certificate",
		State:                  "ACTIVE",
		LearningAccessState:    "REVOKED",
		VerificationURL:        "/v1/academy/certificates/verify/opaque-test-token",
		EvidenceCandidateState: academy.EvidenceCandidateStatus,
	}}, nil
}

func TestAcademyMyCertificatesRequiresSignedLearner(t *testing.T) {
	key := []byte(strings.Repeat("c", 48))
	store := &academyCertificatesStub{}
	handler := New(Options{Academy: store, ClientSessionKey: key})
	path := "/v1/academy/me/certificates"

	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
	if w.Code != http.StatusUnauthorized || store.calls != 0 {
		t.Fatalf("unsigned certificate history reached owner: status=%d calls=%d", w.Code, store.calls)
	}
	sessions, err := newClientSessionManager(key, nil)
	if err != nil {
		t.Fatal(err)
	}
	cookie, err := sessions.issue("00000000-0000-0000-0000-00000000b003")
	if err != nil {
		t.Fatal(err)
	}
	w = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.AddCookie(cookie)
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK || store.calls != 1 || store.actor != "00000000-0000-0000-0000-00000000b003" {
		t.Fatalf("signed learner not bound: status=%d calls=%d actor=%s", w.Code, store.calls, store.actor)
	}
	if w.Header().Get("Cache-Control") != "private, no-store" ||
		!strings.Contains(w.Body.String(), "learning_access_state") ||
		!strings.Contains(w.Body.String(), "REVOKED") ||
		strings.Contains(w.Body.String(), "response_text") {
		t.Fatalf("certificate readback disclosed private data or lost state: %s", w.Body.String())
	}
}

type academyPagedCertificateStub struct {
	academyStoreStub
	calls        int
	actor, after string
	limit        int
}

func (s *academyPagedCertificateStub) AcademyMyCertificatePage(actor, after string, limit int) (academy.LearnerCertificatePage, error) {
	s.calls++
	s.actor, s.after, s.limit = actor, after, limit
	return academy.LearnerCertificatePage{IdentityID: actor, Certificates: []academy.LearnerCertificate{}}, nil
}

func TestAcademyCertificateContinuationBindsSignedOwner(t *testing.T) {
	key := []byte(strings.Repeat("c", 48))
	store := &academyPagedCertificateStub{}
	handler := New(Options{Academy: store, ClientSessionKey: key})
	sessions, err := newClientSessionManager(key, nil)
	if err != nil {
		t.Fatal(err)
	}
	actor := "00000000-0000-0000-0000-00000000b003"
	after := "00000000-0000-0000-0000-00000000c001"
	cookie, err := sessions.issue(actor)
	if err != nil {
		t.Fatal(err)
	}
	request := func(query, expected string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/v1/academy/me/certificates"+query, nil)
		req.AddCookie(cookie)
		req.Header.Set("X-Academy-Identity", expected)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		return w
	}
	for _, requestCase := range []struct {
		query, owner string
		status       int
	}{
		{"?after=" + after, "", http.StatusForbidden},
		{"?after=" + after, after, http.StatusForbidden},
		{"?after=invalid", actor, http.StatusBadRequest},
		{"?limit=101", actor, http.StatusBadRequest},
		{"?limit=20&limit=2", actor, http.StatusBadRequest},
	} {
		w := request(requestCase.query, requestCase.owner)
		if w.Code != requestCase.status || store.calls != 0 {
			t.Fatalf("invalid continuation reached the owner: status=%d calls=%d", w.Code, store.calls)
		}
	}
	w := request("?limit=20&after="+after, actor)
	if w.Code != http.StatusOK || store.calls != 1 || store.actor != actor || store.after != after || store.limit != 20 ||
		!strings.Contains(w.Body.String(), actor) || w.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("continuation did not retain signed scope: status=%d body=%s", w.Code, w.Body.String())
	}
}
