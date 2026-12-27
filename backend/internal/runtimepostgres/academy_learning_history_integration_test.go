package runtimepostgres

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/academy"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/httpapi"
)

func TestAcademyLearningHistoryCompleteSignedPostgres(t *testing.T) {
	dsn := os.Getenv("APGIC_ORGANIZATION_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("requires isolated migrated database")
	}
	ctx := context.Background()
	store, err := Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	id := func() string {
		v, e := academyID()
		if e != nil {
			t.Fatal(e)
		}
		return v
	}
	author, learner, foreign, oversized := id(), id(), id(), id()
	for _, actor := range []string{author, learner, foreign, oversized} {
		if _, e := store.db.ExecContext(ctx, `INSERT INTO identities(id) VALUES($1::uuid)`, actor); e != nil {
			t.Fatal(e)
		}
	}
	create := func(title string, assessments int, rubric string) (academy.Course, []academy.Lesson) {
		t.Helper()
		course, e := store.AcademyCreateStandaloneDraft(author, title, "Synthetic isolated curriculum")
		if e != nil {
			t.Fatal(e)
		}
		mod, e := store.AcademyAddModule(author, course.ID, course.VersionID, academy.Module{Title: "Synthetic module", Ordinal: 1})
		if e != nil {
			t.Fatal(e)
		}
		lessons := []academy.Lesson{}
		if assessments == 0 {
			if _, e = store.AcademyAddLesson(author, course.ID, course.VersionID, mod.ID, academy.Lesson{Title: "Synthetic reading", Kind: academy.Reading, Ordinal: 1, Body: "Synthetic authored text"}); e != nil {
				t.Fatal(e)
			}
		}
		for i := 1; i <= assessments; i++ {
			l, e := store.AcademyAddLesson(author, course.ID, course.VersionID, mod.ID, academy.Lesson{Title: fmt.Sprintf("Synthetic assessment %d", i), Kind: academy.Assessment, Ordinal: i, PassingScore: 70, RubricVersion: rubric})
			if e != nil {
				t.Fatal(e)
			}
			lessons = append(lessons, l)
		}
		if _, e = store.AcademyDeclareOriginalRights(author, course.ID, course.VersionID, "original/isolated-history"); e != nil {
			t.Fatal(e)
		}
		if _, e = store.AcademyPublish(author, course.ID, course.VersionID); e != nil {
			t.Fatal(e)
		}
		if _, e = store.AcademySetCourseOffer(author, course.ID, "FREE", 0); e != nil {
			t.Fatal(e)
		}
		return course, lessons
	}
	course, lessons := create("Synthetic complete history main", 205, "history-rubric-v1")
	en, err := store.AcademyEnroll(learner, course.ID)
	if err != nil {
		t.Fatal(err)
	}
	attempts := []academy.Attempt{}
	for _, l := range lessons {
		a, e := store.AcademySubmitAttempt(learner, en.ID, l.ID, "SENSITIVE_SYNTHETIC_ANSWER_NEVER_EXPORT")
		if e != nil {
			t.Fatal(e)
		}
		attempts = append(attempts, a)
	}
	if _, err = store.AcademyEvaluateAttempt(author, attempts[0].ID, "private/synthetic/evaluation", 95); err != nil {
		t.Fatal(err)
	}
	if _, err = store.AcademyEvaluateAttempt(author, attempts[1].ID, "private/synthetic/evaluation", 50); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 100; i++ {
		small, _ := create(fmt.Sprintf("Synthetic history course %03d", i), 0, "")
		if _, e := store.AcademyEnroll(learner, small.ID); e != nil {
			t.Fatal(e)
		}
	}
	if _, err = store.AcademyEnroll(foreign, course.ID); err != nil {
		t.Fatal(err)
	}
	// Reproduce the actual old silent caps with the unchanged canonical list endpoints.
	list, err := store.AcademyMyEnrollments(learner)
	if err != nil || len(list) != 100 {
		t.Fatalf("old list cap %d %v", len(list), err)
	}
	old, err := store.AcademyLearnerAttempts(learner, en.ID)
	if err != nil || len(old) != 200 {
		t.Fatalf("old attempt cap %d %v", len(old), err)
	}
	check := func(export academy.LearningHistoryExport, revoked bool) {
		t.Helper()
		if !export.Complete || export.IdentityID != learner || len(export.Enrollments) != 101 {
			t.Fatalf("incomplete export %d", len(export.Enrollments))
		}
		var found bool
		total := 0
		for _, r := range export.Enrollments {
			total += len(r.Attempts)
			if r.Enrollment.ID != en.ID {
				continue
			}
			found = true
			if len(r.Attempts) != 205 {
				t.Fatalf("attempt history incomplete %d", len(r.Attempts))
			}
			if revoked && (r.Enrollment.State != "REVOKED" || r.Enrollment.AccessState != "REVOKED") {
				t.Fatal("revoked history reopened")
			}
			states := map[string]string{}
			for _, a := range r.Attempts {
				states[a.ID] = a.Result
			}
			if states[attempts[0].ID] != "PASSED" || states[attempts[1].ID] != "FAILED" || r.Enrollment.State == "REVOKED" && states[attempts[len(attempts)-1].ID] != "PASSED" {
				t.Fatal("mixed or missing canonical grading snapshot")
			}
		}
		if !found || total != 205 {
			t.Fatal("owner attempts missing")
		}
	}
	export, err := store.AcademyLearningHistoryExport(ctx, learner)
	if err != nil {
		t.Fatal(err)
	}
	check(export, false)
	// A concurrent final grading then terminal access revocation must never yield
	// a revoked enrollment with the pre-revocation pending attempt.
	done := make(chan error, 1)
	go func() {
		_, e := store.AcademyEvaluateAttempt(author, attempts[len(attempts)-1].ID, "private/synthetic/final", 90)
		if e == nil {
			_, e = store.db.ExecContext(ctx, `UPDATE academy_enrollments SET state='REVOKED' WHERE id=$1::uuid`, en.ID)
		}
		done <- e
	}()
	for i := 0; i < 8; i++ {
		snapshot, e := store.AcademyLearningHistoryExport(ctx, learner)
		if e != nil {
			t.Fatal(e)
		}
		check(snapshot, false)
	}
	if err = <-done; err != nil {
		t.Fatal(err)
	}
	export, err = store.AcademyLearningHistoryExport(ctx, learner)
	if err != nil {
		t.Fatal(err)
	}
	check(export, true)
	if _, err = store.AcademyLearning(learner, en.ID); err == nil {
		t.Fatal("revoked learning access reopened by export")
	}
	// Oversized but valid authored rubric text makes a complete file exceed the
	// bounded memory budget. The owner returns explicit refusal, not truncation.
	big, bigLessons := create("Synthetic oversized history", 4, strings.Repeat("x", 800000))
	bigEn, err := store.AcademyEnroll(oversized, big.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range bigLessons {
		if _, e := store.AcademySubmitAttempt(oversized, bigEn.ID, l.ID, "synthetic response"); e != nil {
			t.Fatal(e)
		}
	}
	if _, err = store.AcademyLearningHistoryExport(ctx, oversized); !errors.Is(err, academy.ErrLearningHistoryTooLarge) {
		t.Fatalf("explicit size bound %v", err)
	}
	key := []byte(strings.Repeat("h", 48))
	api := httpapi.New(httpapi.Options{Academy: store, ClientPersonal: store, ClientSessionKey: key})
	cookie := func(actor string) *http.Cookie {
		payload := base64.RawURLEncoding.EncodeToString([]byte(actor + "|" + id() + "|" + strconv.FormatInt(time.Now().Add(time.Hour).Unix(), 10)))
		data := "v2." + payload
		mac := hmac.New(sha256.New, key)
		mac.Write([]byte(data))
		return &http.Cookie{Name: "__Host-apgic_session", Value: data + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))}
	}
	read := func(actor, expected string, want int) academy.LearningHistoryExport {
		t.Helper()
		r := httptest.NewRequest(http.MethodGet, "https://localhost/v1/academy/me/history/export", nil)
		if actor != "" {
			r.AddCookie(cookie(actor))
		}
		if expected != "" {
			r.Header.Set("X-Academy-History-Identity", expected)
		}
		w := httptest.NewRecorder()
		api.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("export status %d want %d %s", w.Code, want, w.Body.String())
		}
		var out academy.LearningHistoryExport
		if want == 200 {
			if json.Unmarshal(w.Body.Bytes(), &out) != nil {
				t.Fatal("invalid export")
			}
			if strings.Contains(w.Body.String(), "SENSITIVE_SYNTHETIC_ANSWER") || strings.Contains(w.Body.String(), "private/synthetic") || strings.Contains(w.Body.String(), "response_text") || strings.Contains(w.Body.String(), "entitlement_id") {
				t.Fatal("private data leaked")
			}
		} else if w.Header().Get("Content-Disposition") != "" {
			t.Fatal("denied/partial attachment")
		}
		return out
	}
	check(read(learner, learner, 200), true)
	if own := read(foreign, foreign, 200); own.IdentityID != foreign || len(own.Enrollments) != 1 || len(own.Enrollments[0].Attempts) != 0 {
		t.Fatal("foreign export mixed")
	}
	read(learner, foreign, 403)
	read("", "", 401)
	read(oversized, oversized, 413)
	if os.Getenv("APGIC_RUN_ACADEMY_HISTORY_BROWSER") == "1" {
		server := httptest.NewServer(api)
		defer server.Close()
		signed := func(actor string) string { c := cookie(actor); return c.Name + "=" + c.Value }
		fixture, _ := json.Marshal(map[string]string{"owner": signed(learner), "ownerID": learner, "foreign": signed(foreign), "foreignID": foreign, "oversized": signed(oversized), "enrollment": en.ID})
		harness, e := filepath.Abs("../../../apps/web/e2e/academy-history-export-real.mjs")
		if e != nil {
			t.Fatal(e)
		}
		runCtx, cancel := context.WithTimeout(ctx, 3*time.Minute)
		defer cancel()
		cmd := exec.CommandContext(runCtx, "node", harness)
		cmd.Env = append(os.Environ(), "APGIC_ACADEMY_HISTORY_ORIGIN="+server.URL, "APGIC_ACADEMY_HISTORY_FIXTURE="+string(fixture))
		output, e := cmd.CombinedOutput()
		if e != nil {
			t.Fatalf("signed native/browser history %v %s", e, output)
		}
		t.Logf("%s", output)
	}
	if _, err = store.db.ExecContext(ctx, `INSERT INTO platform_account_restrictions(identity_id,restricted_by) VALUES($1::uuid,$2::uuid)`, learner, author); err != nil {
		t.Fatal(err)
	}
	read(learner, learner, 403)
}
