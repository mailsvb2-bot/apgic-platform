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
	execCommand "os/exec"
	"path/filepath"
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
	proveAcademyAppealRestrictionRace(t, db, learner, author, func() error {
		_, err := store.AcademySubmitAppeal(learner, attemptID, reason)
		if !errors.Is(err, academy.ErrDenied) {
			return fmt.Errorf("restricted learner submit: %v", err)
		}
		return nil
	})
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
	proveAcademyAppealRestrictionRace(t, db, reviewer, author, func() error {
		r := httptest.NewRequest("POST", path, strings.NewReader(claim))
		r.AddCookie(ownerCookie)
		r.Header.Set("X-Academy-Identity", reviewer)
		w := httptest.NewRecorder()
		api.ServeHTTP(w, r)
		if w.Code != 403 {
			return fmt.Errorf("restricted signed reviewer claim: %d %s", w.Code, w.Body.String())
		}
		return nil
	})
	var state string
	var claimedBy sql.NullString
	if e = db.QueryRow("SELECT state,independent_reviewer_id::text FROM academy_assessment_appeals WHERE id=$1::uuid", appeal.ID).Scan(&state, &claimedBy); e != nil || state != "SUBMITTED" || claimedBy.Valid {
		t.Fatalf("restricted claim changed canonical appeal: %s %v %v", state, claimedBy, e)
	}
	const evidence = "academy/appeal/reviewed-evidence"
	resolution := decision(attemptID, "REJECTED", evidence)
	if os.Getenv("APGIC_RUN_ACADEMY_APPEAL_BROWSER") == "1" {
		server := httptest.NewServer(api)
		defer server.Close()
		payload, _ := json.Marshal(map[string]string{"owner": ownerCookie.Name + "=" + ownerCookie.Value, "other": otherCookie.Name + "=" + otherCookie.Value, "ownerID": reviewer, "otherID": secondReviewer, "id": appeal.ID, "attemptID": attemptID, "reason": reason, "evidence": evidence})
		harness, e := filepath.Abs("../../../apps/web/e2e/academy-appeal-real.mjs")
		if e != nil {
			t.Fatal(e)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		cmd := execCommand.CommandContext(ctx, "node", harness)
		cmd.Env = append(os.Environ(), "APGIC_APPEAL_TEST_ORIGIN="+server.URL, "APGIC_APPEAL_TEST_FIXTURE="+string(payload))
		output, e := cmd.CombinedOutput()
		if e != nil {
			t.Fatalf("signed Academy appeal journey %v %s", e, output)
		}
		t.Logf("%s", output)
	} else {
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
		send("POST", path, resolution, reviewer, ownerCookie, 200)
	}
	var reviewedEvents int
	if e = db.QueryRow("SELECT count(*) FROM outbox_events WHERE aggregate_ref=$1 AND event_type='academy.assessment.appeal.reviewed'", "academy/appeal/"+appeal.ID).Scan(&reviewedEvents); e != nil || reviewedEvents != 2 {
		t.Fatalf("expected claim and one immutable decision, events=%d %v", reviewedEvents, e)
	}
	raw = send("GET", path, "", reviewer, ownerCookie, 200)
	if !strings.Contains(raw, `"state":"REJECTED"`) || !strings.Contains(raw, "academy/appeal/reviewed-evidence") {
		t.Fatal("terminal receipt missing")
	}
	raw = send("GET", queuePath, "", reviewer, ownerCookie, 200)
	if strings.Contains(raw, appeal.ID) {
		t.Fatal("terminal appeal left in actionable queue")
	}
	send("GET", path, "", secondReviewer, otherCookie, 404)
	if _, e = db.Exec("UPDATE platform_account_restrictions SET restricted_at=clock_timestamp(),restored_at=NULL WHERE identity_id=$1::uuid AND restricted_by=$2::uuid", reviewer, author); e != nil {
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
	// Run the actual deletion owner while the appeal current-account gate is
	// held. It must wait on the shared canonical advisory lock, not on an
	// appeal-specific lock or an inverted deletion request row lock.
	func() {
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer cancel()
		if _, e := store.SubmitAccountDeletionRequest(ctx, secondReviewer, "WEB"); e != nil {
			t.Fatal(e)
		}
		guard, e := db.BeginTx(ctx, nil)
		if e != nil {
			t.Fatal(e)
		}
		defer guard.Rollback()
		var pid int
		if e = guard.QueryRowContext(ctx, "SELECT pg_backend_pid()").Scan(&pid); e != nil {
			t.Fatal(e)
		}
		if e = academyAppealActorGuard(ctx, guard, secondReviewer); e != nil {
			t.Fatal(e)
		}
		done := make(chan error, 1)
		go func() {
			receipt, e := store.ConfirmAccountDeletionFromSession(ctx, secondReviewer, "session:"+strings.Repeat("a", 48))
			if e == nil && receipt.State != "IDENTITY_RECONFIRMED" {
				e = fmt.Errorf("deletion state %s", receipt.State)
			}
			done <- e
		}()
		waitAcademyAppealOwnerBlocked(t, ctx, db, pid, done)
		if e = guard.Commit(); e != nil {
			t.Fatal(e)
		}
		select {
		case e = <-done:
			if e != nil {
				t.Fatal(e)
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}()
	send("GET", queuePath, "", secondReviewer, otherCookie, 403)
	send("GET", path, "", secondReviewer, otherCookie, 403)
	send("POST", path, claim, secondReviewer, otherCookie, 403)
	learnerCookie := sign(learner)
	if _, e = db.Exec("UPDATE platform_account_restrictions SET restricted_at=clock_timestamp(),restored_at=NULL WHERE identity_id=$1::uuid", learner); e != nil {
		t.Fatal(e)
	}
	send("GET", "/v1/academy/me/appeals", "", "", learnerCookie, 403)
	if _, e = db.Exec("UPDATE platform_account_restrictions SET restored_at=GREATEST(clock_timestamp(),restricted_at) WHERE identity_id=$1::uuid", learner); e != nil {
		t.Fatal(e)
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

// Poll actual PostgreSQL lock ownership, not wall-clock sleep. If the operation
// returns before the competing canonical lock releases, the old race is proven.
func waitAcademyAppealOwnerBlocked(t *testing.T, ctx context.Context, db *sql.DB, pid int, done <-chan error) {
	t.Helper()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		var blocked bool
		if e := db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM pg_stat_activity WHERE $1=ANY(pg_blocking_pids(pid)))", pid).Scan(&blocked); e != nil {
			t.Fatal(e)
		}
		if blocked {
			return
		}
		select {
		case e := <-done:
			t.Fatalf("operation bypassed canonical identity lock: %v", e)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-ticker.C:
		}
	}
}

// Synthetic restriction fixture uses the same canonical advisory and identity
// row locks as platform_admin_accounts.go. No provider, payment or production.
func proveAcademyAppealRestrictionRace(t *testing.T, db *sql.DB, actor, admin string, run func() error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	lock, e := db.BeginTx(ctx, nil)
	if e != nil {
		t.Fatal(e)
	}
	defer lock.Rollback()
	var pid int
	if e = lock.QueryRowContext(ctx, "SELECT pg_backend_pid()").Scan(&pid); e != nil {
		t.Fatal(e)
	}
	if _, e = lock.ExecContext(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1,7301))", actor); e != nil {
		t.Fatal(e)
	}
	if _, e = lock.ExecContext(ctx, "SELECT id FROM identities WHERE id=$1::uuid FOR UPDATE", actor); e != nil {
		t.Fatal(e)
	}
	done := make(chan error, 1)
	go func() { done <- run() }()
	waitAcademyAppealOwnerBlocked(t, ctx, db, pid, done)
	if _, e = lock.ExecContext(ctx, "INSERT INTO platform_account_restrictions(identity_id,restricted_by) VALUES($1::uuid,$2::uuid)", actor, admin); e != nil {
		t.Fatal(e)
	}
	if e = lock.Commit(); e != nil {
		t.Fatal(e)
	}
	select {
	case e = <-done:
		if e != nil {
			t.Fatal(e)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if _, e = db.ExecContext(ctx, "UPDATE platform_account_restrictions SET restored_at=GREATEST(clock_timestamp(),restricted_at) WHERE identity_id=$1::uuid", actor); e != nil {
		t.Fatal(e)
	}
}

// Free isolated curriculum exercises more than one bounded page through the
// existing Academy owners; no fabricated payment or production record.
func TestAcademyAppealIndependentReviewerAndImmutableEvidencePagination(t *testing.T) {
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
	author, learner, reviewer := id(), id(), id()
	for _, actor := range []string{author, learner, reviewer} {
		if _, err = store.db.ExecContext(ctx, `INSERT INTO identities(id) VALUES($1::uuid)`, actor); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = store.db.ExecContext(ctx, `INSERT INTO academy_appeal_reviewer_grants(id,reviewer_identity_id,approval_evidence_ref,granted_by) VALUES($1::uuid,$2::uuid,'academy/test-page','ci-authorized-operator')`, id(), reviewer); err != nil {
		t.Fatal(err)
	}
	course, err := store.AcademyCreateStandaloneDraft(author, "Synthetic appeal pagination", "Synthetic free curriculum")
	if err != nil {
		t.Fatal(err)
	}
	module, err := store.AcademyAddModule(author, course.ID, course.VersionID, academy.Module{Title: "Assessments", Ordinal: 1})
	if err != nil {
		t.Fatal(err)
	}
	lessons := []academy.Lesson{}
	for i := 1; i <= 102; i++ {
		l, e := store.AcademyAddLesson(author, course.ID, course.VersionID, module.ID, academy.Lesson{Title: fmt.Sprintf("Appeal task %03d", i), Kind: academy.Assessment, Ordinal: i, PassingScore: 70, RubricVersion: "page-v1"})
		if e != nil {
			t.Fatal(e)
		}
		lessons = append(lessons, l)
	}
	if _, err = store.AcademyDeclareOriginalRights(author, course.ID, course.VersionID, "original/isolated-appeals"); err != nil {
		t.Fatal(err)
	}
	if _, err = store.AcademyPublish(author, course.ID, course.VersionID); err != nil {
		t.Fatal(err)
	}
	if _, err = store.AcademySetCourseOffer(author, course.ID, "FREE", 0); err != nil {
		t.Fatal(err)
	}
	en, err := store.AcademyEnroll(learner, course.ID)
	if err != nil {
		t.Fatal(err)
	}
	wanted := map[string]bool{}
	for _, l := range lessons {
		a, e := store.AcademySubmitAttempt(learner, en.ID, l.ID, "Synthetic assessment answer")
		if e != nil {
			t.Fatal(e)
		}
		if _, e = store.AcademyEvaluateAttempt(author, a.ID, "private/isolated-review", 50); e != nil {
			t.Fatal(e)
		}
		appeal, e := store.AcademySubmitAppeal(learner, a.ID, "Independent synthetic appeal review requested")
		if e != nil {
			t.Fatal(e)
		}
		wanted[appeal.ID] = true
	}
	key := []byte("isolated-independent-appeal-pagination-key-0001")
	sign := func(actor string) *http.Cookie {
		payload := "v2." + base64.RawURLEncoding.EncodeToString([]byte(fmt.Sprintf("%s|%s|%d", actor, id(), time.Now().Add(time.Hour).Unix())))
		mac := hmac.New(sha256.New, key)
		mac.Write([]byte(payload))
		return &http.Cookie{Name: "__Host-apgic_session", Value: payload + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))}
	}
	api := httpapi.New(httpapi.Options{Academy: store, ClientSessionKey: key})
	cookie := sign(reviewer)
	read := func(after, expected string, status int) ([]academy.AppealReviewWork, string) {
		t.Helper()
		r := httptest.NewRequest("GET", "/v1/academy/review/appeals/confirmed-owner"+after, nil)
		r.AddCookie(cookie)
		if expected != "" {
			r.Header.Set("X-Academy-Identity", expected)
		}
		w := httptest.NewRecorder()
		api.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("page status %d want %d %s", w.Code, status, w.Body.String())
		}
		if status != 200 {
			return nil, ""
		}
		var page struct {
			Identity string                     `json:"identity_id"`
			Appeals  []academy.AppealReviewWork `json:"appeals"`
			Next     string                     `json:"next_cursor"`
		}
		if json.Unmarshal(w.Body.Bytes(), &page) != nil || page.Identity != reviewer {
			t.Fatal("wrong page")
		}
		return page.Appeals, page.Next
	}
	first, next := read("", "", 200)
	if len(first) != 100 || next == "" {
		t.Fatalf("first page %d next %q", len(first), next)
	}
	read("?after="+next, "", 403)
	read("?after=wrong", reviewer, 400)
	read("?after="+next+"&after="+next, reviewer, 400)
	found := map[string]bool{}
	visit := func(items []academy.AppealReviewWork) {
		for _, w := range items {
			if found[w.ID] {
				t.Fatalf("duplicate %s", w.ID)
			}
			found[w.ID] = true
			if w.State == "SUBMITTED" && (w.Reason != "" || w.ResponseText != "" || w.OriginalEvidenceRef != "") {
				t.Fatal("unclaimed queue returned answer")
			}
		}
	}
	visit(first)
	cursor := next
	for cursor != "" {
		page, following := read("?after="+cursor, reviewer, 200)
		visit(page)
		cursor = following
	}
	for target := range wanted {
		if !found[target] {
			t.Fatalf("missing appeal %s", target)
		}
	}
	last := first[len(first)-1]
	if last.State != "SUBMITTED" {
		t.Fatal("unexpected fixture anchor state")
	}
	if _, err = store.AcademyReviewAppealReceiptExpected(reviewer, last.ID, last.AttemptID, "UNDER_REVIEW", ""); err != nil {
		t.Fatal(err)
	}
	read("?after="+next, reviewer, 409)
	refreshed, _ := read("", reviewer, 200)
	if refreshed[0].ID != last.ID || refreshed[0].State != "UNDER_REVIEW" || refreshed[0].Reason == "" {
		t.Fatal("claimed appeal not returned first")
	}
}
