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

func TestAcademyAuthorCurriculumRecoveryPostgres(t *testing.T) {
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
	path := "/v1/academy/courses/" + course.ID + "/versions/" + course.VersionID + "/modules"
	requestID := id()
	call(author, author, "POST", path+"/confirmed-owner", `{"title":"Synthetic exact module","ordinal":1}`, "", 400)
	call(author, "", "POST", path+"/confirmed-owner", `{"title":"Synthetic exact module","ordinal":1}`, requestID, 403)
	call(foreign, author, "POST", path+"/confirmed-owner", `{"title":"Synthetic exact module","ordinal":1}`, requestID, 403)
	call(author, author, "POST", path+"/confirmed-owner", `{"title":"Synthetic exact module","ordinal":1}`, "not-a-uuid", 400)
	var first, replay academy.Module
	if json.Unmarshal(call(author, author, "POST", path+"/confirmed-owner", `{"title":"Synthetic exact module","ordinal":1}`, requestID, 201), &first) != nil {
		t.Fatal("first")
	}
	if json.Unmarshal(call(author, author, "POST", path+"/confirmed-owner", `{"title":"Synthetic exact module","ordinal":1}`, requestID, 201), &replay) != nil {
		t.Fatal("replay")
	}
	if first.ID != replay.ID {
		t.Fatal("duplicate module")
	}

	var receipt struct {
		IdentityID string         `json:"identity_id"`
		RequestID  string         `json:"request_id"`
		Item       academy.Module `json:"item"`
	}
	readPath := path + "/confirmed-owner?request_id=" + requestID
	if json.Unmarshal(call(author, author, "GET", readPath, "", "", 200), &receipt) != nil || receipt.Item.ID != first.ID || receipt.IdentityID != author || receipt.RequestID != requestID {
		t.Fatal("wrong receipt")
	}
	call(author, "", "GET", readPath, "", "", 403)
	call(foreign, foreign, "GET", readPath, "", "", 404)
	call(author, author, "POST", path+"/confirmed-owner", `{"title":"Different","ordinal":1}`, requestID, 409)
	call(author, author, "POST", path+"/confirmed-owner", `{"title":"Different","ordinal":1}`, id(), 409)
	lessonPath := path + "/" + first.ID + "/lessons"
	lessonKey := id()
	body := `{"title":"Assessment","ordinal":1,"kind":"ASSESSMENT","passing_score":75,"rubric_version":"human-review-v1"}`
	var lesson, repeated academy.Lesson
	if json.Unmarshal(call(author, author, "POST", lessonPath+"/confirmed-owner", body, lessonKey, 201), &lesson) != nil || json.Unmarshal(call(author, author, "POST", lessonPath+"/confirmed-owner", body, lessonKey, 201), &repeated) != nil || lesson.ID != repeated.ID {
		t.Fatal("lesson replay")
	}
	call(author, author, "GET", lessonPath+"/confirmed-owner?request_id="+lessonKey, "", "", 200)
	call(author, author, "POST", lessonPath+"/confirmed-owner", strings.Replace(body, "75", "80", 1), lessonKey, 409)
	var modules, lessons int
	if e := db.QueryRow("SELECT (SELECT count(*) FROM academy_modules WHERE version_id=$1::uuid),(SELECT count(*) FROM academy_lessons WHERE module_id=$2::uuid)", course.VersionID, first.ID).Scan(&modules, &lessons); e != nil || modules != 1 || lessons != 1 {
		t.Fatalf("duplicate structure %d/%d %v", modules, lessons, e)
	}
	var events int
	if e := db.QueryRow("SELECT count(*) FROM outbox_events WHERE aggregate_ref=$1 AND event_type IN ('academy.module.added','academy.lesson.added')", "academy/version/"+course.VersionID).Scan(&events); e != nil || events != 2 {
		t.Fatalf("duplicate events %d %v", events, e)
	}
	if os.Getenv("APGIC_RUN_AUTHOR_CURRICULUM_BROWSER") == "1" {
		server := httptest.NewServer(api)
		defer server.Close()
		sign := func(who string) string {
			c, e := manager.issue(who)
			if e != nil {
				t.Fatal(e)
			}
			return c.Name + "=" + c.Value
		}
		fixture, _ := json.Marshal(map[string]string{"author": sign(author), "authorID": author, "foreign": sign(foreign), "course": course.ID, "version": course.VersionID})
		harness, e := filepath.Abs("../../../apps/web/e2e/academy-author-curriculum-real.mjs")
		if e != nil {
			t.Fatal(e)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		cmd := exec.CommandContext(ctx, "node", harness)
		cmd.Env = append(os.Environ(), "APGIC_ACADEMY_CURRICULUM_ORIGIN="+server.URL, "APGIC_ACADEMY_CURRICULUM_FIXTURE="+string(fixture))
		output, e := cmd.CombinedOutput()
		if e != nil {
			t.Fatalf("browser curriculum %v %s", e, output)
		}
		t.Logf("%s", output)
		if e = db.QueryRow("SELECT count(*) FROM outbox_events WHERE aggregate_ref=$1 AND event_type IN ('academy.module.added','academy.lesson.added')", "academy/version/"+course.VersionID).Scan(&events); e != nil || events != 6 {
			t.Fatalf("browser duplicate events %d %v", events, e)
		}
	}

}
