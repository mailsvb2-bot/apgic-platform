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
	certificatePath := "/v1/academy/enrollments/" + enrolled.ID + "/certificate"
	call("", http.MethodGet, certificatePath, "", 401)
	call(learner, http.MethodGet, certificatePath, "", 404)
	call(foreign, http.MethodGet, certificatePath, "", 404)
	call(learner, http.MethodPost, "/v1/academy/enrollments/"+enrolled.ID+"/complete", "{}", 409)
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
	// Complete through the actual signed HTTP owner. Recovery reads the
	// exact credential without calling the mutation again.
	completionPath := "/v1/academy/enrollments/" + enrolled.ID + "/complete"
	var certificate academy.Certificate
	if raw := call(learner, http.MethodPost, completionPath, "{}", 201); json.Unmarshal(raw, &certificate) != nil || certificate.ID == "" || certificate.EnrollmentID != enrolled.ID || certificate.VersionID != course.VersionID || certificate.State != "ACTIVE" {
		t.Fatalf("invalid completion receipt: %s", raw)
	}
	readCredential := func() academy.LearnerCertificate {
		t.Helper()
		var value academy.LearnerCertificate
		raw := call(learner, http.MethodGet, certificatePath, "", 200)
		if err := json.Unmarshal(raw, &value); err != nil || value.ID != certificate.ID || value.EnrollmentID != enrolled.ID || value.VersionID != course.VersionID ||
			value.VerificationURL != certificate.VerificationURL || value.State != "ACTIVE" || value.LearningAccessState != "ACTIVE" ||
			value.EvidenceCandidateState != academy.EvidenceCandidateStatus || !value.IssuedAt.Equal(certificate.IssuedAt) ||
			strings.Contains(string(raw), "verification_token") || strings.Contains(string(raw), "response_text") {
			t.Fatalf("invalid exact credential: %s %v", raw, err)
		}
		return value
	}
	initialCredential := readCredential()
	call(author, http.MethodGet, certificatePath, "", 404)
	call(foreign, http.MethodGet, certificatePath, "", 404)
	var history struct {
		Certificates []academy.LearnerCertificate `json:"certificates"`
	}
	if raw := call(learner, http.MethodGet, "/v1/academy/me/certificates", "", 200); json.Unmarshal(raw, &history) != nil || len(history.Certificates) != 1 || history.Certificates[0].ID != initialCredential.ID || history.Certificates[0].VersionID != initialCredential.VersionID {
		t.Fatalf("credential missing from learner history: %s", raw)
	}
	public := httptest.NewRecorder()
	handler.ServeHTTP(public, httptest.NewRequest(http.MethodGet, certificate.VerificationURL, nil))
	var verification map[string]any
	if public.Code != 200 || public.Header().Get("Cache-Control") != "no-store" || json.Unmarshal(public.Body.Bytes(), &verification) != nil ||
		verification["state"] != "ACTIVE" || verification["qualification_status"] != "NOT_GRANTED" ||
		verification["course_title"] != course.Title || strings.Contains(public.Body.String(), learner) || strings.Contains(public.Body.String(), enrolled.ID) || strings.Contains(public.Body.String(), certificate.VerificationToken) {
		t.Fatalf("wrong or private public verification: %d %s", public.Code, public.Body.String())
	}
	if err = db.QueryRow(`SELECT count(*) FROM outbox_events WHERE event_type='academy.learning.completed' AND aggregate_ref=$1`, "academy/enrollment/"+enrolled.ID).Scan(&count); err != nil || count != 1 {
		t.Fatalf("completion evidence duplicated: %d %v", count, err)
	}
	if got := call(author, http.MethodPost, path, body, 200); string(got) != string(first) {
		t.Fatal("completed enrollment cannot recover exact grade")
	}
	// A dissatisfied learner files an appeal of the unchanged original grade.
	appealsQueue := "/v1/academy/review/appeals"
	var appeal academy.Appeal
	if err = json.Unmarshal(call(learner, http.MethodPost, "/v1/academy/attempts/"+attempt.ID+"/appeals", `{"reason":"Please independently review my original answer."}`, 201), &appeal); err != nil || appeal.ID == "" {
		t.Fatalf("learner appeal not persisted: %+v %v", appeal, err)
	}
	call("", http.MethodGet, appealsQueue, "", 401)
	call(author, http.MethodGet, appealsQueue, "", 403)
	call(learner, http.MethodGet, appealsQueue, "", 403)
	var reviewer, other string
	if err = db.QueryRow("SELECT gen_random_uuid()::text,gen_random_uuid()::text").Scan(&reviewer, &other); err != nil {
		t.Fatal(err)
	}
	for _, actor := range []string{reviewer, other} {
		if _, err = db.Exec("INSERT INTO identities(id) VALUES($1::uuid)", actor); err != nil {
			t.Fatal(err)
		}
	}
	for _, actor := range []string{reviewer, other, author, learner} {
		if _, err = db.Exec(`INSERT INTO academy_appeal_reviewer_grants(id,reviewer_identity_id,approval_evidence_ref,granted_by) VALUES(gen_random_uuid(),$1::uuid,'review/independent-grant','isolated-operator')`, actor); err != nil {
			t.Fatal(err)
		}
	}
	for _, actor := range []string{author, learner} {
		if got := call(actor, http.MethodGet, appealsQueue, "", 200); strings.Contains(string(got), appeal.ID) {
			t.Fatal("interested reviewer saw own appeal")
		}
	}
	checkQueue := func(actor, state string, private bool) {
		t.Helper()
		var queue struct {
			Appeals []academy.AppealReviewWork `json:"appeals"`
		}
		got := call(actor, http.MethodGet, appealsQueue, "", 200)
		if err = json.Unmarshal(got, &queue); err != nil {
			t.Fatal(err)
		}
		for _, work := range queue.Appeals {
			if work.ID != appeal.ID {
				continue
			}
			if state == "" || work.State != state || work.OriginalScore != 90 || work.AttemptID != attempt.ID {
				t.Fatalf("wrong queue work %+v", work)
			}
			if private {
				if work.ResponseText != "A private written answer" || work.OriginalEvidenceRef != "review/proof-1" || work.Reason != appeal.Reason {
					t.Fatal("assigned review lacks immutable facts")
				}
			} else if work.ResponseText != "" || work.Reason != "" || work.OriginalEvidenceRef != "" {
				t.Fatal("unassigned reviewer can read private answer")
			}
			return
		}
		if state != "" {
			t.Fatalf("queue omitted appeal: %s", got)
		}
	}
	checkQueue(reviewer, "SUBMITTED", false)
	reviewPath := appealsQueue + "/" + appeal.ID
	claim := `{"decision":"UNDER_REVIEW"}`
	call(author, http.MethodPost, reviewPath, claim, 403)
	call(learner, http.MethodPost, reviewPath, claim, 403)
	claimReceipt := call(reviewer, http.MethodPost, reviewPath, claim, 200)
	if got := call(reviewer, http.MethodPost, reviewPath, claim, 200); string(got) != string(claimReceipt) {
		t.Fatal("claim retry changed receipt")
	}
	checkQueue(reviewer, "UNDER_REVIEW", true)
	checkQueue(other, "", false)
	call(other, http.MethodPost, reviewPath, claim, 404)
	decision := `{"decision":"UPHELD","evidence_ref":"review/independent-evidence"}`
	call(reviewer, http.MethodPost, reviewPath, `{"decision":"UPHELD"}`, 400)
	final := call(reviewer, http.MethodPost, reviewPath, decision, 200)
	var appealReceipt academy.AppealReviewReceipt
	if err = json.Unmarshal(final, &appealReceipt); err != nil || appealReceipt.ID != appeal.ID || appealReceipt.AttemptID != attempt.ID || appealReceipt.State != "UPHELD" || appealReceipt.ResolvedAt == nil {
		t.Fatalf("invalid review receipt %s", final)
	}
	// Recover an ambiguous terminal response after a process restart.
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = runtimepostgres.Open(context.Background(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	handler = New(Options{Academy: store, ClientSessionKey: key})
	if recovered := readCredential(); recovered != initialCredential {
		t.Fatalf("restart changed exact certificate projection: %+v %+v", recovered, initialCredential)
	}
	if replay := call(learner, http.MethodPost, completionPath, "{}", 201); !strings.Contains(string(replay), certificate.ID) {
		t.Fatalf("idempotent completion no longer returned same certificate")
	}
	if err = db.QueryRow(`SELECT count(*) FROM outbox_events WHERE event_type='academy.learning.completed' AND aggregate_ref=$1`, "academy/enrollment/"+enrolled.ID).Scan(&count); err != nil || count != 1 {
		t.Fatalf("certificate recovery duplicated completion evidence: %d %v", count, err)
	}
	if got := call(reviewer, http.MethodPost, reviewPath, decision, 200); string(got) != string(final) {
		t.Fatal("terminal receipt drift")
	}
	call(reviewer, http.MethodPost, reviewPath, `{"decision":"REJECTED","evidence_ref":"review/overwritten"}`, 409)
	checkQueue(reviewer, "", false)
	if got := call(learner, http.MethodGet, "/v1/academy/me/appeals", "", 200); !strings.Contains(string(got), `"state":"UPHELD"`) {
		t.Fatal("learner cannot see independent decision")
	}
	if got := call(author, http.MethodPost, path, body, 200); string(got) != string(first) {
		t.Fatal("appeal rewrote original evaluation")
	}
	if err = db.QueryRow("SELECT count(*) FROM outbox_events WHERE event_type='academy.assessment.appeal.reviewed' AND aggregate_ref=$1", "academy/appeal/"+appeal.ID).Scan(&count); err != nil || count != 2 {
		t.Fatalf("appeal review events %d %v", count, err)
	}
	if _, err = db.Exec("UPDATE academy_appeal_reviewer_grants SET revoked_at=clock_timestamp() WHERE reviewer_identity_id=$1::uuid", reviewer); err != nil {
		t.Fatal(err)
	}
	call(reviewer, http.MethodGet, appealsQueue, "", 403)
	call(reviewer, http.MethodPost, reviewPath, decision, 403)
}
