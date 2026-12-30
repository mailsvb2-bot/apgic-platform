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

func TestAcademyAuthorCohortCreationRecoveryPostgres(t *testing.T) {
	dsn := os.Getenv("APGIC_ORGANIZATION_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("requires isolated Academy PostgreSQL")
	}
	parsed, err := url.Parse(dsn)
	if err != nil || parsed.Hostname() != "127.0.0.1" || !strings.Contains(parsed.Path, "test") {
		t.Skip("requires loopback synthetic test database")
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
	author, foreign := id(), id()
	course, err := store.AcademyCreateStandaloneDraft(author, "Cohort recovery", "Synthetic free course")
	if err != nil {
		t.Fatal(err)
	}
	mod, err := store.AcademyAddModule(author, course.ID, course.VersionID, academy.Module{Title: "Reading", Ordinal: 1})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.AcademyAddLesson(author, course.ID, course.VersionID, mod.ID, academy.Lesson{Title: "Synthetic lesson", Kind: academy.Reading, Ordinal: 1, Body: "Synthetic content"}); err != nil {
		t.Fatal(err)
	}
	if _, err = store.AcademyDeclareOriginalRights(author, course.ID, course.VersionID, "original/isolated-cohort"); err != nil {
		t.Fatal(err)
	}
	if _, err = store.AcademyPublish(author, course.ID, course.VersionID); err != nil {
		t.Fatal(err)
	}
	if _, err = store.AcademySetCourseOffer(author, course.ID, "FREE", 0); err != nil {
		t.Fatal(err)
	}

	key := []byte(strings.Repeat("x", 48))
	manager, e := newClientSessionManager(key, nil)
	if e != nil {
		t.Fatal(e)
	}
	api := New(Options{Academy: store, ClientPersonal: store, Specialists: store, ClientSessionKey: key})
	call := func(who, expected, method, path, body, requestID string, want int) []byte {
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
		if requestID != "" {
			r.Header.Set("Idempotency-Key", requestID)
		}
		w := httptest.NewRecorder()
		api.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s => %d want %d %s", method, path, w.Code, want, w.Body.String())
		}
		return w.Body.Bytes()
	}
	start := time.Now().UTC().Add(48 * time.Hour).Truncate(time.Minute)
	input := fmt.Sprintf(`{"label":"Author cohort proof","capacity":20,"starts_at":%q,"enrollment_closes_at":null}`, start.Format(time.RFC3339))
	requestID := id()
	legacy := "/v1/academy/versions/" + course.VersionID + "/cohorts"
	var first, replayed academy.Cohort
	if json.Unmarshal(call(author, author, "POST", legacy, input, requestID, 201), &first) != nil {
		t.Fatal("first")
	}
	if json.Unmarshal(call(author, author, "POST", legacy, input, requestID, 201), &replayed) != nil {
		t.Fatal("replay")
	}
	if first.ID != replayed.ID {
		t.Fatalf("same request created two distinct groups: %s %s", first.ID, replayed.ID)
	}
	strict := legacy + "/confirmed-owner"
	type receipt struct {
		IdentityID string         `json:"identity_id"`
		RequestID  string         `json:"request_id"`
		Cohort     academy.Cohort `json:"cohort"`
	}
	read := func(actor, expected, key string, want int) receipt {
		var r receipt
		if json.Unmarshal(call(actor, expected, "GET", strict+"?request_id="+key, "", "", want), &r) != nil {
			t.Fatal("read json")
		}
		return r
	}
	if exact := read(author, author, requestID, 200); exact.IdentityID != author || exact.RequestID != requestID || exact.Cohort.ID != first.ID {
		t.Fatal("wrong canonical receipt")
	}
	call(author, author, "POST", strict, strings.Replace(input, "20", "21", 1), requestID, 409)
	call(author, "", "POST", strict, input, requestID, 403)
	call(foreign, author, "POST", strict, input, requestID, 403)
	read(foreign, foreign, requestID, 404)
	read(author, "", requestID, 403)
	newKey := id()
	read(author, author, newKey, 404)
	type result struct {
		item academy.Cohort
		err  error
	}
	results := make(chan result, 2)
	for i := 0; i < 2; i++ {
		go func() {
			item, err := store.AcademyCreateCohortWithRequest(author, course.VersionID, "Concurrent synthetic cohort", 10, &start, nil, newKey)
			results <- result{item, err}
		}()
	}
	a, b := <-results, <-results
	if a.err != nil || b.err != nil || a.item.ID != b.item.ID {
		t.Fatalf("concurrent recovery %+v %+v", a, b)
	}
	var found int
	if err = db.QueryRow("SELECT count(*) FROM academy_cohorts WHERE version_id=$1::uuid", course.VersionID).Scan(&found); err != nil || found != 2 {
		t.Fatalf("duplicate count %d %v", found, err)
	}
	learner := id()
	enrollment, e := store.AcademyEnroll(learner, course.ID)
	if e != nil {
		t.Fatal(e)
	}
	learnerPath := "/v1/academy/enrollments/" + enrollment.ID + "/cohorts?selected=" + first.ID
	var groups academy.LearnerCohortPage
	if json.Unmarshal(call(learner, learner, "GET", learnerPath, "", "", 200), &groups) != nil || len(groups.Cohorts) != 1 || groups.Cohorts[0].ID != first.ID {
		t.Fatal("published learner projection missing exact teacher group")
	}
	call(learner, learner, "POST", "/v1/academy/cohorts/"+first.ID+"/join", fmt.Sprintf(`{"enrollment_id":%q}`, enrollment.ID), "", 200)
	if saved := read(author, author, requestID, 200); saved.Cohort.Members != 1 {
		t.Fatal("author membership readback misses learner")
	}
	for _, cohort := range []string{first.ID, a.item.ID} {
		if err = db.QueryRow("SELECT count(*) FROM outbox_events WHERE event_type='academy.cohort.created' AND aggregate_ref=$1", "academy/cohort/"+cohort).Scan(&found); err != nil || found != 1 {
			t.Fatalf("duplicate cohort event %d %v", found, err)
		}
	}
	if os.Getenv("APGIC_RUN_AUTHOR_COHORT_BROWSER") == "1" {
		server := httptest.NewServer(api)
		defer server.Close()
		signed := func(who string) string {
			c, e := manager.issue(who)
			if e != nil {
				t.Fatal(e)
			}
			return c.Name + "=" + c.Value
		}
		fixture, _ := json.Marshal(map[string]string{"author": signed(author), "authorID": author, "foreign": signed(foreign), "foreignID": foreign, "version": course.VersionID, "course": course.ID, "courseTitle": course.Title, "start": start.Format(time.RFC3339)})
		harness, e := filepath.Abs("../../../apps/web/e2e/academy-author-cohort-real.mjs")
		if e != nil {
			t.Fatal(e)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		cmd := exec.CommandContext(ctx, "node", harness)
		cmd.Env = append(os.Environ(), "APGIC_ACADEMY_COHORT_ORIGIN="+server.URL, "APGIC_ACADEMY_COHORT_FIXTURE="+string(fixture))
		output, e := cmd.CombinedOutput()
		if e != nil {
			t.Fatalf("real author cohort recovery %v %s", e, output)
		}
		t.Logf("%s", output)
		for _, label := range []string{"Synthetic teacher group 390", "Synthetic teacher group 1440"} {
			if e = db.QueryRow("SELECT count(*) FROM academy_cohorts WHERE version_id=$1::uuid AND title=$2", course.VersionID, label).Scan(&found); e != nil || found != 1 {
				t.Fatalf("browser duplicate %d %v", found, e)
			}
			if e = db.QueryRow("SELECT count(*) FROM outbox_events o JOIN academy_cohorts c ON o.aggregate_ref='academy/cohort/'||c.id::text WHERE o.event_type='academy.cohort.created' AND c.version_id=$1::uuid AND c.title=$2", course.VersionID, label).Scan(&found); e != nil || found != 1 {
				t.Fatalf("browser duplicate cohort event %d %v", found, e)
			}
		}
	}
	t.Log("AUTHOR_COHORT_REPLAY_EXACT_OK")
}
