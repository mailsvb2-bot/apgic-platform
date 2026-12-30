package httpapi

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/academy"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/persistentid"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/runtimepostgres"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Runs on the existing real synthetic paid-order recovery fixture. The old
// enrollment predates 101 independent free enrollments; no additional capture
// or commercial provider call is made to demonstrate the pagination cliff.
func proveAcademyEnrollmentResume(t *testing.T, store *runtimepostgres.Checker, db *sql.DB, course academy.Course, author, buyer, foreign string, key []byte, ownerCookie, foreignCookie *http.Cookie) string {
	t.Helper()
	ctx := context.Background()
	old, err := store.AcademyEnroll(buyer, course.ID)
	if err != nil {
		t.Fatal(err)
	}
	id := func() string {
		t.Helper()
		v, e := persistentid.New()
		if e != nil {
			t.Fatal(e)
		}
		return v
	}
	var waitingReview, waitingRelease, recoveryEnrollment, browserEnrollment, nativeProgressEnrollment academy.Enrollment
	var recoveryLesson, browserLesson, nativeProgressLesson string
	for i := 0; i < 101; i++ {
		product := id()
		owner := "identity/" + author
		title := fmt.Sprintf("Resume synthetic newer %03d", i)
		if _, e := db.Exec(`INSERT INTO products(id,owner_type,owner_id,commercial_owner_ref,revenue_beneficiary_ref,author_refs,name,status,published_at) VALUES($1,'IDENTITY',$2,$3,$3,ARRAY[$3]::text[],$4,'PUBLISHED',now())`, product, author, owner, title); e != nil {
			t.Fatal(e)
		}
		c, e := store.AcademyCreateCourse(author, academy.Course{ProductID: product, Title: title})
		if e != nil {
			t.Fatal(e)
		}
		m, e := store.AcademyAddModule(author, c.ID, c.VersionID, academy.Module{Title: "Start", Ordinal: 1})
		if e != nil {
			t.Fatal(e)
		}
		l := academy.Lesson{Title: "Newer lesson", Kind: academy.Reading, Ordinal: 1, Body: "Synthetic reading"}
		if i == 0 || i == 2 || i == 3 {
			l.Kind = academy.Assessment
			l.Body = ""
			l.PassingScore = 70
			l.RubricVersion = "resume-test"
		}
		lesson, e := store.AcademyAddLesson(author, c.ID, c.VersionID, m.ID, l)
		if e != nil {
			t.Fatal(e)
		}
		if i == 2 || i == 3 {
			if e = store.AcademySetAssessmentLimits(author, lesson.ID, 3, nil); e != nil {
				t.Fatal(e)
			}
			if i == 2 {
				recoveryLesson = lesson.ID
			} else {
				browserLesson = lesson.ID
			}
		}
		if i == 1 {
			release := time.Now().UTC().Add(time.Hour)
			if e = store.AcademySetLessonSchedule(author, lesson.ID, &release, nil); e != nil {
				t.Fatal(e)
			}
		}
		if _, e = store.AcademyDeclareOriginalRights(author, c.ID, c.VersionID, "original/resume-fixture"); e != nil {
			t.Fatal(e)
		}
		if _, e = store.AcademyPublish(author, c.ID, c.VersionID); e != nil {
			t.Fatal(e)
		}
		if _, e = store.AcademySetCourseOffer(author, c.ID, "FREE", 0); e != nil {
			t.Fatal(e)
		}
		en, e := store.AcademyEnroll(buyer, c.ID)
		if e != nil {
			t.Fatal(e)
		}
		if i == 0 {
			waitingReview = en
			if _, e = store.AcademySubmitAttempt(buyer, en.ID, lesson.ID, "synthetic response"); e != nil {
				t.Fatal(e)
			}
		}
		if i == 1 {
			waitingRelease = en
		}
		if i == 2 {
			recoveryEnrollment = en
		}
		if i == 3 {
			browserEnrollment = en
		}
		if i == 4 {
			nativeProgressEnrollment, nativeProgressLesson = en, lesson.ID
		}
	}
	api := New(Options{Academy: store, ClientPersonal: store, Specialists: store, ClientSessionKey: key})
	server := httptest.NewServer(api)
	defer server.Close()
	read := func(query, expected string, cookie *http.Cookie, want int) academy.EnrollmentPage {
		t.Helper()
		r := httptest.NewRequest(http.MethodGet, "https://localhost/v1/academy/my-enrollments"+query, nil)
		if cookie != nil {
			r.AddCookie(cookie)
		}
		r.Header.Set("X-Academy-Identity", expected)
		w := httptest.NewRecorder()
		api.ServeHTTP(w, r)
		if w.Code != want || w.Header().Get("Cache-Control") != "private, no-store" {
			t.Fatalf("read %d want%d %s", w.Code, want, w.Body.String())
		}
		var result academy.EnrollmentPage
		if want == 200 {
			if e := json.Unmarshal(w.Body.Bytes(), &result); e != nil {
				t.Fatal(e)
			}
		}
		return result
	}
	first := read("", buyer, ownerCookie, 200)
	if len(first.Enrollments) != 100 || first.NextCursor == "" || first.IdentityID != buyer {
		t.Fatalf("wrong first page %d %q", len(first.Enrollments), first.NextCursor)
	}
	second := read("?after="+first.NextCursor, buyer, ownerCookie, 200)
	if len(second.Enrollments) != 2 || second.Enrollments[1].ID != old.ID || second.NextCursor != "" {
		t.Fatalf("older paid enrollment not found %+v", second)
	}
	seen := map[string]bool{}
	for _, p := range []academy.EnrollmentPage{first, second} {
		for _, e := range p.Enrollments {
			if seen[e.ID] || e.IdentityID != buyer {
				t.Fatal("wrong keyset owner")
			}
			seen[e.ID] = true
		}
	}
	read("?after="+first.NextCursor, foreign, foreignCookie, 404)
	read("?selected="+old.ID, foreign, foreignCookie, 404)
	read("?selected="+old.ID, buyer, foreignCookie, 403)
	read("?selected="+old.ID, "", nil, 401)
	read("?after="+old.ID+"&selected="+old.ID, buyer, ownerCookie, 400)
	exact := read("?selected="+old.ID, buyer, ownerCookie, 200)
	if len(exact.Enrollments) != 1 || exact.Enrollments[0].ID != old.ID || exact.Progress == nil || exact.Progress.Action != "CONTINUE_LESSON" || exact.Progress.Total != 1 || exact.Progress.Completed != 0 || exact.Progress.NextLessonID == "" {
		t.Fatalf("initial exact %+v", exact)
	}
	if p := read("?selected="+waitingReview.ID, buyer, ownerCookie, 200).Progress; p == nil || p.Action != "WAIT_REVIEW" || p.NextLessonID != "" {
		t.Fatalf("pending review %+v", p)
	}
	if p := read("?selected="+waitingRelease.ID, buyer, ownerCookie, 200).Progress; p == nil || p.Action != "WAIT_RELEASE" || p.NextLessonID != "" {
		t.Fatalf("future release %+v", p)
	}
	if os.Getenv("APGIC_RUN_ACADEMY_ASSESSMENT_RECOVERY") == "1" {
		proveAssessmentRecovery(t, store, db, api, author, buyer, foreign, recoveryEnrollment.ID, recoveryLesson, ownerCookie, foreignCookie)
	}
	if os.Getenv("APGIC_RUN_ACADEMY_ASSESSMENT_BROWSER") == "1" {
		manager, e := newClientSessionManager(key, nil)
		if e != nil {
			t.Fatal(e)
		}
		authorCookie, e := manager.issue(author)
		if e != nil {
			t.Fatal(e)
		}
		signed := func(c *http.Cookie) string { return c.Name + "=" + c.Value }
		fixture, _ := json.Marshal(map[string]string{"owner": signed(ownerCookie), "author": signed(authorCookie), "foreign": signed(foreignCookie), "buyer": buyer, "foreignID": foreign, "enrollment": browserEnrollment.ID, "lesson": browserLesson, "courseTitle": "Resume synthetic newer 003"})
		harness, e := filepath.Abs("../../../apps/web/e2e/academy-assessment-recovery-real.mjs")
		if e != nil {
			t.Fatal(e)
		}
		runCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
		cmd := exec.CommandContext(runCtx, "node", harness)
		cmd.Env = append(os.Environ(), "APGIC_ACADEMY_RESUME_ORIGIN="+server.URL, "APGIC_ACADEMY_RESUME_FIXTURE="+string(fixture))
		output, e := cmd.CombinedOutput()
		if e != nil {
			t.Fatalf("actual assessment recovery %v %s", e, output)
		}
		t.Logf("%s", output)
	}
	// Strict owner fence must refuse absent or stale expected account without
	// writing progress, even though the actor has a valid signed session.
	lessonPath := "https://localhost/v1/academy/enrollments/" + old.ID + "/lessons/" + exact.Progress.NextLessonID + "/complete/confirmed-owner"
	for _, expected := range []string{"", foreign} {
		r := httptest.NewRequest(http.MethodPost, lessonPath, strings.NewReader("{}"))
		r.AddCookie(ownerCookie)
		r.Header.Set("X-Academy-Identity", expected)
		w := httptest.NewRecorder()
		api.ServeHTTP(w, r)
		if w.Code != http.StatusForbidden {
			t.Fatalf("strict lesson wrong owner %d %s", w.Code, w.Body.String())
		}
	}
	if p := read("?selected="+old.ID, buyer, ownerCookie, 200).Progress; p == nil || p.Completed != 0 {
		t.Fatalf("wrong owner wrote progress %+v", p)
	}
	if os.Getenv("APGIC_RUN_ACADEMY_ENROLLMENT_BROWSER") == "1" {
		signed := func(c *http.Cookie) string { return c.Name + "=" + c.Value }
		data, _ := json.Marshal(map[string]string{"owner": signed(ownerCookie), "foreign": signed(foreignCookie), "buyer": buyer, "foreignID": foreign, "enrollment": old.ID, "courseTitle": course.Title, "lesson": exact.Progress.NextLessonID, "nativeEnrollment": nativeProgressEnrollment.ID, "nativeLesson": nativeProgressLesson})
		harness, e := filepath.Abs("../../../apps/web/e2e/academy-enrollment-resume-real.mjs")
		if e != nil {
			t.Fatal(e)
		}
		runCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
		cmd := exec.CommandContext(runCtx, "node", harness)
		cmd.Env = append(os.Environ(), "APGIC_ACADEMY_RESUME_ORIGIN="+server.URL, "APGIC_ACADEMY_RESUME_FIXTURE="+string(data))
		output, e := cmd.CombinedOutput()
		if e != nil {
			t.Fatalf("actual enrollment resume %v %s", e, output)
		}
		t.Logf("%s", output)
	}
	// Existing signed lesson completion path; replay cannot create another row.
	for i := 0; i < 2; i++ {
		r := httptest.NewRequest(http.MethodPost, "https://localhost/v1/academy/enrollments/"+old.ID+"/lessons/"+exact.Progress.NextLessonID+"/complete/confirmed-owner", strings.NewReader("{}"))
		r.AddCookie(ownerCookie)
		r.Header.Set("X-Academy-Identity", buyer)
		w := httptest.NewRecorder()
		api.ServeHTTP(w, r)
		if w.Code != 200 {
			t.Fatalf("signed progress %d %s", w.Code, w.Body.String())
		}
	}
	completed := read("?selected="+old.ID, buyer, ownerCookie, 200)
	if completed.Progress == nil || completed.Progress.Completed != 1 || completed.Progress.Action != "COMPLETE_COURSE" {
		t.Fatalf("progress replay %+v", completed)
	}
	var count int
	if e := db.QueryRow("SELECT count(*) FROM academy_progress WHERE enrollment_id=$1::uuid", old.ID).Scan(&count); e != nil || count != 1 {
		t.Fatalf("duplicate progress %d %v", count, e)
	}
	// The existing completion owner issues the actual allowed certificate;
	// the new read projection merely reports that it can be checked.
	req := httptest.NewRequest(http.MethodPost, "https://localhost/v1/academy/enrollments/"+old.ID+"/complete", strings.NewReader("{}"))
	req.AddCookie(ownerCookie)
	w := httptest.NewRecorder()
	api.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("completion %d %s", w.Code, w.Body.String())
	}
	after := read("?selected="+old.ID, buyer, ownerCookie, 200)
	if after.Progress == nil || after.Progress.Action != "CHECK_CERTIFICATE" || after.Progress.Completed != 1 {
		t.Fatalf("completed exact %+v", after)
	}
	return old.ID
}
