package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/persistentid"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/runtimepostgres"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/specialist"
)

func TestSpecialistPublicDetailsExactEditorPostgres(t *testing.T) {
	dsn := os.Getenv("APGIC_SPECIALIST_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("isolated migrated PostgreSQL required")
	}
	ctx := context.Background()
	store, err := runtimepostgres.Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	id := func() string {
		v, e := persistentid.New()
		if e != nil {
			t.Fatal(e)
		}
		return v
	}
	owner, other := id(), id()
	profile, e := store.UpsertProfile(owner, "Тестовая анкета", "PSYCHOLOGIST")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = store.UpsertProfile(other, "Вторая анкета", "PSYCHOLOGIST"); e != nil {
		t.Fatal(e)
	}
	if _, e = store.DeclareCapability(owner, "anxiety"); e != nil {
		t.Fatal(e)
	}
	p, e := store.SubmitEvidence(owner, "anxiety", "DIPLOMA", "document:confirmed-editor-test")
	if e != nil {
		t.Fatal(e)
	}
	if e = store.ReviewEvidence(p.Evidence[0].ID, true, "reviewer:confirmed-editor"); e != nil {
		t.Fatal(e)
	}
	if e = store.ReviewProfile(owner, true, "reviewer:confirmed-editor"); e != nil {
		t.Fatal(e)
	}
	if _, e = store.Publish(owner, "anxiety"); e != nil {
		t.Fatal(e)
	}
	key := []byte(strings.Repeat("x", 40))
	manager, e := newClientSessionManager(key, nil)
	if e != nil {
		t.Fatal(e)
	}
	ownerCookie, e := manager.issue(owner)
	if e != nil {
		t.Fatal(e)
	}
	otherCookie, e := manager.issue(other)
	if e != nil {
		t.Fatal(e)
	}
	api := New(Options{Specialists: store, ClientSessionKey: key})
	route := "/v1/specialist/public-details/confirmed-owner"
	request := func(method, expected string, cookie *http.Cookie, body string, want int) specialist.OwnedPublicDetails {
		t.Helper()
		r := httptest.NewRequest(method, "https://localhost"+route, strings.NewReader(body))
		if cookie != nil {
			r.AddCookie(cookie)
		}
		if expected != "" {
			r.Header.Set("X-Specialist-Details-Identity", expected)
		}
		w := httptest.NewRecorder()
		api.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s=%d want%d: %s", method, w.Code, want, w.Body.String())
		}
		var result specialist.OwnedPublicDetails
		if want == 200 {
			if e := json.Unmarshal(w.Body.Bytes(), &result); e != nil {
				t.Fatal(e)
			}
			if result.IdentityID != owner || result.ProfileID != profile.ID || len(result.Revision) != 64 {
				t.Fatal("owner projection mismatch")
			}
		}
		return result
	}
	original := request("GET", owner, ownerCookie, "", 200)
	payload := func(snapshot specialist.OwnedPublicDetails, title string) string {
		data, _ := json.Marshal(map[string]any{"expected": specialist.PublicDetailsExpectation{ProfileID: snapshot.ProfileID, Revision: snapshot.Revision}, "details": specialist.PublicDetails{Headline: title, Languages: []string{"ru"}, Limitations: []string{}}})
		return string(data)
	}
	request("PUT", "", ownerCookie, payload(original, "Не должно записаться"), 403)
	request("PUT", owner, otherCookie, payload(original, "Не должно записаться"), 403)
	request("GET", owner, otherCookie, "", 403)
	partial, _ := json.Marshal(map[string]any{"expected": specialist.PublicDetailsExpectation{ProfileID: original.ProfileID, Revision: original.Revision}, "details": map[string]string{"headline": "Не полная анкета"}})
	request("PUT", owner, ownerCookie, string(partial), 400)
	if result := request("GET", owner, ownerCookie, "", 200); result.Revision != original.Revision {
		t.Fatal("partial edit changed revision")
	}

	actual := request("PUT", owner, ownerCookie, payload(original, "Первое изменение"), 200)
	if actual.Revision == original.Revision || actual.Details.Headline != "Первое изменение" {
		t.Fatal("revision failed")
	}
	request("PUT", owner, ownerCookie, payload(original, "Устаревший черновик"), 409)
	same := request("GET", owner, ownerCookie, "", 200)
	if same.Revision != actual.Revision || same.Details.Headline != "Первое изменение" {
		t.Fatal("stale editor overwrote committed version")
	}
	if _, err = store.PublicProfile(ctx, profile.ID); err != specialist.ErrPublicProfileNotFound {
		t.Fatalf("review invalidation not enforced %v", err)
	}
	// A new approval+explicit publication is preserved by an exact no-op.
	if e = store.ReviewProfile(owner, true, "reviewer:confirmed-editor"); e != nil {
		t.Fatal(e)
	}
	if _, e = store.Publish(owner, "anxiety"); e != nil {
		t.Fatal(e)
	}
	// Exact unchanged save is read-only and does not change revision.
	result := request("PUT", owner, ownerCookie, payload(actual, "Первое изменение"), 200)
	if result.Revision != actual.Revision {
		t.Fatal("no-op changed version")
	}
	if _, err = store.PublicProfile(ctx, profile.ID); err != nil {
		t.Fatalf("no-op suspended approved publication: %v", err)
	}
	// Two independent signed editors observed the same revision. The existing
	// identity/profile transaction lock must admit exactly one mutation.
	type answer struct {
		code  int
		title string
	}
	answers := make(chan answer, 2)
	for _, title := range []string{"Одновременная анкета A", "Одновременная анкета B"} {
		go func(title string) {
			r := httptest.NewRequest("PUT", "https://localhost"+route, strings.NewReader(payload(actual, title)))
			r.AddCookie(ownerCookie)
			r.Header.Set("X-Specialist-Details-Identity", owner)
			w := httptest.NewRecorder()
			api.ServeHTTP(w, r)
			answers <- answer{w.Code, title}
		}(title)
	}
	a, b := <-answers, <-answers
	winner := a
	if a.code != 200 {
		winner = b
	}
	if !(a.code == 200 && b.code == 409 || a.code == 409 && b.code == 200) {
		t.Fatalf("concurrent stale save: %+v %+v", a, b)
	}
	current := request("GET", owner, ownerCookie, "", 200)
	if current.Details.Headline != winner.title {
		t.Fatal("losing writer changed current claims")
	}
	if _, err = store.PublicProfile(ctx, profile.ID); err != specialist.ErrPublicProfileNotFound {
		t.Fatalf("changed claims stayed public %v", err)
	}
	if os.Getenv("APGIC_RUN_SPECIALIST_DETAILS_BROWSER") == "1" {
		srv := httptest.NewServer(api)
		defer srv.Close()
		signed := func(c *http.Cookie) string { return c.Name + "=" + c.Value }
		fixture, _ := json.Marshal(map[string]string{"owner": owner, "other": other, "profile": profile.ID, "cookie": signed(ownerCookie), "foreignCookie": signed(otherCookie)})
		harness, e := filepath.Abs("../../../apps/web/e2e/specialist-public-details-real.mjs")
		if e != nil {
			t.Fatal(e)
		}
		runCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
		cmd := exec.CommandContext(runCtx, "node", harness)
		cmd.Env = append(os.Environ(), "APGIC_DETAILS_TEST_ORIGIN="+srv.URL, "APGIC_DETAILS_TEST_FIXTURE="+string(fixture))
		output, e := cmd.CombinedOutput()
		if e != nil {
			t.Fatalf("browser details %v %s", e, output)
		}
		t.Logf("%s", output)
	}
}
