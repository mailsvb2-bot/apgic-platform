package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/academy"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/runtimepostgres"
)

func TestAcademyAuthorCoursePagePostgres(t *testing.T) {
	dsn := os.Getenv("APGIC_ORGANIZATION_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("isolated migrated PostgreSQL required")
	}
	store, err := runtimepostgres.Open(context.Background(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	handler := New(Options{ClientSessionKey: []byte(strings.Repeat("j", 48)), Academy: store})
	start := func() *http.Cookie {
		t.Helper()
		r := httptest.NewRequest("POST", "https://apgic.ru/v1/academy/session/start", strings.NewReader("{}"))
		r.Header.Set("Origin", "https://apgic.ru")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != 200 || len(w.Result().Cookies()) != 1 {
			t.Fatalf("session: %d %s", w.Code, w.Body.String())
		}
		return w.Result().Cookies()[0]
	}
	first, other := start(), start()
	var owner string
	var oldest academy.Course
	for i := 0; i < 101; i++ {
		body := fmt.Sprintf(`{"title":"Author history course %d","description":"","request_id":"aaaaaaaa-aaaa-4aaa-8aaa-%012d"}`, i, i+1)
		r := httptest.NewRequest("POST", "/v1/academy/drafts", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.AddCookie(first)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != 201 {
			t.Fatalf("draft %d: %d %s", i, w.Code, w.Body.String())
		}
		var c academy.Course
		if err = json.Unmarshal(w.Body.Bytes(), &c); err != nil {
			t.Fatal(err)
		}
		owner = c.AuthorID
		if i == 0 {
			oldest = c
		}
	}
	get := func(cookie *http.Cookie, query, expected string, status int) academy.AuthorCoursePage {
		t.Helper()
		r := httptest.NewRequest("GET", "/v1/academy/my-courses"+query, nil)
		r.AddCookie(cookie)
		if expected != "" {
			r.Header.Set("X-Academy-Identity", expected)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s: %d %s", query, w.Code, w.Body.String())
		}
		var page academy.AuthorCoursePage
		if status == 200 {
			if err = json.Unmarshal(w.Body.Bytes(), &page); err != nil {
				t.Fatal(err)
			}
		}
		return page
	}
	p := get(first, "", "", 200)
	if len(p.Courses) != 100 || p.NextCursor != p.Courses[99].ID || p.IdentityID != owner {
		t.Fatalf("bad initial page: %d %s", len(p.Courses), p.NextCursor)
	}
	p2 := get(first, "?after="+p.NextCursor, owner, 200)
	if len(p2.Courses) != 1 || p2.Courses[0].ID != oldest.ID || p2.NextCursor != "" {
		t.Fatalf("bad continuation: %+v", p2)
	}
	exact := get(first, "?selected="+oldest.ID, owner, 200)
	if len(exact.Courses) != 1 || exact.Courses[0].VersionID != oldest.VersionID || exact.Courses[0].AuthorID != owner {
		t.Fatalf("old course focus lost: %+v", exact)
	}
	get(other, "?selected="+oldest.ID, "", 404)
	get(other, "?after="+p.NextCursor, owner, 403)
}
