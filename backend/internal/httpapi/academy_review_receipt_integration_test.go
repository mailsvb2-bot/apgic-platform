package httpapi

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/academy"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/runtimepostgres"
)

// Included by the existing isolated Academy PostgreSQL signed-author CI gate.
// A lost response must not make a teacher repeat progress or outbox effects.
func TestAcademyAuthorSignedCommerceToPublishedCoursePostgresReviewReceipt(t *testing.T) {
	dsn := os.Getenv("APGIC_ORGANIZATION_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("requires isolated Academy PostgreSQL")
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
	var author, learner, foreign string
	if err = db.QueryRow("SELECT gen_random_uuid()::text,gen_random_uuid()::text,gen_random_uuid()::text").Scan(&author, &learner, &foreign); err != nil {
		t.Fatal(err)
	}
	for _, actor := range []string{author, learner, foreign} {
		if _, err = db.Exec("INSERT INTO identities(id) VALUES($1::uuid)", actor); err != nil {
			t.Fatal(err)
		}
	}
	course, err := store.AcademyCreateStandaloneDraft(author, "Review receipt proof", "Free Academy course")
	if err != nil {
		t.Fatal(err)
	}
	module, err := store.AcademyAddModule(author, course.ID, course.VersionID, academy.Module{Title: "Assessment", Ordinal: 1})
	if err != nil {
		t.Fatal(err)
	}
	lesson, err := store.AcademyAddLesson(author, course.ID, course.VersionID, module.ID, academy.Lesson{Title: "Write your answer", Kind: academy.Assessment, Ordinal: 1, PassingScore: 70, RubricVersion: "review-v1"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.AcademyDeclareOriginalRights(author, course.ID, course.VersionID, "original/isolated-review"); err != nil {
		t.Fatal(err)
	}
	if _, err = store.AcademyPublish(author, course.ID, course.VersionID); err != nil {
		t.Fatal(err)
	}
	if _, err = store.AcademySetCourseOffer(author, course.ID, "FREE", 0); err != nil {
		t.Fatal(err)
	}
	enrolled, err := store.AcademyEnroll(learner, course.ID)
	if err != nil {
		t.Fatal(err)
	}
	key := []byte(strings.Repeat("r", 48))
	sessions, err := newClientSessionManager(key, nil)
	if err != nil {
		t.Fatal(err)
	}
	handler := New(Options{Academy: store, ClientSessionKey: key})
	call := func(actor, method, path, body string, want int) []byte {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		if actor != "" {
			cookie, err := sessions.issue(actor)
			if err != nil {
				t.Fatal(err)
			}
			req.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s %s => %d, want %d: %s", method, path, w.Code, want, w.Body.String())
		}
		if want < 300 && w.Header().Get("Cache-Control") != "private, no-store" {
			t.Fatal("private assessment data can be cached")
		}
		return w.Body.Bytes()
	}
	var attempt academy.Attempt
	submitted := call(learner, http.MethodPost, "/v1/academy/enrollments/"+enrolled.ID+"/assessments/"+lesson.ID+"/attempts", `{"response":"A private written answer"}`, 201)
	if err = json.Unmarshal(submitted, &attempt); err != nil || attempt.ID == "" {
		t.Fatalf("bad submission %s: %v", submitted, err)
	}
	queuePath := "/v1/academy/review/attempts"
	if got := call(author, http.MethodGet, queuePath, "", 200); !strings.Contains(string(got), attempt.ID) {
		t.Fatal("author queue omitted submitted work")
	}
	if got := call(foreign, http.MethodGet, queuePath, "", 200); strings.Contains(string(got), attempt.ID) || strings.Contains(string(got), "A private written answer") {
		t.Fatal("foreign queue leaked private work")
	}
	path := "/v1/academy/attempts/" + attempt.ID + "/evaluate"
	body := `{"score":90,"evidence_ref":"review/proof-1"}`
	call(author, http.MethodPost, path, `{"evidence_ref":"review/missing-score"}`, 400)
	call(learner, http.MethodPost, path, body, 403)
	call("", http.MethodPost, path, body, 401)
	first := call(author, http.MethodPost, path, body, 200)
	var receipt academy.Attempt
	if err = json.Unmarshal(first, &receipt); err != nil || receipt.Result != "PASSED" || receipt.ID != attempt.ID || receipt.Score == nil || *receipt.Score != 90 || receipt.EvaluatedAt == nil {
		t.Fatalf("bad evaluation receipt %s", first)
	}
	// Simulates the original response being lost, including after process restart.
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = runtimepostgres.Open(context.Background(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	handler = New(Options{Academy: store, ClientSessionKey: key})
	if got := call(author, http.MethodPost, path, body, 200); string(got) != string(first) {
		t.Fatalf("exact replay changed receipt: %s != %s", got, first)
	}
	call(author, http.MethodPost, path, `{"score":89,"evidence_ref":"review/proof-1"}`, 409)
	call(author, http.MethodPost, path, `{"score":90,"evidence_ref":"review/different"}`, 409)
	call(foreign, http.MethodPost, path, body, 403)
	if got := call(author, http.MethodGet, queuePath, "", 200); strings.Contains(string(got), attempt.ID) {
		t.Fatal("evaluated work remains pending")
	}
	var count int
	if err = db.QueryRow("SELECT count(*) FROM outbox_events WHERE event_type='academy.assessment.evaluated' AND payload->>'attempt_id'=$1", attempt.ID).Scan(&count); err != nil || count != 1 {
		t.Fatalf("replayed grade duplicated event: %d %v", count, err)
	}
	if got := call(learner, http.MethodGet, "/v1/academy/enrollments/"+enrolled.ID+"/attempts", "", 200); !strings.Contains(string(got), `"result":"PASSED"`) {
		t.Fatal("learner cannot see grade")
	}
	if _, err = store.AcademyComplete(learner, enrolled.ID); err != nil {
		t.Fatal(err)
	}
	if got := call(author, http.MethodPost, path, body, 200); string(got) != string(first) {
		t.Fatal("completed enrollment cannot recover exact grade")
	}
}
