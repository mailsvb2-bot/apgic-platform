package httpapi

import (
	"context"
	"database/sql"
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

func TestAcademyReviewQueuePaginationPostgres(t *testing.T) {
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
	defer func() { store.Close() }()
	id := func() string {
		t.Helper()
		var actor string
		if e := db.QueryRow("INSERT INTO identities(id) VALUES(gen_random_uuid()) RETURNING id::text").Scan(&actor); e != nil {
			t.Fatal(e)
		}
		return actor
	}
	author, reviewer, foreign, otherReviewer := id(), id(), id(), id()
	for _, actor := range []string{reviewer, otherReviewer} {
		if _, e := db.Exec(`INSERT INTO academy_appeal_reviewer_grants(id,reviewer_identity_id,approval_evidence_ref,granted_by) VALUES(gen_random_uuid(),$1::uuid,'academy/test-grant','isolated-operator')`, actor); e != nil {
			t.Fatal(e)
		}
	}
	course, err := store.AcademyCreateStandaloneDraft(author, "Educational outcome fixture", "Synthetic free course")
	if err != nil {
		t.Fatal(err)
	}
	mod, err := store.AcademyAddModule(author, course.ID, course.VersionID, academy.Module{Title: "Assessment", Ordinal: 1})
	if err != nil {
		t.Fatal(err)
	}
	lesson, err := store.AcademyAddLesson(author, course.ID, course.VersionID, mod.ID, academy.Lesson{Title: "Synthetic assessment", Kind: academy.Assessment, Ordinal: 1, PassingScore: 70, RubricVersion: "outcomes-v1"})
	if err != nil {
		t.Fatal(err)
	}
	if err = store.AcademySetAssessmentLimits(author, lesson.ID, 3, nil); err != nil {
		t.Fatal(err)
	}
	if _, err = store.AcademyDeclareOriginalRights(author, course.ID, course.VersionID, "original/isolated-outcome"); err != nil {
		t.Fatal(err)
	}
	if _, err = store.AcademyPublish(author, course.ID, course.VersionID); err != nil {
		t.Fatal(err)
	}
	if _, err = store.AcademySetCourseOffer(author, course.ID, "FREE", 0); err != nil {
		t.Fatal(err)
	}
	key := []byte(strings.Repeat("o", 48))
	manager, err := newClientSessionManager(key, nil)
	if err != nil {
		t.Fatal(err)
	}
	cookie := func(actor string) *http.Cookie {
		t.Helper()
		c, e := manager.issue(actor)
		if e != nil {
			t.Fatal(e)
		}
		return c
	}
	api := New(Options{Academy: store, ClientPersonal: store, Specialists: store, ClientSessionKey: key})
	call := func(actor, expected, method, path, body string, want int) []byte {
		t.Helper()
		r := httptest.NewRequest(method, "https://localhost"+path, strings.NewReader(body))
		if actor != "" {
			r.AddCookie(cookie(actor))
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
	var attempts []string
	for i := 0; i < 103; i++ {
		who := id()
		en, e := store.AcademyEnroll(who, course.ID)
		if e != nil {
			t.Fatal(e)
		}
		var a academy.Attempt
		path := "/v1/academy/enrollments/" + en.ID + "/assessments/" + lesson.ID + "/attempts"
		if e = json.Unmarshal(call(who, who, "POST", path, fmt.Sprintf(`{"response":"Synthetic work %03d","expected_attempt_no":1}`, i), 201), &a); e != nil {
			t.Fatal(e)
		}
		attempts = append(attempts, a.ID)
	}
	type page struct {
		IdentityID string                  `json:"identity_id"`
		Attempts   []academy.ReviewAttempt `json:"attempts"`
		Next       string                  `json:"next_cursor"`
	}
	read := func(actor, expected, query string, want int) page {
		var p page
		if err := json.Unmarshal(call(actor, expected, "GET", "/v1/academy/review/attempts"+query, "", want), &p); err != nil {
			t.Fatal(err)
		}
		return p
	}
	first := read(author, author, "", 200)
	if len(first.Attempts) != 100 || first.Next != first.Attempts[99].AttemptID {
		t.Fatalf("queue continuation missing: rows=%d cursor=%q", len(first.Attempts), first.Next)
	}
	second := read(author, author, "?after="+first.Next, 200)
	if len(second.Attempts) != 3 || second.Next != "" {
		t.Fatalf("tail unavailable: %d cursor=%q", len(second.Attempts), second.Next)
	}
	seen := map[string]bool{}
	for _, r := range append(first.Attempts, second.Attempts...) {
		if seen[r.AttemptID] {
			t.Fatal("duplicate")
		}
		seen[r.AttemptID] = true
	}
	for _, id := range attempts {
		if !seen[id] {
			t.Fatal("missing", id)
		}
	}
	read(foreign, foreign, "?after="+first.Next, 404)
	read(author, "", "?after="+first.Next, 403)
	read(author, author, "?after=invalid", 400)
	target := second.Attempts[2].AttemptID
	exact := read(author, author, "?selected="+target, 200)
	if len(exact.Attempts) != 1 || exact.Attempts[0].AttemptID != target {
		t.Fatal("exact tail missing")
	}
	read(foreign, foreign, "?selected="+target, 404)
	call(author, author, "POST", "/v1/academy/attempts/"+first.Next+"/evaluate/confirmed-owner", `{"score":90,"evidence_ref":"academy/grade/cursor"}`, 200)
	if p := read(author, author, "?after="+first.Next, 200); len(p.Attempts) != 3 {
		t.Fatal("graded cursor lost")
	}
	call(author, author, "POST", "/v1/academy/attempts/"+target+"/evaluate/confirmed-owner", `{"score":90,"evidence_ref":"academy/grade/tail"}`, 200)
	read(author, author, "?selected="+target, 404)
	t.Log("SIGNED_QUEUE_103_TAIL_EXACT_GRADE_CURSOR_OK")
}
