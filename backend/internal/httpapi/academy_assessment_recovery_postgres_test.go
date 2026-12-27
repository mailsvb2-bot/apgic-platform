package httpapi

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/academy"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/runtimepostgres"
)

// The first submission's ACK is deliberately discarded; grading completes
// before recovery. Only the exact prior ordinal/body can be read back and an
// intentional next ordinal is admitted separately.
func proveAssessmentRecovery(t *testing.T, store *runtimepostgres.Checker, db *sql.DB, api http.Handler, author, buyer, foreign, enrollment, lesson string, ownerCookie, foreignCookie *http.Cookie) {
	t.Helper()
	path := "/v1/academy/enrollments/" + enrollment + "/assessments/" + lesson + "/attempts"
	request := func(method, path, body, expected string, cookie *http.Cookie, status int) []byte {
		t.Helper()
		r := httptest.NewRequest(method, "https://localhost"+path, strings.NewReader(body))
		r.Header.Set("X-Academy-Identity", expected)
		if cookie != nil {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		api.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s %s status %d want %d %s", method, path, w.Code, status, w.Body.String())
		}
		if strings.Contains(w.Body.String(), "synthetic private answer") || strings.Contains(w.Body.String(), "synthetic reviewer evidence") {
			t.Fatal("assessment answer/evidence leaked")
		}
		return w.Body.Bytes()
	}
	read := func() academy.AssessmentReadback {
		t.Helper()
		var out academy.AssessmentReadback
		if err := json.Unmarshal(request("GET", path, "", buyer, ownerCookie, 200), &out); err != nil {
			t.Fatal(err)
		}
		if out.IdentityID != buyer || out.EnrollmentID != enrollment || out.LessonID != lesson {
			t.Fatal("wrong owner projection")
		}
		return out
	}
	submit := func(n int, answer string, status int) academy.Attempt {
		t.Helper()
		raw, _ := json.Marshal(map[string]any{"expected_attempt_no": n, "response": answer})
		var a academy.Attempt
		b := request("POST", path, string(raw), buyer, ownerCookie, status)
		if status == 201 {
			if err := json.Unmarshal(b, &a); err != nil {
				t.Fatal(err)
			}
		}
		return a
	}
	if len(read().Attempts) != 0 {
		t.Fatal("unexpected attempts")
	}
	request("GET", path, "", foreign, foreignCookie, 404)
	request("GET", path, "", buyer, foreignCookie, 403)
	request("GET", path, "", "", nil, 401)
	submit(2, "synthetic private answer skipped", 409)
	old := submit(1, "synthetic private answer first", 201)
	if _, err := store.AcademyEvaluateAttempt(author, old.ID, "synthetic reviewer evidence first", 40); err != nil {
		t.Fatal(err)
	}
	replay := submit(1, " synthetic private answer first ", 201)
	if replay.ID != old.ID || replay.Result != "FAILED" {
		t.Fatalf("lost ack recovery %+v", replay)
	}
	submit(1, "synthetic private answer changed", 409)
	if got := read(); len(got.Attempts) != 1 || got.Attempts[0].ID != old.ID {
		t.Fatal("replay consumed another attempt")
	}
	appealPath := "/v1/academy/attempts/" + old.ID + "/appeals"
	appealReason := "Synthetic independent review requested"
	request("POST", appealPath, fmt.Sprintf("{\"reason\":%q}", appealReason), buyer, ownerCookie, 201)
	request("POST", appealPath, fmt.Sprintf("{\"reason\":%q}", appealReason), buyer, ownerCookie, 409)
	got := read()
	if len(got.Appeals) != 1 || got.Appeals[0].AttemptID != old.ID || got.Appeals[0].Reason != appealReason {
		t.Fatal("exact appeal recovery missing")
	}
	second := submit(2, "synthetic private answer second", 201)
	if second.ID == old.ID || second.AttemptNo != 2 {
		t.Fatal("intentional new attempt not canonical")
	}
	submit(3, "synthetic private answer third", 409)
	if _, err := store.AcademyEvaluateAttempt(author, second.ID, "synthetic reviewer evidence second", 90); err != nil {
		t.Fatal(err)
	}
	if done := submit(2, "synthetic private answer second", 201); done.ID != second.ID || done.Result != "PASSED" {
		t.Fatal("passed replay differs")
	}
	submit(3, "synthetic private answer third", 409)
	var count int
	if err := db.QueryRow("SELECT count(*) FROM academy_attempts WHERE enrollment_id=$1::uuid AND lesson_id=$2::uuid", enrollment, lesson).Scan(&count); err != nil || count != 2 {
		t.Fatalf("wrong count %d %v", count, err)
	}
	t.Log("ACADEMY_ASSESSMENT_LOST_ACK_EXACT_REPLAY_OK")
}
