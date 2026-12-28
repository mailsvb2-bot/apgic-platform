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

// Dedicated isolated migrated PostgreSQL fixture; all certificates arise from
// the existing author/enrollment/progress/completion owners, never raw inserts.
func TestAcademyCertificateHistorySignedPostgres(t *testing.T) {
	dsn := os.Getenv("APGIC_CERTIFICATE_HISTORY_TEST_DATABASE_URL")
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
	author, learner, foreign, deleting := id(), id(), id(), id()
	for _, actor := range []string{author, learner, foreign, deleting} {
		if _, e := store.db.ExecContext(ctx, `INSERT INTO identities(id) VALUES($1::uuid)`, actor); e != nil {
			t.Fatal(e)
		}
	}
	complete := func(actor, courseID, lessonID string) academy.Certificate {
		t.Helper()
		en, e := store.AcademyEnroll(actor, courseID)
		if e != nil {
			t.Fatal(e)
		}
		if e = store.AcademyMarkProgress(actor, en.ID, lessonID); e != nil {
			t.Fatal(e)
		}
		cert, e := store.AcademyComplete(actor, en.ID)
		if e != nil {
			t.Fatal(e)
		}
		return cert
	}
	var oldest, other, deletingCert academy.Certificate
	for i := 0; i < 101; i++ {
		course, e := store.AcademyCreateStandaloneDraft(author, fmt.Sprintf("Synthetic credential %03d", i), "Isolated owned history")
		if e != nil {
			t.Fatal(e)
		}
		mod, e := store.AcademyAddModule(author, course.ID, course.VersionID, academy.Module{Title: "Synthetic module", Ordinal: 1})
		if e != nil {
			t.Fatal(e)
		}
		lesson, e := store.AcademyAddLesson(author, course.ID, course.VersionID, mod.ID, academy.Lesson{Title: "Synthetic reading", Kind: academy.Reading, Ordinal: 1, Body: "Synthetic content"})
		if e != nil {
			t.Fatal(e)
		}
		if _, e = store.AcademyDeclareOriginalRights(author, course.ID, course.VersionID, "original/synthetic-credential"); e != nil {
			t.Fatal(e)
		}
		if _, e = store.AcademyPublish(author, course.ID, course.VersionID); e != nil {
			t.Fatal(e)
		}
		if _, e = store.AcademySetCourseOffer(author, course.ID, "FREE", 0); e != nil {
			t.Fatal(e)
		}
		cert := complete(learner, course.ID, lesson.ID)
		if i == 0 {
			oldest = cert
			other = complete(foreign, course.ID, lesson.ID)
			deletingCert = complete(deleting, course.ID, lesson.ID)
		}
	}
	legacy, err := store.AcademyMyCertificates(learner)
	if err != nil || len(legacy) != 100 {
		t.Fatalf("legacy bounded history mismatch %d %v", len(legacy), err)
	}
	for _, cert := range legacy {
		if cert.ID == oldest.ID {
			t.Fatal("fixture oldest not beyond legacy cap")
		}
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
	request := func(method, path, actor, expected string, want int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, "https://localhost"+path, nil)
		if actor != "" {
			r.AddCookie(cookie(actor))
		}
		if expected != "" {
			r.Header.Set("X-Academy-Identity", expected)
		}
		w := httptest.NewRecorder()
		api.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s status %d want %d %s", method, path, w.Code, want, w.Body.String())
		}
		return w
	}
	base := "/v1/academy/me/certificates?limit=20"
	seen := map[string]bool{}
	after := ""
	for i := 0; i < 6; i++ {
		path := base
		if after != "" {
			path += "&after=" + after
		}
		w := request("GET", path, learner, learner, 200)
		var page academy.LearnerCertificatePage
		if json.Unmarshal(w.Body.Bytes(), &page) != nil || page.IdentityID != learner {
			t.Fatal("unbound page")
		}
		if len(page.Certificates) == 0 || len(page.Certificates) > 20 {
			t.Fatal("invalid page")
		}
		for _, cert := range page.Certificates {
			if seen[cert.ID] || cert.ID == other.ID {
				t.Fatal("duplicate/foreign certificate")
			}
			seen[cert.ID] = true
		}
		after = page.NextCursor
		if i < 5 && after != page.Certificates[len(page.Certificates)-1].ID {
			t.Fatal("invalid continuation")
		}
	}
	if len(seen) != 101 || !seen[oldest.ID] || after != "" {
		t.Fatal("incomplete bounded history")
	}
	request("GET", base+"&after="+other.ID, learner, learner, 404)
	request("GET", base+"&after="+oldest.ID, foreign, learner, 403)
	request("GET", base+"&after="+oldest.ID, foreign, "", 403)
	exact := "/v1/academy/enrollments/" + oldest.EnrollmentID + "/certificate"
	finish := "/v1/academy/enrollments/" + oldest.EnrollmentID + "/complete"
	request("GET", exact, foreign, foreign, 404)
	request("GET", exact, learner, foreign, 403)
	request("POST", finish, learner, foreign, 403)
	request("POST", finish+"/confirmed-owner", learner, "", 403)
	request("POST", finish+"/confirmed-owner", learner, foreign, 403)
	request("POST", finish+"/confirmed-owner", learner, learner, 201)
	// Revoke the exact non-cash entitlement through its guarded lifecycle,
	// never rewrite a terminal COMPLETED enrollment. Historical credentials
	// are independent of current learning access.
	revoked, err := store.db.ExecContext(ctx, `UPDATE store_entitlements SET state='REVOKED',updated_at=clock_timestamp()
 WHERE id=(SELECT entitlement_id FROM academy_enrollments WHERE id=$1::uuid AND identity_id=$2::uuid)
 AND kind='FREE' AND state='ACTIVE' AND verification_id IS NULL`, oldest.EnrollmentID, learner)
	if err != nil {
		t.Fatal(err)
	}
	if affected, e := revoked.RowsAffected(); e != nil || affected != 1 {
		t.Fatalf("exact free entitlement revocation %d %v", affected, e)
	}
	var enrollmentState string
	var accessActive bool
	if err = store.db.QueryRowContext(ctx, `SELECT state,academy_entitlement_is_active(entitlement_id)
 FROM academy_enrollments WHERE id=$1::uuid AND identity_id=$2::uuid`, oldest.EnrollmentID, learner).Scan(&enrollmentState, &accessActive); err != nil || enrollmentState != "COMPLETED" || accessActive {
		t.Fatalf("revocation rewrote completion or retained access: %s %t %v", enrollmentState, accessActive, err)
	}
	if _, e := store.AcademyLearning(learner, oldest.EnrollmentID); !errors.Is(e, academy.ErrEntitlement) {
		t.Fatalf("revoked free entitlement retained learning access: %v", e)
	}
	w := request("GET", exact, learner, learner, 200)
	var receipt struct {
		academy.LearnerCertificate
		IdentityID string `json:"identity_id"`
	}
	if json.Unmarshal(w.Body.Bytes(), &receipt) != nil || receipt.IdentityID != learner || receipt.ID != oldest.ID || receipt.LearningAccessState != "REVOKED" {
		t.Fatal("historical receipt changed")
	}
	if replay, e := store.AcademyComplete(learner, oldest.EnrollmentID); e != nil || replay.ID != oldest.ID {
		t.Fatalf("idempotent historical replay %v", e)
	}
	if os.Getenv("APGIC_RUN_ACADEMY_CERTIFICATE_BROWSER") == "1" {
		server := httptest.NewServer(api)
		defer server.Close()
		signed := func(actor string) string { c := cookie(actor); return c.Name + "=" + c.Value }
		fixture, e := json.Marshal(map[string]string{"learner": signed(learner), "learnerID": learner, "foreign": signed(foreign), "foreignID": foreign, "oldest": oldest.ID, "enrollment": oldest.EnrollmentID, "title": receipt.CourseTitle})
		if e != nil {
			t.Fatal(e)
		}
		harness, e := filepath.Abs("../../../apps/web/e2e/academy-certificate-history-real.mjs")
		if e != nil {
			t.Fatal(e)
		}
		runCtx, cancel := context.WithTimeout(ctx, 3*time.Minute)
		defer cancel()
		cmd := exec.CommandContext(runCtx, "node", harness)
		cmd.Env = append(os.Environ(), "APGIC_CERTIFICATE_HISTORY_ORIGIN="+server.URL, "APGIC_CERTIFICATE_HISTORY_FIXTURE="+string(fixture))
		output, e := cmd.CombinedOutput()
		if e != nil {
			t.Fatalf("signed native/browser certificate history %v %s", e, output)
		}
		t.Logf("%s", output)
	}
	if _, err = store.db.ExecContext(ctx, `INSERT INTO platform_account_restrictions(identity_id,restricted_by) VALUES($1::uuid,$2::uuid)`, learner, author); err != nil {
		t.Fatal(err)
	}
	if _, e := store.AcademyMyCertificatePage(learner, "", 20); !errors.Is(e, academy.ErrDenied) {
		t.Fatalf("restricted history %v", e)
	}
	if _, e := store.AcademyEnrollmentCertificate(learner, oldest.EnrollmentID); !errors.Is(e, academy.ErrNotFound) {
		t.Fatalf("restricted exact %v", e)
	}
	if _, e := store.AcademyComplete(learner, oldest.EnrollmentID); !errors.Is(e, academy.ErrNotFound) {
		t.Fatalf("restricted replay %v", e)
	}
	if _, e := store.SubmitAccountDeletionRequest(ctx, deleting, "WEB"); e != nil {
		t.Fatal(e)
	}
	if _, e := store.ConfirmAccountDeletionFromSession(ctx, deleting, "session:"+id()); e != nil {
		t.Fatal(e)
	}
	if _, e := store.AcademyMyCertificatePage(deleting, "", 20); !errors.Is(e, academy.ErrDenied) {
		t.Fatalf("deleting history %v", e)
	}
	if _, e := store.AcademyEnrollmentCertificate(deleting, deletingCert.EnrollmentID); !errors.Is(e, academy.ErrNotFound) {
		t.Fatalf("deleting exact %v", e)
	}
	if _, e := store.AcademyComplete(deleting, deletingCert.EnrollmentID); !errors.Is(e, academy.ErrNotFound) {
		t.Fatalf("deleting replay %v", e)
	}
	// Public verifier remains anonymous and does not expose identity or grant qualification.
	w = request("GET", oldest.VerificationURL, "", "", 200)
	if strings.Contains(w.Body.String(), learner) || !strings.Contains(w.Body.String(), "NOT_GRANTED") {
		t.Fatal("public verification exposed private scope")
	}
}
