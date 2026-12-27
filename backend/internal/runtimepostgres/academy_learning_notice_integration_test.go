package runtimepostgres

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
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

func TestAcademyLearningNoticeSignedPostgres(t *testing.T) {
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
	author, learner, partial, off := id(), id(), id(), id()
	execute := func(q string, args ...any) {
		t.Helper()
		if _, e := store.db.ExecContext(ctx, q, args...); e != nil {
			t.Fatal(e)
		}
	}
	for _, actor := range []string{author, learner, partial, off} {
		execute(`INSERT INTO identities(id) VALUES($1::uuid)`, actor)
	}
	all := academy.NotificationPreferences{Enabled: true, LearningUpdates: true, AssessmentResults: true, CertificateUpdates: true}
	if _, err = store.AcademySaveNotificationPreferences(learner, all); err != nil {
		t.Fatal(err)
	}
	if _, err = store.AcademySaveNotificationPreferences(partial, academy.NotificationPreferences{Enabled: true, AssessmentResults: true}); err != nil {
		t.Fatal(err)
	}
	course, err := store.AcademyCreateStandaloneDraft(author, "Synthetic learning notices course", "Isolated curriculum")
	if err != nil {
		t.Fatal(err)
	}
	mod, err := store.AcademyAddModule(author, course.ID, course.VersionID, academy.Module{Title: "Synthetic module", Ordinal: 1})
	if err != nil {
		t.Fatal(err)
	}
	reading, err := store.AcademyAddLesson(author, course.ID, course.VersionID, mod.ID, academy.Lesson{Title: "Synthetic reading", Kind: academy.Reading, Ordinal: 1, Body: "Synthetic authored text"})
	if err != nil {
		t.Fatal(err)
	}
	assessment, err := store.AcademyAddLesson(author, course.ID, course.VersionID, mod.ID, academy.Lesson{Title: "Synthetic assessment", Kind: academy.Assessment, Ordinal: 2, PassingScore: 70, RubricVersion: "notice-rubric"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.AcademyDeclareOriginalRights(author, course.ID, course.VersionID, "original/isolated-notice"); err != nil {
		t.Fatal(err)
	}
	if _, err = store.AcademyPublish(author, course.ID, course.VersionID); err != nil {
		t.Fatal(err)
	}
	if _, err = store.AcademySetCourseOffer(author, course.ID, "FREE", 0); err != nil {
		t.Fatal(err)
	}
	type journey struct {
		en          academy.Enrollment
		attempt     academy.Attempt
		certificate academy.Certificate
	}
	complete := func(actor string) journey {
		t.Helper()
		en, e := store.AcademyEnroll(actor, course.ID)
		if e != nil {
			t.Fatal(e)
		}
		if again, e := store.AcademyEnroll(actor, course.ID); e != nil || again.ID != en.ID {
			t.Fatal("enrollment replay", e)
		}
		if e = store.AcademyMarkProgress(actor, en.ID, reading.ID); e != nil {
			t.Fatal(e)
		}
		if e = store.AcademyMarkProgress(actor, en.ID, reading.ID); e != nil {
			t.Fatal(e)
		}
		a, e := store.AcademySubmitAttempt(actor, en.ID, assessment.ID, "SYNTHETIC_ANSWER_NEVER_NOTICE")
		if e != nil {
			t.Fatal(e)
		}
		if _, e = store.AcademyEvaluateAttempt(author, a.ID, "private/notice-evidence", 95); e != nil {
			t.Fatal(e)
		}
		if _, e = store.AcademyEvaluateAttempt(author, a.ID, "private/notice-evidence", 95); e != nil {
			t.Fatal(e)
		}
		cert, e := store.AcademyComplete(actor, en.ID)
		if e != nil {
			t.Fatal(e)
		}
		if replay, e := store.AcademyComplete(actor, en.ID); e != nil || replay.ID != cert.ID {
			t.Fatal("completion replay", e)
		}
		return journey{en, a, cert}
	}
	main := complete(learner)
	other := complete(partial)
	empty := complete(off)
	revoke := func(cert academy.Certificate) {
		execute(`INSERT INTO academy_cert_revocation_decisions(id,certificate_id,operator_id,reason_code,evidence_ref,step_up_audit_ref) VALUES($1::uuid,$2::uuid,$3::uuid,'SYNTHETIC_TEST','private/revocation-evidence','synthetic/step-up')`, id(), cert.ID, author)
	}
	revoke(main.certificate)
	// Current category preference only; no retroactive certificate-issued receipt.
	if _, err = store.AcademySaveNotificationPreferences(partial, academy.NotificationPreferences{Enabled: true, AssessmentResults: true, CertificateUpdates: true}); err != nil {
		t.Fatal(err)
	}
	revoke(other.certificate)
	if _, err = store.AcademySaveNotificationPreferences(off, all); err != nil {
		t.Fatal(err)
	}
	checkCount := func(actor string, expected int) {
		t.Helper()
		var n int
		err = store.db.QueryRowContext(ctx, `SELECT count(*) FROM notification_intents WHERE recipient_identity_id=$1::uuid AND academy_learning_enrollment_id IS NOT NULL`, actor).Scan(&n)
		if err != nil || n != expected {
			t.Fatalf("notice count actor %s got %d expected %d err %v", actor, n, expected, err)
		}
	}
	checkCount(learner, 7)
	checkCount(partial, 2)
	checkCount(off, 0)
	// A historical fact cannot be replayed into another receipt after later opt-in;
	// even same-owner and otherwise correctly constructed direct insertion fails.
	_, err = store.db.ExecContext(ctx, `INSERT INTO notification_intents(id,recipient_identity_id,academy_learning_enrollment_id,purpose,idempotency_key,transactional,data_class,channel_policy_version,template_version,channel_preferences,not_before,consent_basis,sensitive_preview_policy,created_at)
 VALUES($1::uuid,$2::uuid,$3::uuid,'ACADEMY_LEARNER_ENROLLED',apgic_academy_learning_notice_key($3::uuid,NULL,NULL,NULL,'ACADEMY_LEARNER_ENROLLED'),true,'TRANSACTIONAL_ACADEMY_LEARNING','academy-learning-transport-blocked-v1','academy-learning-notice-v1','{"PUSH":false,"EMAIL":false,"SMS":false}',now(),'ACADEMY_LEARNER_PREFERENCE','GENERIC_ONLY',now())`, id(), off, empty.en.ID)
	if err == nil || !strings.Contains(err.Error(), "academy learning notice requires exact current fact") {
		t.Fatalf("historical forged notice %v", err)
	}
	var intent string
	err = store.db.QueryRowContext(ctx, `SELECT id::text FROM notification_intents WHERE academy_learning_enrollment_id=$1::uuid LIMIT 1`, main.en.ID).Scan(&intent)
	if err != nil {
		t.Fatal(err)
	}
	provider := id()
	execute(`INSERT INTO connector_instances(id,capability_class,provider_kind,status,config_ref) VALUES($1::uuid,'NOTIFICATION_PROVIDER','CI_SYNTHETIC','ACTIVE','ci/learning-notice')`, provider)
	_, err = store.db.ExecContext(ctx, `INSERT INTO notification_deliveries(id,intent_id,channel,endpoint_ref,provider_instance_id,delivery_idempotency_key,state,created_at,updated_at) VALUES($1::uuid,$2::uuid,'EMAIL','synthetic',$3::uuid,$4,'PENDING',now(),now())`, id(), intent, provider, "ci-learning-delivery-"+id())
	if err == nil || !strings.Contains(err.Error(), "academy learning notification transport is not configured") {
		t.Fatalf("learning external delivery not blocked %v", err)
	}
	key := []byte(strings.Repeat("l", 48))
	api := httpapi.New(httpapi.Options{Academy: store, Specialists: store, ClientPersonal: store, ClientSessionKey: key})
	cookie := func(actor string) *http.Cookie {
		payload := base64.RawURLEncoding.EncodeToString([]byte(actor + "|" + id() + "|" + strconv.FormatInt(time.Now().Add(time.Hour).Unix(), 10)))
		data := "v2." + payload
		mac := hmac.New(sha256.New, key)
		mac.Write([]byte(data))
		return &http.Cookie{Name: "__Host-apgic_session", Value: data + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))}
	}
	if err = store.SetPlatformAdminGrant(ctx, author, "ci-operator", "synthetic learning notice observability", false); err != nil {
		t.Fatal(err)
	}
	type adminNotice struct {
		ID         string
		Status     string
		Scope      string
		ResourceID string `json:"resource_id"`
		RelatedID  string `json:"related_id"`
	}
	type adminPage struct {
		Items      []adminNotice
		NextCursor string `json:"next_cursor"`
	}
	adminRead := func(actor, expected, query string, status int) adminPage {
		t.Helper()
		r := httptest.NewRequest(http.MethodGet, "https://localhost/v1/admin/records/notifications"+query, nil)
		if actor != "" {
			r.AddCookie(cookie(actor))
		}
		if expected != "" {
			r.Header.Set("X-APGIC-Admin-Identity", expected)
		}
		w := httptest.NewRecorder()
		api.ServeHTTP(w, r)
		if w.Code != status || !strings.Contains(w.Header().Get("Cache-Control"), "no-store") {
			t.Fatalf("admin notice read %d want %d %s", w.Code, status, w.Body.String())
		}
		var page adminPage
		if status == 200 {
			if w.Header().Get("X-APGIC-Admin-Identity") != actor || json.Unmarshal(w.Body.Bytes(), &page) != nil {
				t.Fatal("admin notice scope")
			}
			for _, secret := range []string{"recipient_identity_id", "channel_preferences", "endpoint_ref", "SYNTHETIC_ANSWER", "private/revocation-evidence", main.certificate.VerificationToken} {
				if strings.Contains(w.Body.String(), secret) {
					t.Fatalf("private admin notice leaked %s", secret)
				}
			}
		}
		return page
	}
	resourceQuery := "?field=resource_id&value=" + main.en.ID
	requireStatus := func(want string) {
		t.Helper()
		page := adminRead(author, author, resourceQuery, 200)
		if len(page.Items) != 7 || page.NextCursor != "" {
			t.Fatalf("exact enrollment notices %+v", page)
		}
		for _, row := range page.Items {
			if row.Scope != "ACADEMY_LEARNING" || row.Status != want || row.ResourceID != main.en.ID {
				t.Fatalf("notice scope/status %+v want %s", row, want)
			}
		}
	}
	requireStatus("TRANSPORT_NOT_CONFIGURED")
	adminRead("", "", resourceQuery, 401)
	adminRead(learner, author, resourceQuery, 403)
	adminRead(learner, learner, resourceQuery, 403)
	adminRead(author, author, "?field=resource_id&field=id&value="+main.en.ID, 400)
	adminRead(author, author, "?field=scope&value=UNKNOWN", 403)
	// Many real canonical enrollments, not invented NotificationIntents. Exact
	// scope pagination must return all receipts without duplicates or leakage.
	for j := 0; j < 52; j++ {
		actor := id()
		execute(`INSERT INTO identities(id) VALUES($1::uuid)`, actor)
		if _, e := store.AcademySaveNotificationPreferences(actor, academy.NotificationPreferences{Enabled: true, LearningUpdates: true}); e != nil {
			t.Fatal(e)
		}
		if _, e := store.AcademyEnroll(actor, course.ID); e != nil {
			t.Fatal(e)
		}
	}
	pageOne := adminRead(author, author, "?field=scope&value=ACADEMY_LEARNING", 200)
	if len(pageOne.Items) != 50 || pageOne.NextCursor == "" {
		t.Fatalf("admin notice first page %+v", pageOne)
	}
	pageTwo := adminRead(author, author, "?field=scope&value=ACADEMY_LEARNING&after="+pageOne.NextCursor, 200)
	if len(pageTwo.Items) != 11 || pageTwo.NextCursor != "" {
		t.Fatalf("admin notice second page %+v", pageTwo)
	}
	seen := map[string]bool{}
	for _, row := range append(pageOne.Items, pageTwo.Items...) {
		if seen[row.ID] {
			t.Fatal("admin notice duplicate")
		}
		seen[row.ID] = true
	}
	if len(adminRead(author, author, "?field=related_id&value="+main.certificate.ID, 200).Items) != 2 {
		t.Fatal("certificate notice exact relationship")
	}
	// Report the audited resource, not notice body or recipient data.
	var audits int
	if err = store.db.QueryRowContext(ctx, `SELECT count(*) FROM audit_records WHERE actor_id=$1 AND action='platform.admin.read' AND resource_ref=$2 AND new_state->>'decision'='ALLOW'`, author, "notifications/resource_id/"+main.en.ID).Scan(&audits); err != nil || audits < 1 {
		t.Fatalf("admin read audit %d %v", audits, err)
	}
	path := "/v1/academy/me/learning-notices"
	read := func(actor, expected, path string, want int) academy.LearningNoticePage {
		t.Helper()
		r := httptest.NewRequest(http.MethodGet, "https://localhost"+path, nil)
		if actor != "" {
			r.AddCookie(cookie(actor))
		}
		if expected != "" {
			r.Header.Set("X-Academy-Notification-Identity", expected)
		}
		w := httptest.NewRecorder()
		api.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("notice status %d want %d %s", w.Code, want, w.Body.String())
		}
		if w.Header().Get("Cache-Control") != "private, no-store" {
			t.Fatal("private notice cache")
		}
		var out academy.LearningNoticePage
		if want == 200 {
			if json.Unmarshal(w.Body.Bytes(), &out) != nil {
				t.Fatal("invalid page")
			}
			if strings.Contains(w.Body.String(), "SYNTHETIC_ANSWER") || strings.Contains(w.Body.String(), "private/") || strings.Contains(w.Body.String(), main.certificate.VerificationToken) || strings.Contains(w.Body.String(), "\"score\"") {
				t.Fatal("private notice leaked")
			}
		}
		return out
	}
	first := read(learner, learner, path+"?limit=2", 200)
	if len(first.Items) != 2 || first.NextCursor == "" {
		t.Fatal("pagination")
	}
	next := read(learner, learner, path+"?limit=2&cursor="+first.NextCursor, 200)
	if len(next.Items) != 2 || next.Items[0].ID == first.Items[0].ID {
		t.Fatal("cursor duplicate")
	}
	read(partial, partial, path+"?cursor="+first.NextCursor, 404)
	full := read(learner, learner, path, 200)
	if len(full.Items) != 7 || full.IdentityID != learner {
		t.Fatal("owner notices missing")
	}
	p := read(partial, partial, path, 200)
	if len(p.Items) != 2 {
		t.Fatal("partial categories")
	}
	for _, n := range p.Items {
		if n.Purpose != "ACADEMY_ASSESSMENT_REVIEWED" && n.Purpose != "ACADEMY_CERTIFICATE_REVOKED" {
			t.Fatal("opt-in retroactive notice")
		}
	}
	if e := read(off, off, path, 200); len(e.Items) != 0 {
		t.Fatal("off later opt-in created backlog")
	}
	read("", "", path, 401)
	read(learner, partial, path, 403)
	read(learner, learner, path+"?limit=1&limit=2", 400)
	// An old notice is historical but not shown while the corresponding current
	// preference is disabled. Re-enabling does not create new records.
	if _, err = store.AcademySaveNotificationPreferences(learner, academy.NotificationPreferences{}); err != nil {
		t.Fatal(err)
	}
	if e := read(learner, learner, path, 200); e.Enabled || len(e.Items) != 0 {
		t.Fatal("withdrawn notice displayed")
	}
	checkCount(learner, 7)
	requireStatus("SUPPRESSED_PREFERENCE")
	if _, err = store.AcademySaveNotificationPreferences(learner, all); err != nil {
		t.Fatal(err)
	}
	if e := read(learner, learner, path, 200); len(e.Items) != 7 {
		t.Fatal("previously recorded exact receipts not recovered")
	}
	requireStatus("TRANSPORT_NOT_CONFIGURED")
	if os.Getenv("APGIC_RUN_ACADEMY_LEARNING_NOTICE_BROWSER") == "1" {
		server := httptest.NewServer(api)
		defer server.Close()
		signed := func(actor string) string { c := cookie(actor); return c.Name + "=" + c.Value }
		fixture, _ := json.Marshal(map[string]string{"owner": signed(learner), "ownerID": learner, "partial": signed(partial), "partialID": partial, "off": signed(off), "offID": off, "courseTitle": course.Title, "admin": signed(author), "adminID": author, "enrollment": main.en.ID, "intentID": intent})
		harness, e := filepath.Abs("../../../apps/web/e2e/academy-learning-notice-real.mjs")
		if e != nil {
			t.Fatal(e)
		}
		runCtx, cancel := context.WithTimeout(ctx, 3*time.Minute)
		defer cancel()
		cmd := exec.CommandContext(runCtx, "node", harness)
		cmd.Env = append(os.Environ(), "APGIC_ACADEMY_LEARNING_NOTICE_ORIGIN="+server.URL, "APGIC_ACADEMY_LEARNING_NOTICE_FIXTURE="+string(fixture))
		output, e := cmd.CombinedOutput()
		if e != nil {
			t.Fatalf("signed native/browser notices %v %s", e, output)
		}
		t.Logf("%s", output)
	}
	checkCount(learner, 7)
	checkCount(partial, 2)
	checkCount(off, 0)
	snapshot, err := store.PlatformAdminOperations(ctx, author, "")
	if err != nil {
		t.Fatal(err)
	}
	var ops struct {
		Counts map[string]int `json:"counts"`
	}
	if json.Unmarshal(snapshot, &ops) != nil || ops.Counts["academy_learning_notices_transport_blocked"] < 9 {
		t.Fatal("admin learning notice count missing")
	}
	execute(`INSERT INTO platform_account_restrictions(identity_id,restricted_by) VALUES($1::uuid,$2::uuid)`, learner, author)
	read(learner, learner, path, 403)
	requireStatus("SUPPRESSED_ACCOUNT")
	// Restriction and grant revocation are independent fences. Keep the grant
	// active for the first denial, then restore and verify access before revoke.
	execute(`INSERT INTO platform_account_restrictions(identity_id,restricted_by) VALUES($1::uuid,$2::uuid)`, author, partial)
	adminRead(author, author, resourceQuery, 403)
	execute(`UPDATE platform_account_restrictions SET restored_at=clock_timestamp() WHERE identity_id=$1::uuid`, author)
	requireStatus("SUPPRESSED_ACCOUNT")
	if err = store.SetPlatformAdminGrant(ctx, author, "ci-operator", "synthetic admin revoke", true); err != nil {
		t.Fatal(err)
	}
	adminRead(author, author, resourceQuery, 403)
}
