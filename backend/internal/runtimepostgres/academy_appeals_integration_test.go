package runtimepostgres

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/academy"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/httpapi"
)

// The isolated CI Academy journey creates a real store-verified enrollment
// and human-graded attempt before this test. No synthetic grade or payment
// is introduced by the appeal reviewer route.
func TestAcademyAppealIndependentReviewerAndImmutableEvidence(t *testing.T) {
	dsn := os.Getenv("APGIC_ORGANIZATION_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("isolated Academy journey database not configured")
	}
	const learner = "00000000-0000-0000-0000-00000000b003"
	const author = "00000000-0000-0000-0000-00000000b001"
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var attemptID string
	err = db.QueryRow(`SELECT a.id::text FROM academy_attempts a
 JOIN academy_enrollments e ON e.id=a.enrollment_id
 WHERE e.identity_id=$1::uuid AND a.result='PASSED'
 ORDER BY a.submitted_at DESC LIMIT 1`, learner).Scan(&attemptID)
	if err != nil {
		t.Fatalf("verified paid journey must precede appeal proof: %v", err)
	}
	store, err := Open(context.Background(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	reason := "Прошу независимую проверку выставленного результата."
	if _, err = store.AcademySubmitAppeal(author, attemptID, reason); !errors.Is(err, academy.ErrDenied) {
		t.Fatalf("author forged learner appeal: %v", err)
	}
	appeal, err := store.AcademySubmitAppeal(learner, attemptID, reason)
	if err != nil || appeal.State != "SUBMITTED" {
		t.Fatalf("graded learner cannot appeal: %+v %v", appeal, err)
	}
	if _, err = store.AcademySubmitAppeal(learner, attemptID, reason); !errors.Is(err, academy.ErrConflict) {
		t.Fatalf("duplicate appeal accepted: %v", err)
	}
	foreign, err := store.AcademyMyAppeals(author)
	if err != nil || len(foreign) != 0 {
		t.Fatalf("author enumerated learner's appeals: %+v %v", foreign, err)
	}
	reviewer, err := academyID()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("INSERT INTO identities(id) VALUES($1::uuid)", reviewer); err != nil {
		t.Fatal(err)
	}
	if err = store.AcademyReviewAppeal(reviewer, appeal.ID, "UNDER_REVIEW", ""); !errors.Is(err, academy.ErrDenied) {
		t.Fatalf("unprovisioned reviewer was admitted: %v", err)
	}
	if err = store.AcademyReviewAppeal(author, appeal.ID, "UNDER_REVIEW", ""); !errors.Is(err, academy.ErrDenied) {
		t.Fatalf("course author reviewed own appeal: %v", err)
	}
	grantID, err := academyID()
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`INSERT INTO academy_appeal_reviewer_grants
 (id,reviewer_identity_id,approval_evidence_ref,granted_by)
 VALUES($1::uuid,$2::uuid,'academy/reviewer/approved-by-operator','ci-authorized-operator')`, grantID, reviewer)
	if err != nil {
		t.Fatal(err)
	}
	secondReviewer, e := academyID()
	if e != nil {
		t.Fatal(e)
	}
	secondGrant, e := academyID()
	if e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec("INSERT INTO identities(id) VALUES($1::uuid)", secondReviewer); e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec(`INSERT INTO academy_appeal_reviewer_grants(id,reviewer_identity_id,approval_evidence_ref,granted_by)
	VALUES($1::uuid,$2::uuid,'academy/reviewer/approved-by-operator','ci-authorized-operator')`, secondGrant, secondReviewer); e != nil {
		t.Fatal(e)
	}
	key := []byte("isolated-independent-appeal-review-owner-key-0001")
	sign := func(id string) *http.Cookie {
		t.Helper()
		nonce, e := academyID()
		if e != nil {
			t.Fatal(e)
		}
		payload := "v2." + base64.RawURLEncoding.EncodeToString([]byte(fmt.Sprintf("%s|%s|%d", id, nonce, time.Now().Add(time.Hour).Unix())))
		mac := hmac.New(sha256.New, key)
		mac.Write([]byte(payload))
		return &http.Cookie{Name: "__Host-apgic_session", Value: payload + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))}
	}
	ownerCookie, otherCookie := sign(reviewer), sign(secondReviewer)
	api := httpapi.New(httpapi.Options{Academy: store, ClientSessionKey: key})
	path := "/v1/academy/review/appeals/" + appeal.ID + "/confirmed-owner"
	queuePath := "/v1/academy/review/appeals/confirmed-owner"
	send := func(method, path, body, expected string, cookie *http.Cookie, want int) string {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.AddCookie(cookie)
		if expected != "" {
			r.Header.Set("X-Academy-Identity", expected)
		}
		w := httptest.NewRecorder()
		api.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s: %d want %d %s", method, path, w.Code, want, w.Body.String())
		}
		return w.Body.String()
	}
	decision := func(attempt, choice, evidence string) string {
		raw, _ := json.Marshal(map[string]string{"attempt_id": attempt, "decision": choice, "evidence_ref": evidence})
		return string(raw)
	}
	claim := decision(attemptID, "UNDER_REVIEW", "")
	raw := send("GET", queuePath, "", "", ownerCookie, 200)
	if !strings.Contains(raw, reviewer) || !strings.Contains(raw, appeal.ID) || strings.Contains(raw, reason) {
		t.Fatal("unclaimed queue leaked reason or lost identity")
	}
	send("POST", path, claim, reviewer, otherCookie, 403)
	send("POST", path, claim, "", ownerCookie, 403)
	send("POST", path, decision(secondReviewer, "UNDER_REVIEW", ""), reviewer, ownerCookie, 409)
	send("GET", path, "", reviewer, ownerCookie, 404)
	send("POST", path, claim, reviewer, ownerCookie, 200)
	raw = send("GET", path, "", reviewer, ownerCookie, 200)
	if !strings.Contains(raw, `"state":"UNDER_REVIEW"`) || !strings.Contains(raw, attemptID) {
		t.Fatal("claim receipt missing")
	}
	send("GET", path, "", secondReviewer, otherCookie, 404)
	raw = send("GET", queuePath, "", reviewer, ownerCookie, 200)
	if !strings.Contains(raw, reason) {
		t.Fatal("assigned reviewer cannot read learner reason")
	}
	resolution := decision(attemptID, "REJECTED", "academy/appeal/reviewed-evidence")
	send("POST", path, resolution, reviewer, ownerCookie, 200)
	raw = send("GET", path, "", reviewer, ownerCookie, 200)
	if !strings.Contains(raw, `"state":"REJECTED"`) || !strings.Contains(raw, "academy/appeal/reviewed-evidence") {
		t.Fatal("terminal receipt missing")
	}
	raw = send("GET", queuePath, "", reviewer, ownerCookie, 200)
	if strings.Contains(raw, appeal.ID) {
		t.Fatal("terminal appeal left in actionable queue")
	}
	send("GET", path, "", secondReviewer, otherCookie, 404)
	if _, e = db.Exec("INSERT INTO platform_account_restrictions(identity_id,restricted_by) VALUES($1::uuid,$2::uuid)", reviewer, author); e != nil {
		t.Fatal(e)
	}
	send("GET", path, "", reviewer, ownerCookie, 403)
	send("GET", queuePath, "", reviewer, ownerCookie, 403)
	send("POST", path, resolution, reviewer, ownerCookie, 403)
	if _, e = db.Exec("UPDATE platform_account_restrictions SET restored_at=GREATEST(clock_timestamp(),restricted_at) WHERE identity_id=$1::uuid", reviewer); e != nil {
		t.Fatal(e)
	}
	if err = store.AcademyReviewAppeal(reviewer, appeal.ID, "REJECTED", "academy/appeal/reviewed-evidence"); err != nil {
		t.Fatalf("legacy identical replay changed: %v", err)
	}
	if err = store.AcademyReviewAppeal(reviewer, appeal.ID, "UPHELD", "academy/appeal/overwrite"); !errors.Is(err, academy.ErrState) {
		t.Fatalf("immutable resolution was overwritten: %v", err)
	}
	if _, err = db.Exec("UPDATE academy_assessment_appeals SET reason='This is a valid length but unauthorized rewrite of the appeal' WHERE id=$1::uuid", appeal.ID); err == nil {
		t.Fatal("direct SQL rewrote learner appeal evidence")
	}
	if _, err = db.Exec("DELETE FROM academy_assessment_appeals WHERE id=$1::uuid", appeal.ID); err == nil {
		t.Fatal("direct SQL deleted immutable appeal")
	}
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = Open(context.Background(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	appeals, err := store.AcademyMyAppeals(learner)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, item := range appeals {
		if item.ID == appeal.ID {
			found = true
			if item.State != "REJECTED" || item.ResolvedAt == nil || item.Reason != reason {
				t.Fatalf("appeal outcome lost after restart: %+v", item)
			}
		}
	}
	if !found {
		t.Fatal("durable independent review missing from learner history")
	}
}
