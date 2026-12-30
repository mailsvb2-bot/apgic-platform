package httpapi

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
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

func TestAcademyAuthorReportPagePostgres(t *testing.T) {
	dsn := os.Getenv("APGIC_ACADEMY_REPORT_TEST_DATABASE_URL")
	parsed, err := url.Parse(dsn)
	if dsn == "" || err != nil || parsed.Hostname() != "127.0.0.1" || !strings.Contains(parsed.Path, "test") {
		t.Skip("requires isolated migrated database")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store, err := runtimepostgres.Open(context.Background(), dsn)
	if err != nil {
		t.Fatal(err)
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
	author, learner, foreign := id(), id(), id()
	create := func(who, title string, publish bool) (academy.Course, academy.Lesson) {
		c, e := store.AcademyCreateStandaloneDraft(who, title, "")
		if e != nil {
			t.Fatal(e)
		}
		if !publish {
			return c, academy.Lesson{}
		}
		m, e := store.AcademyAddModule(who, c.ID, c.VersionID, academy.Module{Title: "Reading", Ordinal: 1})
		if e != nil {
			t.Fatal(e)
		}
		l, e := store.AcademyAddLesson(who, c.ID, c.VersionID, m.ID, academy.Lesson{Title: "Synthetic lesson", Kind: academy.Reading, Ordinal: 1, Body: "Synthetic content"})
		if e != nil {
			t.Fatal(e)
		}
		if _, e = store.AcademySetCourseOffer(who, c.ID, "FREE", 0); e != nil {
			t.Fatal(e)
		}
		if _, e = store.AcademyDeclareOriginalRights(who, c.ID, c.VersionID, "original/isolated-author-report"); e != nil {
			t.Fatal(e)
		}
		if c, e = store.AcademyPublish(who, c.ID, c.VersionID); e != nil {
			t.Fatal(e)
		}
		return c, l
	}
	oldest, lesson := create(author, "Oldest completed teaching course", true)
	en, e := store.AcademyEnroll(learner, oldest.ID)
	if e != nil {
		t.Fatal(e)
	}
	if e = store.AcademyMarkProgress(learner, en.ID, lesson.ID); e != nil {
		t.Fatal(e)
	}
	if _, e = store.AcademyComplete(learner, en.ID); e != nil {
		t.Fatal(e)
	}
	for i := 1; i <= 100; i++ {
		create(author, fmt.Sprintf("Recent teaching draft %03d", i), false)
	}
	foreignCourse, _ := create(foreign, "Foreign teaching course", false)
	key := []byte(strings.Repeat("q", 48))
	manager, e := newClientSessionManager(key, nil)
	if e != nil {
		t.Fatal(e)
	}
	api := New(Options{Academy: store, ClientPersonal: store, Specialists: store, ClientSessionKey: key})
	get := func(who, expected, query string, want int) map[string]any {
		t.Helper()
		r := httptest.NewRequest("GET", "https://localhost/v1/academy/author/report"+query, nil)
		c, e := manager.issue(who)
		if e != nil {
			t.Fatal(e)
		}
		r.AddCookie(c)
		if expected != "" {
			r.Header.Set("X-Academy-Identity", expected)
		}
		w := httptest.NewRecorder()
		api.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("report %s: %d want %d %s", query, w.Code, want, w.Body.String())
		}
		if want != 200 {
			return nil
		}
		var out map[string]any
		if json.Unmarshal(w.Body.Bytes(), &out) != nil {
			t.Fatal("bad report")
		}
		return out
	}
	first := get(author, author, "", 200)
	sums, ok := first["totals"].(map[string]any)
	if !ok || sums["enrollments"] != float64(1) || sums["completed"] != float64(1) || sums["course_count"] != float64(101) {
		t.Fatalf("overall totals omitted oldest completed course: totals=%v rows=%d", first["totals"], len(first["courses"].([]any)))
	}
	if first["identity_id"] != author || len(first["courses"].([]any)) != 100 {
		t.Fatal("initial scoped report missing")
	}
	cursor, ok := first["next_cursor"].(string)
	if !ok || cursor == "" {
		t.Fatal("missing report continuation")
	}
	second := get(author, author, "?after="+cursor, 200)
	rows := second["courses"].([]any)
	if len(rows) != 1 || rows[0].(map[string]any)["course_id"] != oldest.ID || rows[0].(map[string]any)["completed"] != float64(1) || second["next_cursor"] != nil {
		t.Fatalf("old course missing: %+v", second)
	}
	get(author, author, "?after="+foreignCourse.ID, 404)
	get(foreign, author, "?after="+cursor, 403)
	get(author, "", "?after="+cursor, 403)
	get(author, author, "?limit=0", 400)
	get(author, author, "?after="+cursor+"&after="+cursor, 400)
	if os.Getenv("APGIC_RUN_ACADEMY_REPORT_BROWSER") != "1" {
		return
	}
	server := httptest.NewServer(api)
	defer server.Close()
	signed := func(who string) string {
		c, e := manager.issue(who)
		if e != nil {
			t.Fatal(e)
		}
		return c.Name + "=" + c.Value
	}
	fixture, _ := json.Marshal(map[string]string{"author": signed(author), "authorID": author, "foreign": signed(foreign), "foreignID": foreign, "oldest": oldest.ID})
	harness, e := filepath.Abs("../../../apps/web/e2e/academy-author-report-real.mjs")
	if e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", harness)
	cmd.Env = append(os.Environ(), "APGIC_ACADEMY_REPORT_ORIGIN="+server.URL, "APGIC_ACADEMY_REPORT_FIXTURE="+string(fixture))
	output, e := cmd.CombinedOutput()
	if e != nil {
		t.Fatalf("actual report journey: %v %s", e, output)
	}
	t.Logf("%s", output)
}
