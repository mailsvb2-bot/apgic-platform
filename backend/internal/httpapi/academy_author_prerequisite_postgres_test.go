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
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/commerce"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/runtimepostgres"
)

func TestAcademyAuthorPrerequisiteJourneyPostgres(t *testing.T) {
	dsn := os.Getenv("APGIC_ACADEMY_PREREQUISITE_TEST_DATABASE_URL")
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
	author, foreign, learner390, learner1440 := id(), id(), id(), id()
	create := func(actor, title string, publish bool) (academy.Course, academy.Lesson) {
		course, e := store.AcademyCreateStandaloneDraft(actor, title, "Synthetic free course")
		if e != nil {
			t.Fatal(e)
		}
		mod, e := store.AcademyAddModule(actor, course.ID, course.VersionID, academy.Module{Title: "Reading", Ordinal: 1})
		if e != nil {
			t.Fatal(e)
		}
		lesson, e := store.AcademyAddLesson(actor, course.ID, course.VersionID, mod.ID, academy.Lesson{Title: "Synthetic lesson " + title, Kind: academy.Reading, Ordinal: 1, Body: "Synthetic content"})
		if e != nil {
			t.Fatal(e)
		}
		if _, e = store.AcademySetCourseOffer(actor, course.ID, "FREE", 0); e != nil {
			t.Fatal(e)
		}
		if _, e = store.AcademyDeclareOriginalRights(actor, course.ID, course.VersionID, "original/isolated-prerequisite"); e != nil {
			t.Fatal(e)
		}
		if publish {
			if course, e = store.AcademyPublish(actor, course.ID, course.VersionID); e != nil {
				t.Fatal(e)
			}
		}
		return course, lesson
	}
	prior, priorLesson := create(author, "Synthetic foundational course", true)
	otherCourse, _ := create(foreign, "Synthetic foreign prerequisite", true)
	target390, _ := create(author, "Synthetic advanced course 390", false)
	target1440, _ := create(author, "Synthetic advanced course 1440", false)
	key := []byte(strings.Repeat("x", 48))
	manager, e := newClientSessionManager(key, nil)
	if e != nil {
		t.Fatal(e)
	}
	api := New(Options{Academy: store, ClientPersonal: store, Specialists: store, ClientSessionKey: key})
	call := func(who, expected, method, path, body string, want int) []byte {
		t.Helper()
		r := httptest.NewRequest(method, "https://localhost"+path, strings.NewReader(body))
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
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		api.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s => %d want %d %s", method, path, w.Code, want, w.Body.String())
		}
		return w.Body.Bytes()
	}
	path := func(version string) string {
		return "/v1/academy/versions/" + version + "/prerequisites/confirmed-owner"
	}
	var page map[string]any
	if json.Unmarshal(call(author, author, "GET", path(target390.VersionID), "", 200), &page) != nil {
		t.Fatal("missing prerequisite management view")
	}
	if page["identity_id"] != author || page["version_id"] != target390.VersionID || page["state"] != "DRAFT" {
		t.Fatal("exact owner draft absent")
	}

	// A separate draft exercises negative authority, self/foreign, stale revisions,
	// exact add/remove and concurrent competing changes.
	org, e := store.CreateOrganization(author, "Synthetic separate organization")
	if e != nil {
		t.Fatal(e)
	}
	org, e = store.CreateOrganizationDirection(author, org.ID, "Synthetic Academy", "COURSE")
	if e != nil {
		t.Fatal(e)
	}
	product, e := store.CreateOrganizationProduct(author, org.ID, commerce.OrganizationProductDraft{Name: "Synthetic same-author separate tenant", DirectionID: org.Directions[0].ID, CommercialOwnerRef: "organization/" + org.ID, AuthorRefs: []string{"identity/" + author}, RevenueBeneficiaryRef: "identity/" + author})
	if e != nil {
		t.Fatal(e)
	}
	if product, e = store.PublishOrganizationProduct(author, org.ID, product.ID, time.Now().UTC()); e != nil {
		t.Fatal(e)
	}
	cross, e := store.AcademyCreateCourse(author, academy.Course{ProductID: product.ID, Title: "Synthetic separate organization course"})
	if e != nil {
		t.Fatal(e)
	}
	mod, e := store.AcademyAddModule(author, cross.ID, cross.VersionID, academy.Module{Title: "Reading", Ordinal: 1})
	if e != nil {
		t.Fatal(e)
	}
	if _, e = store.AcademyAddLesson(author, cross.ID, cross.VersionID, mod.ID, academy.Lesson{Title: "Reading lesson", Kind: academy.Reading, Ordinal: 1, Body: "Synthetic content"}); e != nil {
		t.Fatal(e)
	}
	if _, e = store.AcademyDeclareOriginalRights(author, cross.ID, cross.VersionID, "synthetic/original-rights"); e != nil {
		t.Fatal(e)
	}
	if _, e = store.AcademySetCourseOffer(author, cross.ID, "FREE", 0); e != nil {
		t.Fatal(e)
	}
	if cross, e = store.AcademyPublish(author, cross.ID, cross.VersionID); e != nil {
		t.Fatal(e)
	}
	apiTarget, _ := create(author, "Synthetic API rule target", false)
	read := func(version string) academy.AuthorPrerequisites {
		t.Helper()
		var result academy.AuthorPrerequisites
		if e := json.Unmarshal(call(author, author, "GET", path(version), "", 200), &result); e != nil {
			t.Fatal(e)
		}
		return result
	}
	body := func(revision, version, action string) string {
		return fmt.Sprintf(`{"expected_revision":%q,"prerequisite_version_id":%q,"action":%q}`, revision, version, action)
	}
	first := read(apiTarget.VersionID)
	if first.State != "DRAFT" || len(first.Required) != 0 || len(first.Options) != 1 || first.Options[0].VersionID != prior.VersionID {
		t.Fatalf("invalid own choices %+v", first)
	}
	call(author, "", "GET", path(apiTarget.VersionID), "", 403)
	call(foreign, author, "GET", path(apiTarget.VersionID), "", 403)
	call(foreign, foreign, "GET", path(apiTarget.VersionID), "", 404)
	call(author, author, "GET", path(apiTarget.VersionID)+"?after="+otherCourse.VersionID, "", 409)
	call(author, author, "POST", path(apiTarget.VersionID), body(first.Revision, otherCourse.VersionID, "ADD"), 404)
	call(author, author, "POST", path(apiTarget.VersionID), body(first.Revision, cross.VersionID, "ADD"), 404)
	call(author, author, "POST", path(apiTarget.VersionID), body(first.Revision, apiTarget.VersionID, "ADD"), 400)
	call(author, author, "POST", path(apiTarget.VersionID), body(first.Revision, target390.VersionID, "ADD"), 404)
	type outcome struct {
		result academy.AuthorPrerequisites
		err    error
	}
	attempts := make(chan outcome, 2)
	for i := 0; i < 2; i++ {
		go func() {
			item, e := store.AcademyChangeAuthorPrerequisite(author, apiTarget.VersionID, academy.AuthorPrerequisiteChange{ExpectedRevision: first.Revision, PrerequisiteVersionID: prior.VersionID, Action: "ADD"})
			attempts <- outcome{item, e}
		}()
	}
	x, y := <-attempts, <-attempts
	if (x.err == nil) == (y.err == nil) || x.err != nil && x.err != academy.ErrConflict || y.err != nil && y.err != academy.ErrConflict {
		t.Fatalf("concurrent change %+v %+v", x, y)
	}
	saved := read(apiTarget.VersionID)
	if len(saved.Required) != 1 || saved.Required[0].VersionID != prior.VersionID || saved.Revision == first.Revision {
		t.Fatal("canonical addition missing")
	}
	call(author, author, "POST", path(apiTarget.VersionID), body(first.Revision, prior.VersionID, "REMOVE"), 409)
	call(author, author, "POST", path(apiTarget.VersionID), body(saved.Revision, prior.VersionID, "REMOVE"), 200)
	removed := read(apiTarget.VersionID)
	if len(removed.Required) != 0 {
		t.Fatal("rule not removed")
	}
	call(author, author, "POST", path(apiTarget.VersionID), body(removed.Revision, prior.VersionID, "ADD"), 200)
	if _, err = store.AcademyPublish(author, apiTarget.ID, apiTarget.VersionID); err != nil {
		t.Fatal(err)
	}
	published := read(apiTarget.VersionID)
	if published.State != "PUBLISHED" || len(published.Required) != 1 || len(published.Options) != 0 {
		t.Fatal("published rules missing")
	}
	call(author, author, "POST", path(apiTarget.VersionID), body(published.Revision, prior.VersionID, "REMOVE"), 409)
	if _, err = db.Exec("DELETE FROM academy_prerequisites WHERE version_id=$1::uuid", apiTarget.VersionID); err == nil {
		t.Fatal("database allowed published rule deletion")
	}
	if _, err = db.Exec("INSERT INTO academy_prerequisites(version_id,prerequisite_version_id)VALUES($1::uuid,$2::uuid)", target390.VersionID, cross.VersionID); err == nil {
		t.Fatal("database allowed same author across tenants")
	}
	if _, err = db.Exec("INSERT INTO academy_prerequisites(version_id,prerequisite_version_id)VALUES($1::uuid,$2::uuid)", target390.VersionID, otherCourse.VersionID); err == nil {
		t.Fatal("database allowed cross-author prerequisite")
	}
	if _, err = db.Exec("INSERT INTO academy_prerequisites(version_id,prerequisite_version_id)VALUES($1::uuid,$2::uuid)", target390.VersionID, target1440.VersionID); err == nil {
		t.Fatal("database allowed unpublished prerequisite")
	}
	if os.Getenv("APGIC_RUN_ACADEMY_PREREQUISITE_BROWSER") != "1" {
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
	fixture, _ := json.Marshal(map[string]string{"author": signed(author), "authorID": author, "foreign": signed(foreign), "foreignID": foreign, "prior": prior.ID, "priorVersion": prior.VersionID, "priorLesson": priorLesson.ID, "course390": target390.ID, "version390": target390.VersionID, "course1440": target1440.ID, "version1440": target1440.VersionID, "learner390": signed(learner390), "learner390ID": learner390, "learner1440": signed(learner1440), "learner1440ID": learner1440, "start": time.Now().UTC().Add(48 * time.Hour).Truncate(time.Minute).Format(time.RFC3339)})
	harness, e := filepath.Abs("../../../apps/web/e2e/academy-author-prerequisites-real.mjs")
	if e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", harness)
	cmd.Env = append(os.Environ(), "APGIC_ACADEMY_PREREQUISITE_ORIGIN="+server.URL, "APGIC_ACADEMY_PREREQUISITE_FIXTURE="+string(fixture))
	output, e := cmd.CombinedOutput()
	if e != nil {
		t.Fatalf("real prerequisite journey %v %s", e, output)
	}
	t.Logf("%s", output)
	for _, pair := range []struct {
		course  academy.Course
		learner string
	}{{target390, learner390}, {target1440, learner1440}} {
		current := read(pair.course.VersionID)
		if current.State != "PUBLISHED" || len(current.Required) != 1 || current.Required[0].VersionID != prior.VersionID {
			t.Fatal("published prerequisite not exact")
		}
		var count int
		if e = db.QueryRow(`SELECT count(*) FROM academy_cohort_memberships m JOIN academy_cohorts h ON h.id=m.cohort_id JOIN academy_enrollments en ON en.id=m.enrollment_id
 WHERE h.version_id=$1::uuid AND en.identity_id=$2::uuid`, pair.course.VersionID, pair.learner).Scan(&count); e != nil || count != 1 {
			t.Fatalf("expected one canonical membership %d %v", count, e)
		}
		if e = db.QueryRow(`SELECT count(*) FROM academy_enrollments WHERE version_id=$1::uuid AND identity_id=$2::uuid AND state='COMPLETED'`, prior.VersionID, pair.learner).Scan(&count); e != nil || count != 1 {
			t.Fatalf("expected one completed prerequisite %d %v", count, e)
		}
		if e = db.QueryRow(`SELECT count(*) FROM outbox_events WHERE event_type='academy.prerequisite.changed' AND aggregate_ref=$1`, "academy/version/"+pair.course.VersionID).Scan(&count); e != nil || count != 1 {
			t.Fatalf("expected one canonical rule event %d %v", count, e)
		}
	}
}
