package httpapi

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/academy"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/runtimepostgres"
)

func TestAcademyAuthorPublicationRecoveryPostgres(t *testing.T) {
	dsn := os.Getenv("APGIC_ORGANIZATION_TEST_DATABASE_URL")
	u, e := url.Parse(dsn)
	if e != nil || u.Hostname() != "127.0.0.1" || !strings.Contains(u.Path, "test") {
		t.Skip("requires isolated loopback synthetic PostgreSQL")
	}
	db, e := sql.Open("pgx", dsn)
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	store, e := runtimepostgres.Open(context.Background(), dsn)
	if e != nil {
		t.Fatal(e)
	}
	defer store.Close()
	id := func() string {
		t.Helper()
		var x string
		if e := db.QueryRow("INSERT INTO identities(id) VALUES(gen_random_uuid()) RETURNING id::text").Scan(&x); e != nil {
			t.Fatal(e)
		}
		return x
	}
	author, foreign := id(), id()
	fixture := func() academy.Course {
		t.Helper()
		c, e := store.AcademyCreateStandaloneDraft(author, "Synthetic publication recovery", "Read-only receipt")
		if e != nil {
			t.Fatal(e)
		}
		m, e := store.AcademyAddModule(author, c.ID, c.VersionID, academy.Module{Title: "Module", Ordinal: 1})
		if e != nil {
			t.Fatal(e)
		}
		if _, e = store.AcademyAddLesson(author, c.ID, c.VersionID, m.ID, academy.Lesson{Title: "Lesson", Kind: "READING", Body: "Synthetic content", Ordinal: 1}); e != nil {
			t.Fatal(e)
		}
		return c
	}
	course := fixture()
	key := []byte(strings.Repeat("x", 48))
	manager, e := newClientSessionManager(key, nil)
	if e != nil {
		t.Fatal(e)
	}
	api := New(Options{Academy: store, ClientPersonal: store, Specialists: store, ClientSessionKey: key})
	call := func(who, expected, verb, path, body string, want int) []byte {
		t.Helper()
		r := httptest.NewRequest(verb, "https://localhost"+path, strings.NewReader(body))
		if who != "" {
			cookie, e := manager.issue(who)
			if e != nil {
				t.Fatal(e)
			}
			r.AddCookie(cookie)
		}
		if expected != "" {
			r.Header.Set("X-Academy-Identity", expected)
		}
		w := httptest.NewRecorder()
		api.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s => %d want %d %s", verb, path, w.Code, want, w.Body.String())
		}
		return w.Body.Bytes()
	}
	prefix := "/v1/academy/courses/" + course.ID + "/versions/" + course.VersionID
	if _, e = store.AcademyDeclareOriginalRights(author, course.ID, course.VersionID, "Synthetic authorship"); e != nil {
		t.Fatal(e)
	}
	call(author, author, "POST", prefix+"/publish", "{}", 200)
	// Old mutation retries fail even after the first commit; only a bound read can recover it.
	call(author, author, "POST", prefix+"/publish", "{}", 409)
	read := func(path, state string) {
		t.Helper()
		var value struct {
			IdentityID string `json:"identity_id"`
			CourseID   string `json:"course_id"`
			VersionID  string `json:"version_id"`
			State      string `json:"state"`
		}
		if json.Unmarshal(call(author, author, "GET", path, "", 200), &value) != nil || value.IdentityID != author || value.CourseID != course.ID || value.VersionID != course.VersionID || value.State != state {
			t.Fatalf("invalid exact publication receipt %+v", value)
		}
	}
	read(prefix+"/publish/confirmed-owner", "PUBLISHED")
	call(author, author, "POST", prefix+"/publish/confirmed-owner", "{}", 200)
	call(author, "", "GET", prefix+"/publish/confirmed-owner", "", 403)
	call(foreign, author, "GET", prefix+"/publish/confirmed-owner", "", 403)
	call(foreign, foreign, "GET", prefix+"/publish/confirmed-owner", "", 404)
	var events int
	if e = db.QueryRow("SELECT count(*) FROM outbox_events WHERE aggregate_ref=$1 AND event_type='academy.version.published'", "academy/course/"+course.ID).Scan(&events); e != nil || events != 1 {
		t.Fatalf("publication count %d %v", events, e)
	}
	next, e := store.AcademyNewVersion(author, course.ID)
	if e != nil {
		t.Fatal(e)
	}
	var selected struct {
		Courses []academy.Course `json:"courses"`
	}
	if json.Unmarshal(call(author, author, "GET", "/v1/academy/my-courses?selected="+course.ID, "", 200), &selected) != nil || len(selected.Courses) != 1 || selected.Courses[0].VersionID != next.VersionID || selected.Courses[0].State != "DRAFT" {
		t.Fatalf("new draft not editable from author history: %+v", selected)
	}
	read(prefix+"/publish/confirmed-owner", "PUBLISHED")
	call(author, author, "POST", "/v1/academy/courses/"+course.ID+"/versions/"+next.VersionID+"/publish/confirmed-owner", "{}", 409)

	if os.Getenv("APGIC_RUN_AUTHOR_PUBLICATION_BROWSER") == "1" {
		server := httptest.NewServer(api)
		defer server.Close()
		sign := func(who string) string {
			c, e := manager.issue(who)
			if e != nil {
				t.Fatal(e)
			}
			return c.Name + "=" + c.Value
		}
		mobile, desktop := fixture(), fixture()
		data, _ := json.Marshal(map[string]string{"author": sign(author), "authorID": author, "foreign": sign(foreign), "mobile": mobile.ID, "mobileVersion": mobile.VersionID, "desktop": desktop.ID, "desktopVersion": desktop.VersionID})
		harness, e := filepath.Abs("../../../apps/web/e2e/academy-author-publication-real.mjs")
		if e != nil {
			t.Fatal(e)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		cmd := exec.CommandContext(ctx, "node", harness)
		cmd.Env = append(os.Environ(), "APGIC_ACADEMY_CURRICULUM_ORIGIN="+server.URL, "APGIC_ACADEMY_CURRICULUM_FIXTURE="+string(data))
		out, e := cmd.CombinedOutput()
		if e != nil {
			t.Fatalf("actual author publication browser: %v %s", e, out)
		}
		t.Logf("%s", out)
		for _, c := range []academy.Course{mobile, desktop} {
			var n int
			if e = db.QueryRow("SELECT count(*) FROM outbox_events WHERE aggregate_ref=$1 AND event_type='academy.version.published'", "academy/course/"+c.ID).Scan(&n); e != nil || n != 1 {
				t.Fatalf("browser publication count %d %v", n, e)
			}
		}
	}

}
