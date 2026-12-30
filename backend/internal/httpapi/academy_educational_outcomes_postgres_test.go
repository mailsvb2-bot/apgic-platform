package httpapi

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/academy"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/runtimepostgres"
)

func TestAcademyEducationalOutcomeHistoryPostgres(t *testing.T) {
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
	var oldestGrade, oldestAppeal, learner, learnerEnrollment string
	for i := 0; i < 12; i++ {
		who := id()
		en, e := store.AcademyEnroll(who, course.ID)
		if e != nil {
			t.Fatal(e)
		}
		path := "/v1/academy/enrollments/" + en.ID + "/assessments/" + lesson.ID + "/attempts"
		var a academy.Attempt
		if e = json.Unmarshal(call(who, who, "POST", path, `{"response":"Synthetic private written response","expected_attempt_no":1}`, 201), &a); e != nil {
			t.Fatal(e)
		}
		score := 90
		if i == 0 {
			score = 40
			learner = who
			learnerEnrollment = en.ID
			oldestGrade = a.ID
		}
		call(author, author, "POST", "/v1/academy/attempts/"+a.ID+"/evaluate", fmt.Sprintf(`{"score":%d,"evidence_ref":"academy/grade/outcome-%02d"}`, score, i), 200)
		var appeal academy.Appeal
		if e = json.Unmarshal(call(who, who, "POST", "/v1/academy/attempts/"+a.ID+"/appeals", `{"reason":"Synthetic private appeal reason"}`, 201), &appeal); e != nil {
			t.Fatal(e)
		}
		if i == 0 {
			oldestAppeal = appeal.ID
		}
		call(reviewer, reviewer, "POST", "/v1/academy/review/appeals/"+appeal.ID, `{"decision":"UNDER_REVIEW","evidence_ref":""}`, 200)
		decision := "REJECTED"
		if i == 0 {
			decision = "UPHELD"
		}
		call(reviewer, reviewer, "POST", "/v1/academy/review/appeals/"+appeal.ID, fmt.Sprintf(`{"decision":%q,"evidence_ref":"academy/appeal/outcome-%02d"}`, decision, i), 200)
	}
	// Discard all original ACKs and rebuild the real handler/store.
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = runtimepostgres.Open(context.Background(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	api = New(Options{Academy: store, ClientPersonal: store, Specialists: store, ClientSessionKey: key})
	history := func(actor, kind, query string, want int) academy.EducationalOutcomePage {
		t.Helper()
		var p academy.EducationalOutcomePage
		raw := call(actor, actor, "GET", "/v1/academy/review/history?kind="+kind+query, "", want)
		if want == 200 {
			if strings.Contains(string(raw), "Synthetic private") || strings.Contains(string(raw), "learner_identity_id") || strings.Contains(string(raw), "response_text") {
				t.Fatal("private source content leaked")
			}
			if e := json.Unmarshal(raw, &p); e != nil {
				t.Fatal(e)
			}
			if p.IdentityID != actor || p.Kind != kind {
				t.Fatal("wrong owner")
			}
		}
		return p
	}
	for _, data := range []struct {
		actor, kind, old, decision, evidence string
		score                                int
	}{{author, "GRADE", oldestGrade, "FAILED", "academy/grade/outcome-00", 40}, {reviewer, "APPEAL", oldestAppeal, "UPHELD", "academy/appeal/outcome-00", 40}} {
		first := history(data.actor, data.kind, "", 200)
		if len(first.Items) != 10 || first.NextCursor == "" {
			t.Fatalf("first page %+v", first)
		}
		second := history(data.actor, data.kind, "&after="+first.NextCursor, 200)
		if len(second.Items) != 2 || second.Items[1].ID != data.old || second.NextCursor != "" {
			t.Fatalf("older page %+v", second)
		}
		seen := map[string]bool{}
		for _, p := range []academy.EducationalOutcomePage{first, second} {
			for _, i := range p.Items {
				if seen[i.ID] || i.EvidenceRef != nil {
					t.Fatal("duplicate or list evidence leak")
				}
				seen[i.ID] = true
			}
		}
		exact := history(data.actor, data.kind, "&selected="+data.old, 200)
		if len(exact.Items) != 1 || exact.Items[0].Decision != data.decision || exact.Items[0].OriginalScore != data.score || exact.Items[0].EvidenceRef == nil || *exact.Items[0].EvidenceRef != data.evidence {
			t.Fatalf("exact receipt %+v", exact)
		}
		other := foreign
		if data.kind == "APPEAL" {
			other = otherReviewer
		}
		history(other, data.kind, "&after="+first.NextCursor, 404)
		history(other, data.kind, "&selected="+data.old, 404)
		call(other, data.actor, "GET", "/v1/academy/review/history?kind="+data.kind, "", 403)
	}
	history(foreign, "APPEAL", "", 403)
	history(author, "GRADE", "&selected="+oldestGrade+"&after="+oldestGrade, 400)
	call("", "", "GET", "/v1/academy/review/history?kind=GRADE", "", 401)
	result := call(learner, learner, "GET", "/v1/academy/enrollments/"+learnerEnrollment+"/assessments/"+lesson.ID+"/attempts", "", 200)
	if !strings.Contains(string(result), `"result":"FAILED"`) || !strings.Contains(string(result), `"state":"UPHELD"`) {
		t.Fatal("learner decision changed original result")
	}
	if _, err = db.Exec("INSERT INTO platform_account_restrictions(identity_id,restricted_by) VALUES($1,$2)", author, foreign); err != nil {
		t.Fatal(err)
	}
	history(author, "GRADE", "&selected="+oldestGrade, 403)
	if _, err = db.Exec("UPDATE platform_account_restrictions SET restored_at=clock_timestamp() WHERE identity_id=$1", author); err != nil {
		t.Fatal(err)
	}
	history(author, "GRADE", "&selected="+oldestGrade, 200)
	if os.Getenv("APGIC_RUN_ACADEMY_EDUCATIONAL_OUTCOMES_BROWSER") == "1" {
		browserLearner := id()
		en, e := store.AcademyEnroll(browserLearner, course.ID)
		if e != nil {
			t.Fatal(e)
		}
		pendingGrade := func(marker string) string {
			t.Helper()
			actor := id()
			en, e := store.AcademyEnroll(actor, course.ID)
			if e != nil {
				t.Fatal(e)
			}
			var a academy.Attempt
			path := "/v1/academy/enrollments/" + en.ID + "/assessments/" + lesson.ID + "/attempts"
			payload, _ := json.Marshal(map[string]any{"response": marker, "expected_attempt_no": 1})
			if e = json.Unmarshal(call(actor, actor, "POST", path, string(payload), 201), &a); e != nil {
				t.Fatal(e)
			}
			return a.ID
		}
		for n := 0; n < 100; n++ {
			pendingGrade(fmt.Sprintf("Synthetic queue filler %03d", n))
		}
		nativeGrade := pendingGrade("Synthetic native grading ACK")
		web390 := pendingGrade("Synthetic teacher grading 390")
		web1440 := pendingGrade("Synthetic teacher grading 1440")
		call(author, foreign, "POST", "/v1/academy/attempts/"+nativeGrade+"/evaluate/confirmed-owner", `{"score":90,"evidence_ref":"synthetic/grade"}`, 403)
		call(author, "", "POST", "/v1/academy/attempts/"+nativeGrade+"/evaluate/confirmed-owner", `{"score":90,"evidence_ref":"synthetic/grade"}`, 403)
		call(foreign, author, "GET", "/v1/academy/review/attempts", "", 403)
		history(author, "GRADE", "&selected="+nativeGrade, 404)
		server := httptest.NewServer(api)
		defer server.Close()
		signed := func(actor string) string { c := cookie(actor); return c.Name + "=" + c.Value }
		fixture, _ := json.Marshal(map[string]string{"author": signed(author), "authorID": author, "reviewer": signed(reviewer), "reviewerID": reviewer, "foreign": signed(foreign), "foreignID": foreign, "learner": signed(browserLearner), "learnerID": browserLearner, "enrollment": en.ID, "lesson": lesson.ID, "oldestGrade": oldestGrade, "oldestAppeal": oldestAppeal, "courseTitle": course.Title, "nativeGrade": nativeGrade, "web390": web390, "web1440": web1440})
		harness, e := filepath.Abs("../../../apps/web/e2e/academy-educational-outcomes-real.mjs")
		if e != nil {
			t.Fatal(e)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		cmd := exec.CommandContext(ctx, "node", harness)
		cmd.Env = append(os.Environ(), "APGIC_ACADEMY_RESUME_ORIGIN="+server.URL, "APGIC_ACADEMY_RESUME_FIXTURE="+string(fixture))
		output, e := cmd.CombinedOutput()
		if e != nil {
			t.Fatalf("actual outcome recovery %v %s", e, output)
		}
		t.Logf("%s", output)
		for _, attempt := range []string{nativeGrade, web390, web1440} {
			var count int
			if e = db.QueryRow(`SELECT count(*) FROM outbox_events WHERE event_type='academy.assessment.evaluated' AND payload->>'attempt_id'=$1`, attempt).Scan(&count); e != nil || count != 1 {
				t.Fatalf("grade event count %d %v", count, e)
			}
			exact := history(author, "GRADE", "&selected="+attempt, 200)
			if len(exact.Items) != 1 || exact.Items[0].OriginalScore != 90 || exact.Items[0].EvidenceRef == nil || *exact.Items[0].EvidenceRef != "academy/grade/exact-lost-ack" {
				t.Fatalf("exact committed grade %+v", exact)
			}
		}

	}
	if _, err = db.Exec("UPDATE academy_appeal_reviewer_grants SET revoked_at=clock_timestamp() WHERE reviewer_identity_id=$1::uuid", reviewer); err != nil {
		t.Fatal(err)
	}
	history(reviewer, "APPEAL", "&selected="+oldestAppeal, 403)
	t.Log("ACADEMY_EDUCATIONAL_OUTCOMES_SIGNED_HISTORY_OK")
}
