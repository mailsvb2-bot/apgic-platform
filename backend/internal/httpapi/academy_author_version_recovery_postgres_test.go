package httpapi

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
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

// The initial published version and learner enrollment are ordinary synthetic
// owner commands, not a bypass of a publication or learning admission rule.
func TestAcademyAuthorVersionRecoveryPostgres(t *testing.T) {
	if os.Getenv("APGIC_RUN_AUTHOR_VERSION_BROWSER") != "1" {
		t.Skip("requires signed Chromium author journey")
	}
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
	author, buyer := id(), id()
	type fixture struct {
		Course     string `json:"course"`
		Version    string `json:"version"`
		Title      string `json:"title"`
		Enrollment string `json:"enrollment"`
		Lesson     string `json:"lesson"`
	}
	prepare := func(title string) fixture {
		t.Helper()
		c, e := store.AcademyCreateStandaloneDraft(author, title, "Synthetic free course")
		if e != nil {
			t.Fatal(e)
		}
		m, e := store.AcademyAddModule(author, c.ID, c.VersionID, academy.Module{Title: "Module", Ordinal: 1})
		if e != nil {
			t.Fatal(e)
		}
		l, e := store.AcademyAddLesson(author, c.ID, c.VersionID, m.ID, academy.Lesson{Kind: academy.Reading, Title: "Original " + title, Body: "Original published lesson", Ordinal: 1})
		if e != nil {
			t.Fatal(e)
		}
		if _, e = store.AcademyDeclareOriginalRights(author, c.ID, c.VersionID, "Synthetic authorship"); e != nil {
			t.Fatal(e)
		}
		if _, e = store.AcademySetCourseOffer(author, c.ID, "FREE", 0); e != nil {
			t.Fatal(e)
		}
		if c, e = store.AcademyPublish(author, c.ID, c.VersionID); e != nil {
			t.Fatal(e)
		}
		enrollment, e := store.AcademyEnrollFree(buyer, c.ID, c.VersionID)
		if e != nil {
			t.Fatal(e)
		}
		return fixture{Course: c.ID, Version: c.VersionID, Title: title, Enrollment: enrollment.ID, Lesson: l.ID}
	}
	mobile, desktop := prepare("Synthetic version mobile"), prepare("Synthetic version desktop")
	key := []byte(strings.Repeat("x", 48))
	manager, e := newClientSessionManager(key, nil)
	if e != nil {
		t.Fatal(e)
	}
	sign := func(who string) string {
		t.Helper()
		c, e := manager.issue(who)
		if e != nil {
			t.Fatal(e)
		}
		return c.Name + "=" + c.Value
	}
	api := New(Options{Academy: store, ClientPersonal: store, Specialists: store, ClientSessionKey: key})
	server := httptest.NewServer(api)
	defer server.Close()
	data, _ := json.Marshal(map[string]any{"owner": sign(author), "ownerID": author, "buyer": sign(buyer), "buyerID": buyer, "mobile": mobile, "desktop": desktop})
	harness, e := filepath.Abs("../../../apps/web/e2e/academy-author-version-recovery-real.mjs")
	if e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", harness)
	cmd.Env = append(os.Environ(), "APGIC_ACADEMY_VERSION_ORIGIN="+server.URL, "APGIC_ACADEMY_VERSION_FIXTURE="+string(data))
	output, e := cmd.CombinedOutput()
	if e != nil {
		t.Fatalf("actual author version browser %v %s", e, output)
	}
	t.Logf("%s", output)
	for _, f := range []fixture{mobile, desktop} {
		// The ordinary source is no longer current once the one new draft exists.
		if _, e = store.AcademyNewVersionFrom(author, f.Course, f.Version); !errors.Is(e, academy.ErrConflict) {
			t.Fatalf("stale published source was not rejected: %v", e)
		}
		var drafts, versions, events, original int
		if e = db.QueryRow("SELECT count(*) FILTER(WHERE state='DRAFT'),count(*),count(*) FILTER(WHERE id=$2::uuid AND state='PUBLISHED') FROM academy_course_versions WHERE course_id=$1::uuid", f.Course, f.Version).Scan(&drafts, &versions, &original); e != nil || drafts != 1 || versions != 2 || original != 1 {
			t.Fatalf("version state drafts=%d versions=%d original=%d err=%v", drafts, versions, original, e)
		}
		if e = db.QueryRow("SELECT count(*) FROM outbox_events WHERE aggregate_ref=$1 AND event_type='academy.version.drafted'", "academy/course/"+f.Course).Scan(&events); e != nil || events != 1 {
			t.Fatalf("version drafted events %d %v", events, e)
		}
		lessons, e := store.AcademyLearning(buyer, f.Enrollment)
		if e != nil || len(lessons) != 1 || lessons[0].ID != f.Lesson {
			t.Fatalf("original enrolled learner changed %+v %v", lessons, e)
		}
		catalog, e := store.AcademyCatalogPage("", f.Course, 100)
		if e != nil || len(catalog.Courses) != 1 || catalog.Courses[0].VersionID != f.Version {
			t.Fatalf("public original version changed %+v %v", catalog, e)
		}
	}
}
