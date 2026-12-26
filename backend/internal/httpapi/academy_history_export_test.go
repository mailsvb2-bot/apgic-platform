package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/academy"
)

type academyExportStub struct {
	academyStoreStub
	calls      int
	actor      string
	problem    error
	incomplete bool
}

func (s *academyExportStub) AcademyLearningHistoryExport(_ context.Context, actor string) (academy.LearningHistoryExport, error) {
	s.calls++
	s.actor = actor
	return academy.LearningHistoryExport{SchemaVersion: academy.LearningHistoryVersion, IdentityID: actor, GeneratedAt: time.Now().UTC(), Complete: !s.incomplete, Enrollments: []academy.LearningHistoryRecord{{Enrollment: academy.Enrollment{ID: "00000000-0000-0000-0000-000000000022"}, Attempts: []academy.Attempt{{ID: "00000000-0000-0000-0000-000000000033", EnrollmentID: "00000000-0000-0000-0000-000000000022", Result: "PASSED"}}}}}, s.problem
}
func TestAcademyHistoryExportSignedIdentity(t *testing.T) {
	key := []byte(strings.Repeat("x", 48))
	store := &academyExportStub{}
	handler := New(Options{Academy: store, ClientSessionKey: key})
	path := "/v1/academy/me/history/export"
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
	if w.Code != 401 || store.calls != 0 {
		t.Fatal("unauthenticated export allowed")
	}
	sessions, err := newClientSessionManager(key, nil)
	if err != nil {
		t.Fatal(err)
	}
	const actor = "00000000-0000-0000-0000-00000000b001"
	cookie, err := sessions.issue(actor)
	if err != nil {
		t.Fatal(err)
	}
	read := func(expected string, want int) string {
		r := httptest.NewRequest(http.MethodGet, path, nil)
		r.AddCookie(cookie)
		if expected != "" {
			r.Header.Set("X-Academy-History-Identity", expected)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("export %d want %d %s", w.Code, want, w.Body.String())
		}
		if w.Header().Get("Cache-Control") != "private, no-store" {
			t.Fatal("export cacheable")
		}
		if want == 200 && !strings.Contains(w.Header().Get("Content-Disposition"), "attachment;") {
			t.Fatal("no attachment")
		}
		if want != 200 && w.Header().Get("Content-Disposition") != "" {
			t.Fatal("partial or denied download produced file")
		}
		return w.Body.String()
	}
	read("00000000-0000-0000-0000-00000000b002", 403)
	if store.calls != 0 {
		t.Fatal("foreign header reached owner")
	}
	body := read(actor, 200)
	if store.calls != 1 || store.actor != actor || !strings.Contains(body, "academy-learning-export-v1") || !strings.Contains(body, `"complete":true`) || !strings.Contains(body, `"PASSED"`) || strings.Contains(body, "response_text") {
		t.Fatalf("unsafe export response: %s", body)
	}
	store.problem = academy.ErrLearningHistoryTooLarge
	read(actor, 413)
	store.problem = nil
	store.incomplete = true
	read(actor, 503)
}
