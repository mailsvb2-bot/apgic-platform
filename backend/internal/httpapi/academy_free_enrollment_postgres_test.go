package httpapi

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/academy"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/runtimepostgres"
)

func TestAcademyExactFreeEnrollmentPostgres(t *testing.T) {
	dsn := os.Getenv("APGIC_ACADEMY_FREE_ENROLLMENT_TEST_DATABASE_URL")
	parsed, err := url.Parse(dsn)
	if dsn == "" || err != nil || parsed.Hostname() != "127.0.0.1" || !strings.Contains(parsed.Path, "test") {
		t.Skip("requires isolated migrated database")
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
	author, buyer, foreign := id(), id(), id()
	prepare := func(c academy.Course, title string) {
		t.Helper()
		m, e := store.AcademyAddModule(author, c.ID, c.VersionID, academy.Module{Title: "Reading", Ordinal: 1})
		if e != nil {
			t.Fatal(e)
		}
		if _, e = store.AcademyAddLesson(author, c.ID, c.VersionID, m.ID, academy.Lesson{Title: title, Kind: academy.Reading, Ordinal: 1, Body: "Synthetic exact version evidence"}); e != nil {
			t.Fatal(e)
		}
		if _, e = store.AcademyDeclareOriginalRights(author, c.ID, c.VersionID, "original/isolated-free-enrollment"); e != nil {
			t.Fatal(e)
		}
	}
	create := func(title string) (academy.Course, academy.Course) {
		t.Helper()
		c, e := store.AcademyCreateStandaloneDraft(author, title, "")
		if e != nil {
			t.Fatal(e)
		}
		prepare(c, title+" first lesson")
		if _, e = store.AcademySetCourseOffer(author, c.ID, "FREE", 0); e != nil {
			t.Fatal(e)
		}
		if c, e = store.AcademyPublish(author, c.ID, c.VersionID); e != nil {
			t.Fatal(e)
		}
		draft, e := store.AcademyNewVersion(author, c.ID)
		if e != nil {
			t.Fatal(e)
		}
		prepare(draft, title+" second lesson")
		return c, draft
	}
	course, draft := create("Exact free course")
	key := []byte(strings.Repeat("x", 48))
	manager, e := newClientSessionManager(key, nil)
	if e != nil {
		t.Fatal(e)
	}
	api := New(Options{Academy: store, ClientPersonal: store, Specialists: store, ClientSessionKey: key})
	path := func(c academy.Course) string { return "/v1/academy/courses/" + c.ID + "/enroll-free" }
	req := func(method, path, actor, expected, body, origin string, duplicate bool) (int, string) {
		r := httptest.NewRequest(method, "https://localhost"+path, strings.NewReader(body))
		if actor != "" {
			c, e := manager.issue(actor)
			if e != nil {
				panic(e)
			}
			r.AddCookie(c)
		}
		if expected != "" {
			r.Header.Set("X-Academy-Identity", expected)
		}
		if duplicate {
			r.Header.Add("X-Academy-Identity", expected)
		}
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		w := httptest.NewRecorder()
		api.ServeHTTP(w, r)
		if w.Header().Get("Cache-Control") != "private, no-store" {
			panic("private cache missing")
		}
		return w.Code, w.Body.String()
	}
	body := func(version string) string { return fmt.Sprintf(`{"version_id":%q}`, version) }
	expect := func(method, path, actor, expected, input string, status int) academy.Enrollment {
		t.Helper()
		code, raw := req(method, path, actor, expected, input, "", false)
		if code != status {
			t.Fatalf("%s %s: %d want %d %s", method, path, code, status, raw)
		}
		var row academy.Enrollment
		if status == 200 || status == 201 {
			if e := json.Unmarshal([]byte(raw), &row); e != nil {
				t.Fatal(e)
			}
		}
		return row
	}
	counts := func(who string, c academy.Course) (int, int) {
		t.Helper()
		var en, gr int
		if e := db.QueryRow(`SELECT count(*) FROM academy_enrollments e JOIN academy_course_versions v ON v.id=e.version_id WHERE v.course_id=$1::uuid AND e.identity_id=$2::uuid`, c.ID, who).Scan(&en); e != nil {
			t.Fatal(e)
		}
		if e := db.QueryRow(`SELECT count(*) FROM store_entitlements WHERE identity_id=$1::uuid AND product_ref=$2 AND kind='FREE'`, who, c.ProductID).Scan(&gr); e != nil {
			t.Fatal(e)
		}
		return en, gr
	}
	expect("GET", path(course)+"?version_id="+course.VersionID, buyer, buyer, "", 404)
	expect("POST", path(course), buyer, foreign, body(course.VersionID), 403)
	expect("POST", path(course), buyer, "", body(course.VersionID), 403)
	expect("POST", path(course), buyer, buyer, body(draft.VersionID), 409)
	if c, _ := req("POST", path(course), buyer, buyer, body(course.VersionID), "https://foreign.example", false); c != 403 {
		t.Fatalf("cross origin %d", c)
	}
	if c, _ := req("POST", path(course), buyer, buyer, body(course.VersionID), "", true); c != 403 {
		t.Fatalf("duplicate owner %d", c)
	}
	if en, gr := counts(buyer, course); en != 0 || gr != 0 {
		t.Fatalf("invalid request wrote %d %d", en, gr)
	}
	first := expect("POST", path(course), buyer, buyer, body(course.VersionID), 201)
	if first.CourseID != course.ID || first.VersionID != course.VersionID || first.IdentityID != buyer || first.EntitlementID == "" {
		t.Fatal("incorrect exact receipt")
	}
	again := expect("POST", path(course), buyer, buyer, body(course.VersionID), 201)
	if again.ID != first.ID {
		t.Fatal("replayed enrollment")
	}
	if _, e = store.AcademyPublish(author, course.ID, draft.VersionID); e != nil {
		t.Fatal(e)
	}
	expect("POST", path(course), foreign, foreign, body(course.VersionID), 409)
	if en, gr := counts(foreign, course); en != 0 || gr != 0 {
		t.Fatal("stale selection created a grant")
	}
	if read := expect("GET", path(course)+"?version_id="+course.VersionID, buyer, buyer, "", 200); read.ID != first.ID || read.VersionID != course.VersionID {
		t.Fatal("historical receipt was substituted")
	}
	expect("GET", path(course)+"?version_id="+course.VersionID, foreign, foreign, "", 404)
	expect("GET", path(course)+"?version_id="+course.VersionID+"&version_id="+draft.VersionID, buyer, buyer, "", 400)
	// Simultaneous exact starts serialize through the existing canonical owner.
	var wg sync.WaitGroup
	responses := make(chan string, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c, raw := req("POST", path(course), foreign, foreign, body(draft.VersionID), "", false)
			if c != 201 {
				responses <- fmt.Sprintf("%d:%s", c, raw)
				return
			}
			var row academy.Enrollment
			if e := json.Unmarshal([]byte(raw), &row); e != nil {
				responses <- e.Error()
				return
			}
			responses <- row.ID
		}()
	}
	wg.Wait()
	close(responses)
	var ids []string
	for v := range responses {
		ids = append(ids, v)
	}
	if len(ids) != 2 || ids[0] != ids[1] || !academyUUID(ids[0]) {
		t.Fatalf("concurrent exact receipt: %v", ids)
	}
	if en, gr := counts(foreign, course); en != 1 || gr != 1 {
		t.Fatalf("duplicate enrollment/grant %d %d", en, gr)
	}
	if _, e = store.AcademySetCourseOffer(author, course.ID, "PAID", 1000); e != nil {
		t.Fatal(e)
	}
	expect("POST", path(course), buyer, buyer, body(draft.VersionID), 402)
	if read := expect("GET", path(course)+"?version_id="+course.VersionID, buyer, buyer, "", 200); read.ID != first.ID {
		t.Fatal("price change erased original free access")
	}
	if _, e = db.Exec("UPDATE store_entitlements SET state='REVOKED' WHERE id=$1::uuid", first.EntitlementID); e != nil {
		t.Fatal(e)
	}
	expect("GET", path(course)+"?version_id="+course.VersionID, buyer, buyer, "", 402)
	if en, gr := counts(buyer, course); en != 1 || gr != 1 {
		t.Fatal("receipt read changed durable rows")
	}
	if os.Getenv("APGIC_RUN_ACADEMY_FREE_ENROLLMENT_BROWSER") != "1" {
		return
	}
	server := httptest.NewServer(api)
	defer server.Close()
	signed := func(who string) string {
		c, e := manager.issue(who)
		if e != nil {
			t.Fatal(e)
		}
		return c.Name + "=" + c.Value
	}
	fixture := map[string]string{"author": signed(author), "authorID": author}
	for _, width := range []string{"390", "1440"} {
		c, d := create("Browser free course " + width)
		actor := id()
		fixture["course"+width], fixture["old"+width], fixture["new"+width] = c.ID, c.VersionID, d.VersionID
		fixture["buyer"+width], fixture["buyerID"+width] = signed(actor), actor
	}
	payload, _ := json.Marshal(fixture)
	harness, e := filepath.Abs("../../../apps/web/e2e/academy-free-enrollment-real.mjs")
	if e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", harness)
	cmd.WaitDelay = 5 * time.Second
	cmd.Env = append(os.Environ(), "APGIC_ACADEMY_FREE_ORIGIN="+server.URL, "APGIC_ACADEMY_FREE_FIXTURE="+string(payload))
	output, e := cmd.CombinedOutput()
	if e != nil {
		t.Fatalf("actual browser journey: %v %s", e, output)
	}
	t.Logf("%s", output)
	for _, width := range []string{"390", "1440"} {
		var version string
		var n int
		e = db.QueryRow(`SELECT count(*),coalesce(max(v.id::text),'') FROM academy_enrollments e JOIN academy_course_versions v ON v.id=e.version_id WHERE e.identity_id=$1::uuid AND v.course_id=$2::uuid`, fixture["buyerID"+width], fixture["course"+width]).Scan(&n, &version)
		if e != nil || n != 1 || version != fixture["new"+width] {
			t.Fatalf("browser durable version: count=%d version=%s err=%v", n, version, e)
		}
	}
}
