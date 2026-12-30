package httpapi

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/academy"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/commerce"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/runtimepostgres"
)

func TestOrganizationWorkspaceSessionScopePostgres(t *testing.T) {
	dsn := os.Getenv("APGIC_ORG_WORKSPACE_SCOPE_TEST_DATABASE_URL")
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
	key := []byte(strings.Repeat("x", 48))
	manager, e := newClientSessionManager(key, nil)
	if e != nil {
		t.Fatal(e)
	}
	api := New(Options{Academy: store, Organizations: store, Products: store, ClientPersonal: store, ClientSessionKey: key})
	fixture := map[string]string{}
	// First organization is admitted only in the explicit absent-session bootstrap.
	bootstrap := httptest.NewRequest("POST", "https://localhost/v1/organizations/workspace-v1", strings.NewReader(`{"name":"Synthetic bootstrap workspace"}`))
	bootstrap.Header.Set(organizationWorkspaceIdentityHeader, "bootstrap")
	created := httptest.NewRecorder()
	api.ServeHTTP(created, bootstrap)
	if created.Code != 201 || created.Header().Get(organizationWorkspaceIdentityHeader) == "" || len(created.Result().Cookies()) != 1 {
		t.Fatalf("strict bootstrap %d %s", created.Code, created.Body.String())
	}
	firstRead := httptest.NewRequest("GET", "https://localhost/v1/organizations/workspace-v1", nil)
	firstRead.AddCookie(created.Result().Cookies()[0])
	firstResponse := httptest.NewRecorder()
	api.ServeHTTP(firstResponse, firstRead)
	if firstResponse.Code != 200 || firstResponse.Header().Get(organizationWorkspaceIdentityHeader) != created.Header().Get(organizationWorkspaceIdentityHeader) {
		t.Fatal("bootstrap identity receipt not stable")
	}
	duplicate := httptest.NewRequest("POST", "https://localhost/v1/organizations/workspace-v1", strings.NewReader(`{"name":"Must not create duplicate header"}`))
	duplicate.AddCookie(created.Result().Cookies()[0])
	duplicate.Header.Set(organizationWorkspaceIdentityHeader, created.Header().Get(organizationWorkspaceIdentityHeader))
	duplicate.Header["x-organization-identity"] = []string{"bootstrap"}
	duplicateResponse := httptest.NewRecorder()
	api.ServeHTTP(duplicateResponse, duplicate)
	if duplicateResponse.Code != 403 {
		t.Fatalf("ambiguous owner header %d", duplicateResponse.Code)
	}

	call := func(who, expected, method, path, body string, want int) []byte {
		t.Helper()
		r := httptest.NewRequest(method, "https://localhost"+path, strings.NewReader(body))
		if who != "" {
			cookie, e := manager.issue(who)
			if e != nil {
				t.Fatal(e)
			}
			r.AddCookie(cookie)
		}
		if expected != "" {
			r.Header.Set(organizationWorkspaceIdentityHeader, expected)
		}
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		api.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s => %d want %d %s", method, path, w.Code, want, w.Body.String())
		}
		if want == 200 && strings.HasSuffix(path, "/workspace-v1") && w.Header().Get(organizationWorkspaceIdentityHeader) != who {
			t.Fatal("missing exact identity receipt")
		}
		return w.Body.Bytes()
	}

	signed := func(s string) string {
		c, e := manager.issue(s)
		if e != nil {
			t.Fatal(e)
		}
		return c.Name + "=" + c.Value
	}
	for _, width := range []string{"390", "1440"} {
		owner, other, learner, newLearner := id(), id(), id(), id()
		org, e := store.CreateOrganization(owner, "Synthetic private organization A "+width)
		if e != nil {
			t.Fatal(e)
		}
		org, e = store.CreateOrganizationDirection(owner, org.ID, "Synthetic archive direction "+width, "EDUCATION")
		if e != nil {
			t.Fatal(e)
		}
		direction := org.Directions[0].ID
		product, e := store.CreateOrganizationProduct(owner, org.ID, commerce.OrganizationProductDraft{Name: "Synthetic private learner product " + width, DirectionID: direction, CommercialOwnerRef: "organization/" + org.ID, AuthorRefs: []string{"identity/" + owner}, RevenueBeneficiaryRef: "identity/" + owner})
		if e != nil {
			t.Fatal(e)
		}
		if product, e = store.PublishOrganizationProduct(owner, org.ID, product.ID, time.Now().UTC()); e != nil {
			t.Fatal(e)
		}
		course, e := store.AcademyCreateCourse(owner, academy.Course{ProductID: product.ID, Title: "Synthetic public archive course " + width})
		if e != nil {
			t.Fatal(e)
		}
		module, e := store.AcademyAddModule(owner, course.ID, course.VersionID, academy.Module{Title: "Reading", Ordinal: 1})
		if e != nil {
			t.Fatal(e)
		}
		if _, e = store.AcademyAddLesson(owner, course.ID, course.VersionID, module.ID, academy.Lesson{Title: "Synthetic retained lesson " + width, Kind: academy.Reading, Ordinal: 1, Body: "Synthetic content"}); e != nil {
			t.Fatal(e)
		}
		if _, e = store.AcademyDeclareOriginalRights(owner, course.ID, course.VersionID, "synthetic/organization-archive"); e != nil {
			t.Fatal(e)
		}
		if _, e = store.AcademySetCourseOffer(owner, course.ID, "FREE", 0); e != nil {
			t.Fatal(e)
		}
		if course, e = store.AcademyPublish(owner, course.ID, course.VersionID); e != nil {
			t.Fatal(e)
		}
		enrollment, e := store.AcademyEnroll(learner, course.ID)
		if e != nil {
			t.Fatal(e)
		}
		otherOrg, e := store.CreateOrganization(other, "Synthetic private organization B "+width)
		if e != nil {
			t.Fatal(e)
		}
		draft, e := store.CreateOrganizationProduct(owner, org.ID, commerce.OrganizationProductDraft{Name: "Synthetic private draft " + width, DirectionID: direction, CommercialOwnerRef: "organization/" + org.ID, AuthorRefs: []string{"identity/" + owner}, RevenueBeneficiaryRef: "identity/" + owner})
		if e != nil {
			t.Fatal(e)
		}
		call(owner, "", "GET", "/v1/organizations/workspace-v1", "", 200)
		call(other, owner, "GET", "/v1/organizations/workspace-v1", "", 403)
		call(other, other, "GET", "/v1/organizations/"+org.ID+"/products/workspace-v1", "", 403)
		call(other, owner, "POST", "/v1/organizations/"+otherOrg.ID+"/directions/workspace-v1", `{"name":"Must not create","direction_type":"SERVICE"}`, 403)
		call(other, "bootstrap", "POST", "/v1/organizations/workspace-v1", `{"name":"Must not create organization"}`, 403)
		call(owner, "", "POST", "/v1/organizations/"+org.ID+"/directions/"+direction+"/archive/workspace-v1", "", 403)
		if before, e := store.Organization(other, otherOrg.ID); e != nil || len(before.Directions) != 0 {
			t.Fatal("mismatched identity reached write owner")
		}
		for k, v := range map[string]string{"owner": signed(owner), "ownerID": owner, "other": signed(other), "otherID": other, "org": org.ID, "otherOrg": otherOrg.ID, "direction": direction, "product": product.ID, "draft": draft.ID, "course": course.ID, "learner": signed(learner), "learnerID": learner, "enrollment": enrollment.ID, "newLearner": signed(newLearner), "newLearnerID": newLearner} {
			fixture[k+width] = v
		}
	}
	if os.Getenv("APGIC_RUN_ORG_WORKSPACE_SCOPE_BROWSER") != "1" {
		return
	}
	server := httptest.NewServer(api)
	defer server.Close()
	raw, _ := json.Marshal(fixture)
	harness, e := filepath.Abs("../../../apps/web/e2e/organization-workspace-scope-real.mjs")
	if e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", harness)
	cmd.Env = append(os.Environ(), "APGIC_ORG_WORKSPACE_SCOPE_ORIGIN="+server.URL, "APGIC_ORG_WORKSPACE_SCOPE_FIXTURE="+string(raw))
	output, e := cmd.CombinedOutput()
	if e != nil {
		t.Fatalf("real organization scope journey %v %s", e, output)
	}
	t.Logf("%s", output)

	for _, width := range []string{"390", "1440"} {
		org, e := store.Organization(fixture["ownerID"+width], fixture["org"+width])
		if e != nil || len(org.Directions) != 1 || org.Directions[0].Status != "ARCHIVED" {
			t.Fatal("exact archived direction missing")
		}
		for _, k := range []string{"product", "draft"} {
			p, e := store.OrganizationProduct(fixture["ownerID"+width], fixture["org"+width], fixture[k+width])
			if e != nil || p.Status != "PUBLISHED" {
				t.Fatalf("historical published product missing %+v %v", p, e)
			}
		}
		call(fixture["newLearnerID"+width], "", "GET", "/v1/academy/courses?selected="+fixture["course"+width], "", 404)
		call(fixture["newLearnerID"+width], "", "POST", "/v1/academy/courses/"+fixture["course"+width]+"/enroll", "{}", 402)
		call(fixture["learnerID"+width], "", "GET", "/v1/academy/enrollments/"+fixture["enrollment"+width]+"/learn", "", 200)
		var count int
		if e = db.QueryRow("SELECT count(*) FROM academy_enrollments WHERE identity_id=$1::uuid", fixture["newLearnerID"+width]).Scan(&count); e != nil || count != 0 {
			t.Fatal("new admission after archive")
		}
	}

}
