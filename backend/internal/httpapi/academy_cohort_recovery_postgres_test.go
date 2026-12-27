package httpapi

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/academy"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/runtimepostgres"
)

func TestAcademyCohortOwnerPaginationAndExactRecoveryPostgres(t *testing.T) {
	dsn := os.Getenv("APGIC_ORGANIZATION_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("requires isolated Academy PostgreSQL")
	}
	parsed, err := url.Parse(dsn)
	if err != nil || parsed.Hostname() != "127.0.0.1" || !strings.Contains(parsed.Path, "test") {
		t.Skip("requires loopback synthetic test database")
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
	id := func() string {
		t.Helper()
		var x string
		if e := db.QueryRow("INSERT INTO identities(id) VALUES(gen_random_uuid()) RETURNING id::text").Scan(&x); e != nil {
			t.Fatal(e)
		}
		return x
	}
	author, learner, foreign, browserLearner, stranger := id(), id(), id(), id(), id()
	course, err := store.AcademyCreateStandaloneDraft(author, "Cohort recovery", "Synthetic free course")
	if err != nil {
		t.Fatal(err)
	}
	mod, err := store.AcademyAddModule(author, course.ID, course.VersionID, academy.Module{Title: "Reading", Ordinal: 1})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.AcademyAddLesson(author, course.ID, course.VersionID, mod.ID, academy.Lesson{Title: "Synthetic lesson", Kind: academy.Reading, Ordinal: 1, Body: "Synthetic content"}); err != nil {
		t.Fatal(err)
	}
	if _, err = store.AcademyDeclareOriginalRights(author, course.ID, course.VersionID, "original/isolated-cohort"); err != nil {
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
	browserEnrollment, err := store.AcademyEnroll(browserLearner, course.ID)
	if err != nil {
		t.Fatal(err)
	}
	other, err := store.AcademyEnroll(foreign, course.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`INSERT INTO academy_cohorts(id,version_id,title,capacity,starts_at,enrollment_closes_at)
 SELECT gen_random_uuid(),$1::uuid,'Historical synthetic group '||i,2,now()-interval '2 days'-(i*interval '1 minute'),now()-interval '3 days'-(i*interval '1 minute') FROM generate_series(1,101)i`, course.VersionID); err != nil {
		t.Fatal(err)
	}
	groups := []academy.Cohort{}
	for i := 0; i < 22; i++ {
		starts := time.Now().UTC().Add(time.Duration(i+1) * time.Hour)
		g, e := store.AcademyCreateCohort(author, course.VersionID, fmt.Sprintf("Upcoming synthetic group %02d", i), 2, &starts, nil)
		if e != nil {
			t.Fatal(e)
		}
		groups = append(groups, g)
	}
	key := []byte(strings.Repeat("x", 48))
	manager, e := newClientSessionManager(key, nil)
	if e != nil {
		t.Fatal(e)
	}
	api := New(Options{Academy: store, ClientPersonal: store, Specialists: store, ClientSessionKey: key})
	call := func(who, expected, method, path, body string, want int) []byte {
		t.Helper()
		req := httptest.NewRequest(method, "https://localhost"+path, strings.NewReader(body))
		if who != "" {
			cookie, e := manager.issue(who)
			if e != nil {
				t.Fatal(e)
			}
			req.AddCookie(cookie)
		}
		if expected != "" {
			req.Header.Set("X-Academy-Identity", expected)
		}
		w := httptest.NewRecorder()
		api.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s %s => %d want %d %s", method, path, w.Code, want, w.Body.String())
		}
		return w.Body.Bytes()
	}
	path := "/v1/academy/enrollments/" + en.ID + "/cohorts"
	page := func(raw []byte) academy.LearnerCohortPage {
		t.Helper()
		var p academy.LearnerCohortPage
		if err = json.Unmarshal(raw, &p); err != nil {
			t.Fatal(err)
		}
		return p
	}
	first := page(call(learner, learner, http.MethodGet, path+"?limit=20", "", 200))
	if first.IdentityID != learner || first.EnrollmentID != en.ID || first.VersionID != course.VersionID || len(first.Cohorts) != 20 || first.Cohorts[0].ID != groups[0].ID || first.NextCursor == "" {
		t.Fatalf("historical starvation or scope: %#v", first)
	}
	second := page(call(learner, learner, http.MethodGet, path+"?limit=20&cursor="+url.QueryEscape(first.NextCursor), "", 200))
	if len(second.Cohorts) != 2 || second.Cohorts[0].ID != groups[20].ID || second.NextCursor != "" {
		t.Fatalf("second page %#v", second)
	}
	chosen := groups[21].ID
	exact := path + "?selected=" + chosen
	call(foreign, learner, http.MethodGet, exact, "", 403)
	call(foreign, foreign, http.MethodGet, exact, "", 404)
	call("", learner, http.MethodGet, exact, "", 401)
	call(foreign, foreign, http.MethodGet, "/v1/academy/enrollments/"+other.ID+"/cohorts?cursor="+url.QueryEscape(first.NextCursor), "", 404)
	call(learner, "", http.MethodGet, exact, "", 403)
	before := page(call(learner, learner, http.MethodGet, exact, "", 200))
	if len(before.Cohorts) != 1 || before.Cohorts[0].IsMember {
		t.Fatal("membership before join")
	}
	join := "/v1/academy/cohorts/" + chosen + "/join"
	body := `{"enrollment_id":"` + en.ID + `"}`
	call(learner, foreign, http.MethodPost, join, body, 403)
	// Lose the response deliberately; exact signed GET proves the same membership.
	_ = call(learner, learner, http.MethodPost, join, body, 200)
	after := page(call(learner, learner, http.MethodGet, exact, "", 200))
	if !after.Cohorts[0].IsMember || after.Cohorts[0].Members != 1 {
		t.Fatal("membership readback")
	}
	call(learner, learner, http.MethodPost, join, body, 200)
	var count int
	if err = db.QueryRow("SELECT count(*) FROM academy_cohort_memberships WHERE enrollment_id=$1::uuid", en.ID).Scan(&count); err != nil || count != 1 {
		t.Fatalf("duplicate membership %d %v", count, err)
	}
	historicalStart := time.Now().UTC().Add(3 * time.Second)
	historical, e := store.AcademyCreateCohort(author, course.VersionID, "Own historical group", 2, &historicalStart, nil)
	if e != nil {
		t.Fatal(e)
	}
	historicalPath := "/v1/academy/enrollments/" + other.ID + "/cohorts"
	call(foreign, foreign, http.MethodPost, "/v1/academy/cohorts/"+historical.ID+"/join", `{"enrollment_id":"`+other.ID+`"}`, 200)
	if wait := time.Until(historicalStart.Add(100 * time.Millisecond)); wait > 0 {
		time.Sleep(wait)
	}
	history := page(call(foreign, foreign, http.MethodGet, historicalPath+"?limit=20", "", 200))
	if len(history.Cohorts) == 0 || history.Cohorts[0].ID != historical.ID || !history.Cohorts[0].IsMember {
		t.Fatal("own historical membership hidden")
	}
	if _, err = db.Exec(`INSERT INTO platform_account_restrictions(identity_id,restricted_by) VALUES($1::uuid,$2::uuid)`, foreign, author); err != nil {
		t.Fatal(err)
	}
	call(foreign, foreign, http.MethodGet, "/v1/academy/enrollments/"+other.ID+"/cohorts?selected="+chosen, "", 404)
	if _, err = db.Exec("UPDATE store_entitlements SET state='REVOKED' WHERE id=(SELECT entitlement_id FROM academy_enrollments WHERE id=$1::uuid)", en.ID); err != nil {
		t.Fatal(err)
	}
	call(learner, learner, http.MethodGet, exact, "", 402)
	if os.Getenv("APGIC_RUN_ACADEMY_COHORT_BROWSER") == "1" {
		server := httptest.NewServer(api)
		defer server.Close()
		cookie := func(who string) string {
			c, e := manager.issue(who)
			if e != nil {
				t.Fatal(e)
			}
			return c.Name + "=" + c.Value
		}
		fixture, _ := json.Marshal(map[string]string{"learner": cookie(browserLearner), "learnerID": browserLearner, "foreign": cookie(stranger), "foreignID": stranger, "enrollment": browserEnrollment.ID, "version": course.VersionID, "courseTitle": course.Title, "cohort": chosen, "label": groups[21].Label})
		harness, e := filepath.Abs("../../../apps/web/e2e/academy-cohort-recovery-real.mjs")
		if e != nil {
			t.Fatal(e)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		cmd := exec.CommandContext(ctx, "node", harness)
		cmd.Env = append(os.Environ(), "APGIC_ACADEMY_COHORT_ORIGIN="+server.URL, "APGIC_ACADEMY_COHORT_FIXTURE="+string(fixture))
		output, e := cmd.CombinedOutput()
		if e != nil {
			t.Fatalf("real cohort browser journey %v %s", e, output)
		}
		t.Logf("%s", output)
	}
	t.Log("ACADEMY_COHORT_SIGNED_EXACT_OWNER_RECOVERY_OK")
}
