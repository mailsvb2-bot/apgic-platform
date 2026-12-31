package httpapi

import (
	"context"
	"crypto/sha256"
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

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/runtimepostgres"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/specialist"
)

func TestSpecialistOnboardingConfirmedOwnerPostgres(t *testing.T) {
	dsn := os.Getenv("APGIC_SPECIALIST_ONBOARDING_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("requires isolated specialist PostgreSQL")
	}
	p, e := url.Parse(dsn)
	if e != nil || p.Hostname() != "127.0.0.1" || !strings.Contains(p.Path, "test") {
		t.Fatal("requires loopback synthetic test database")
	}
	db, e := sql.Open("pgx", dsn)
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	store, e := runtimepostgres.Open(context.Background(), dsn)
	if e != nil {
		t.Fatal(e)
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
	a, b := id(), id()
	for _, x := range []struct{ id, name string }{{a, "Synthetic specialist A"}, {b, "Synthetic specialist B"}} {
		if _, e = store.UpsertProfile(x.id, x.name, "PSYCHOLOGIST"); e != nil {
			t.Fatal(e)
		}
	}
	key := []byte(strings.Repeat("q", 48))
	manager, e := newClientSessionManager(key, nil)
	if e != nil {
		t.Fatal(e)
	}
	api := New(Options{Specialists: store, ClientSessionKey: key})
	cookie := func(who string) *http.Cookie {
		t.Helper()
		c, e := manager.issue(who)
		if e != nil {
			t.Fatal(e)
		}
		return c
	}
	call := func(c *http.Cookie, owner, method, path, body string, want int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, "https://apgic.ru"+path, strings.NewReader(body))
		if c != nil {
			r.AddCookie(c)
		}
		r.Header.Set("Origin", "https://apgic.ru")
		r.Header.Set("Content-Type", "application/json")
		if owner != "" {
			r.Header.Set("X-Specialist-Onboarding-Identity", owner)
		}
		w := httptest.NewRecorder()
		api.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s status=%d want=%d body=%s", method, path, w.Code, want, w.Body.String())
		}
		return w
	}
	const profilePath = "/v1/specialist/profile/confirmed-owner"
	aCookie, bCookie := cookie(a), cookie(b)
	read := call(aCookie, a, "GET", profilePath, "", 200)
	if read.Header().Get("X-Specialist-Onboarding-Identity") != a || read.Header().Get("X-Specialist-Onboarding-Protocol") != "1" {
		t.Fatal("signed read scope absent")
	}
	body := `{"display_name":"Synthetic A stale edit","profession_code":"PSYCHOLOGIST"}`
	call(bCookie, a, "PUT", "/v1/specialist/profile", body, 403)
	call(bCookie, a, "PUT", profilePath, body, 403)
	call(bCookie, "", "PUT", profilePath, body, 403)
	call(nil, a, "PUT", profilePath, body, 401)
	call(bCookie, a, "GET", profilePath, "", 403)
	call(bCookie, a, "POST", "/v1/specialist/capabilities/confirmed-owner", `{"topic_id":"sleep"}`, 403)
	call(bCookie, a, "POST", "/v1/specialist/evidence/confirmed-owner", `{"topic_id":"sleep","kind":"DIPLOMA","reference":"synthetic/stale"}`, 403)
	call(bCookie, a, "POST", "/v1/specialist/publish/confirmed-owner", `{"topic_id":"sleep"}`, 403)
	call(bCookie, a, "POST", "/v1/specialist/unpublish/confirmed-owner", `{"topic_id":"sleep"}`, 403)
	call(bCookie, a, "POST", "/v1/specialist/evidence/document/confirmed-owner?topic_id=sleep&kind=DIPLOMA", "%PDF-1.4\nsynthetic stale fixture\n%%EOF\n", 403)
	current, e := store.Profile(b)
	if e != nil || current.DisplayName != "Synthetic specialist B" || len(current.Capabilities) != 0 || len(current.Evidence) != 0 {
		t.Fatal("foreign specialist changed")
	}
	call(aCookie, a, "PUT", profilePath, `{"display_name":"Synthetic owner exact","profession_code":"PSYCHOLOGIST"}`, 200)
	call(aCookie, a, "POST", "/v1/specialist/capabilities/confirmed-owner", `{"topic_id":"anxiety"}`, 200)
	call(aCookie, a, "POST", "/v1/specialist/evidence/confirmed-owner", `{"topic_id":"anxiety","kind":"DIPLOMA","reference":"synthetic/owner/evidence"}`, 201)
	var profile specialist.Profile
	if e = json.Unmarshal(call(aCookie, a, "GET", profilePath, "", 200).Body.Bytes(), &profile); e != nil || profile.IdentityID != a || profile.DisplayName != "Synthetic owner exact" || len(profile.Evidence) != 1 {
		t.Fatal("exact profile readback invalid")
	}
	// The upload uses the existing private document owner and exact digest.
	payload := "%PDF-1.4\nsynthetic qualification fixture\n%%EOF\n"
	document := call(aCookie, a, "POST", "/v1/specialist/evidence/document/confirmed-owner?topic_id=anxiety&kind=DIPLOMA", payload, 201)
	if e = json.Unmarshal(document.Body.Bytes(), &profile); e != nil {
		t.Fatal("private document receipt invalid")
	}
	digest := fmt.Sprintf("private-document:%x", sha256.Sum256([]byte(payload)))
	var docID string
	for _, item := range profile.Evidence {
		if item.Reference == digest {
			docID = item.ID
		}
	}
	if docID == "" {
		t.Fatal("canonical private document digest missing")
	}
	if got := call(aCookie, "", "GET", "/v1/specialist/evidence/"+docID+"/document", "", 200); got.Body.String() != payload {
		t.Fatal("signed private document readback invalid")
	}
	call(bCookie, "", "GET", "/v1/specialist/evidence/"+docID+"/document", "", 404)
	call(aCookie, a, "POST", "/v1/specialist/publish/confirmed-owner", `{"topic_id":"anxiety"}`, 409)
	// Anonymous session preparation has no domain effect and cannot silently
	// adopt a different already signed account. The same signed owner creates once.
	absent := call(nil, "", "GET", profilePath, "", 401)
	if absent.Header().Get("X-Specialist-Onboarding-Protocol") != "1" {
		t.Fatal("missing signed protocol")
	}
	call(bCookie, "", "POST", "/v1/specialist/profile/session", "", 403)
	start := call(nil, "", "POST", "/v1/specialist/profile/session", "", 200)
	var session struct {
		IdentityID string `json:"identity_id"`
		Ready      bool   `json:"session_ready"`
	}
	if e = json.Unmarshal(start.Body.Bytes(), &session); e != nil || !session.Ready || session.IdentityID == "" || len(start.Result().Cookies()) != 1 {
		t.Fatal("anonymous signed session not issued")
	}
	cCookie := start.Result().Cookies()[0]
	empty := call(cCookie, session.IdentityID, "GET", profilePath, "", 404)
	if empty.Header().Get("X-Specialist-Onboarding-Identity") != session.IdentityID {
		t.Fatal("missing owner of absent profile")
	}
	call(cCookie, session.IdentityID, "PUT", profilePath, `{"display_name":"Synthetic new specialist","profession_code":"PSYCHOLOGIST"}`, 200)
	call(cCookie, session.IdentityID, "GET", profilePath, "", 200)
	t.Log("SPECIALIST_ONBOARDING_SIGNED_OWNER_EXACT_OK")
	if os.Getenv("APGIC_RUN_SPECIALIST_ONBOARDING_BROWSER") == "1" {
		server := httptest.NewServer(api)
		defer server.Close()
		fixture, _ := json.Marshal(map[string]string{"owner": a, "cookie": aCookie.Name + "=" + aCookie.Value, "foreign": b, "foreignCookie": bCookie.Name + "=" + bCookie.Value})
		harness, e := filepath.Abs("../../../apps/web/e2e/specialist-onboarding-owner-real.mjs")
		if e != nil {
			t.Fatal(e)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
		defer cancel()
		cmd := exec.CommandContext(ctx, "node", harness)
		cmd.Env = append(os.Environ(), "APGIC_ONBOARDING_TEST_ORIGIN="+server.URL, "APGIC_ONBOARDING_TEST_FIXTURE="+string(fixture))
		out, e := cmd.CombinedOutput()
		if e != nil {
			t.Fatalf("actual browser onboarding: %v %s", e, out)
		}
		t.Logf("%s", out)
		for _, ref := range []string{"synthetic/browser/1440", "synthetic/browser/390"} {
			var n int
			if e = db.QueryRow(`SELECT count(*) FROM specialist_evidence e JOIN specialist_profiles p ON p.id=e.specialist_id WHERE p.identity_id=$1::uuid AND e.evidence_ref=$2`, a, ref).Scan(&n); e != nil || n != 1 {
				t.Fatalf("browser exact evidence count %d %v", n, e)
			}
		}
		cur, e := store.Profile(b)
		if e != nil || cur.DisplayName != "Synthetic specialist B" || len(cur.Evidence) != 0 {
			t.Fatal("browser changed foreign profile")
		}
	}
}
