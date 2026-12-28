package httpapi

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/academy"
)

type academyAuthorPageStub struct {
	academyStoreStub
	calls                  int
	actor, after, selected string
}

func (s *academyAuthorPageStub) AcademyAuthorCoursePage(actor, after, selected string, limit int) (academy.AuthorCoursePage, error) {
	s.calls++
	s.actor, s.after, s.selected = actor, after, selected
	return academy.AuthorCoursePage{IdentityID: actor, Courses: []academy.Course{}, NextCursor: ""}, nil
}
func TestAcademyAuthorCoursePageSignedContinuationAndExact(t *testing.T) {
	key := []byte(strings.Repeat("q", 48))
	store := &academyAuthorPageStub{}
	handler := New(Options{Academy: store, ClientSessionKey: key})
	sessions, err := newClientSessionManager(key, nil)
	if err != nil {
		t.Fatal(err)
	}
	actor := "00000000-0000-0000-0000-00000000b001"
	foreign := "00000000-0000-0000-0000-00000000b002"
	course := "00000000-0000-0000-0000-00000000c001"
	cookie, err := sessions.issue(actor)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		query, expected string
		status          int
		calls           int
	}{
		{"", "", 200, 1}, {"?after=" + course, "", 403, 1}, {"?after=" + course, foreign, 403, 1},
		{"?after=" + course, actor, 200, 2}, {"?selected=" + course, actor, 200, 3},
		{"?selected=" + course + "&after=" + course, actor, 400, 3}, {"?after=" + course + "&after=" + course, actor, 400, 3},
		{"?selected=" + course, foreign, 403, 3}, {"?unknown=x", actor, 400, 3},
	} {
		r := httptest.NewRequest(http.MethodGet, "/v1/academy/my-courses"+tc.query, nil)
		r.AddCookie(cookie)
		if tc.expected != "" {
			r.Header.Set("X-Academy-Identity", tc.expected)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != tc.status || store.calls != tc.calls || w.Header().Get("Cache-Control") != "private, no-store" {
			t.Fatalf("%+v => %d calls %d %s", tc, w.Code, store.calls, w.Body.String())
		}
	}
	if store.actor != actor || store.selected != course || store.after != "" {
		t.Fatalf("wrong exact owner %+v", store)
	}
}
