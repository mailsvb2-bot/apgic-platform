package httpapi

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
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

func TestAcademyAuthorLessonPolicyJourneyPostgres(t *testing.T) {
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
	mod, err := store.AcademyAddModule(author, course.ID, course.VersionID, academy.Module{Title: "Assessment block", Ordinal: 1})
	if err != nil {
		t.Fatal(err)
	}
	lesson, err := store.AcademyAddLesson(author, course.ID, course.VersionID, mod.ID, academy.Lesson{Title: "Assessment rules", Kind: academy.Assessment, Ordinal: 1, PassingScore: 70, RubricVersion: "v1"})
	if err != nil {
		t.Fatal(err)
	}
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
			c, e := manager.issue(who)
			if e != nil {
				t.Fatal(e)
			}
			r.AddCookie(c)
		}
		if expected != "" {
			r.Header.Set("X-Academy-Identity", expected)
		}
		w := httptest.NewRecorder()
		api.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s => %d want %d %s", method, path, w.Code, want, w.Body.String())
		}
		return w.Body.Bytes()
	}
	lessonPath := "/v1/academy/lessons/" + lesson.ID
	call(author, author, "POST", lessonPath+"/assessment-limits", `{"max_attempts":3,"submission_deadline":null}`, 200)
	call(foreign, foreign, "POST", lessonPath+"/assessment-limits", `{"max_attempts":5,"submission_deadline":null}`, 404)
	// The author must be able to restore the saved rules rather than displaying 1.
	raw := call(author, author, "GET", lessonPath+"/policy/confirmed-owner", "", 200)
	var data map[string]any
	if json.Unmarshal(raw, &data) != nil || data["max_attempts"] != float64(3) {
		t.Fatalf("saved rule not restored: %s", raw)
	}
	path := lessonPath + "/policy/confirmed-owner"
	read := func(who, expected string, want int) academy.AuthorLessonPolicy {
		var p academy.AuthorLessonPolicy
		if json.Unmarshal(call(who, expected, "GET", path, "", want), &p) != nil {
			t.Fatal("read json")
		}
		return p
	}
	saved := read(author, author, 200)
	if saved.IdentityID != author || saved.CourseID != course.ID || saved.VersionID != course.VersionID || saved.LessonID != lesson.ID || saved.MaxAttempts == nil || *saved.MaxAttempts != 3 || len(saved.Revision) != 64 {
		t.Fatal("bad scope")
	}
	read(author, "", 403)
	read(foreign, foreign, 404)
	read(foreign, author, 403)
	release := time.Now().UTC().Add(-time.Hour).Truncate(time.Minute)
	deadline := release.Add(24 * time.Hour)
	five := 5
	change := academy.AuthorLessonPolicyChange{ExpectedRevision: saved.Revision, ReleaseAt: &release, DeadlineAt: &deadline, MaxAttempts: &five}
	write := func(who, expected string, input academy.AuthorLessonPolicyChange, want int) academy.AuthorLessonPolicy {
		body, _ := json.Marshal(input)
		var p academy.AuthorLessonPolicy
		if json.Unmarshal(call(who, expected, "POST", path, string(body), want), &p) != nil {
			t.Fatal("write json")
		}
		return p
	}
	call(author, author, "POST", path, `{"expected_revision":"`+saved.Revision+`","max_attempts":2}`, 400)
	write(foreign, author, change, 403)
	committed := write(author, author, change, 200)
	after := read(author, author, 200)
	if committed.Revision != after.Revision || after.MaxAttempts == nil || *after.MaxAttempts != 5 || after.ReleaseAt == nil || !after.ReleaseAt.Equal(release) {
		t.Fatal("exact persisted policy differs")
	}
	write(author, author, change, 409)
	change.ExpectedRevision = after.Revision
	same := write(author, author, change, 200)
	if same.Revision != after.Revision {
		t.Fatal("no-op changed revision")
	}
	var count int
	if err = db.QueryRow("SELECT count(*) FROM outbox_events WHERE aggregate_ref=$1 AND event_type='academy.lesson.schedule.updated'", "academy/lesson/"+lesson.ID).Scan(&count); err != nil || count != 1 {
		t.Fatalf("schedule outbox count %d %v", count, err)
	}
	if err = db.QueryRow("SELECT count(*) FROM outbox_events WHERE aggregate_ref=$1 AND event_type='academy.assessment.limits.updated'", "academy/lesson/"+lesson.ID).Scan(&count); err != nil || count != 2 {
		t.Fatalf("limits outbox count %d %v", count, err)
	}
	// Two devices with the same revision cannot silently overwrite one another.
	raceResult := make(chan error, 2)
	for _, n := range []int{6, 7} {
		request := change
		request.MaxAttempts = &n
		go func() { _, e := store.AcademySaveAuthorLessonPolicy(author, lesson.ID, request); raceResult <- e }()
	}
	one, two := <-raceResult, <-raceResult
	if !((one == nil && errors.Is(two, academy.ErrConflict)) || (two == nil && errors.Is(one, academy.ErrConflict))) {
		t.Fatalf("concurrent policy changes %v %v", one, two)
	}
	if os.Getenv("APGIC_RUN_AUTHOR_POLICY_BROWSER") == "1" {
		server := httptest.NewServer(api)
		defer server.Close()
		signed := func(who string) string {
			c, e := manager.issue(who)
			if e != nil {
				t.Fatal(e)
			}
			return c.Name + "=" + c.Value
		}
		fixture, _ := json.Marshal(map[string]string{"author": signed(author), "authorID": author, "foreign": signed(foreign), "foreignID": foreign, "version": course.VersionID, "course": course.ID, "lesson": lesson.ID, "release": release.Format(time.RFC3339), "deadline": deadline.Format(time.RFC3339)})
		harness, e := filepath.Abs("../../../apps/web/e2e/academy-author-lesson-policy-real.mjs")
		if e != nil {
			t.Fatal(e)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		cmd := exec.CommandContext(ctx, "node", harness)
		cmd.Env = append(os.Environ(), "APGIC_ACADEMY_POLICY_ORIGIN="+server.URL, "APGIC_ACADEMY_POLICY_FIXTURE="+string(fixture))
		output, e := cmd.CombinedOutput()
		if e != nil {
			t.Fatalf("real author policy recovery %v %s", e, output)
		}
		t.Logf("%s", output)
	}
	// Draft settings may be cleared explicitly without deleting the policy row;
	// the actual published learner guard must consume the exact final values.
	final := read(author, author, 200)
	three := 3
	finalChange := academy.AuthorLessonPolicyChange{ExpectedRevision: final.Revision, MaxAttempts: &three}
	cleared := write(author, author, finalChange, 200)
	if cleared.ReleaseAt != nil || cleared.DeadlineAt != nil || cleared.MaxAttempts == nil || *cleared.MaxAttempts != 3 {
		t.Fatal("clear/readback")
	}
	if _, err = store.AcademyDeclareOriginalRights(author, course.ID, course.VersionID, "original/isolated-policy"); err != nil {
		t.Fatal(err)
	}
	if _, err = store.AcademyPublish(author, course.ID, course.VersionID); err != nil {
		t.Fatal(err)
	}
	if _, err = store.AcademySetCourseOffer(author, course.ID, "FREE", 0); err != nil {
		t.Fatal(err)
	}
	published := read(author, author, 200)
	if published.State != "PUBLISHED" {
		t.Fatal("not published")
	}
	finalChange.ExpectedRevision = published.Revision
	write(author, author, finalChange, 409)
	learner := id()
	en, e := store.AcademyEnroll(learner, course.ID)
	if e != nil {
		t.Fatal(e)
	}
	attemptsPath := fmt.Sprintf("/v1/academy/enrollments/%s/assessments/%s/attempts", en.ID, lesson.ID)
	for i := 1; i <= 3; i++ {
		var a academy.Attempt
		if json.Unmarshal(call(learner, learner, "POST", attemptsPath, fmt.Sprintf(`{"response":"Synthetic failed attempt","expected_attempt_no":%d}`, i), 201), &a) != nil {
			t.Fatal("submission")
		}
		call(author, author, "POST", "/v1/academy/attempts/"+a.ID+"/evaluate", `{"score":30,"evidence_ref":"synthetic/policy"}`, 200)
	}
	call(learner, learner, "POST", attemptsPath, `{"response":"Fourth attempt denied","expected_attempt_no":4}`, 409)
	t.Log("AUTHOR_LESSON_POLICY_SIGNED_READBACK_OK")
}
