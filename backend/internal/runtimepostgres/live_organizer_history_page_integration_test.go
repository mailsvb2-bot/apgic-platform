package runtimepostgres

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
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

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/httpapi"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/liveevents"
)

func TestLiveOrganizerHistoryPagePostgres(t *testing.T) {
	dsn := os.Getenv("APGIC_LIVE_ORGANIZER_TEST_DATABASE_URL")
	parsed, parseErr := url.Parse(dsn)
	if dsn == "" || parseErr != nil || parsed.Hostname() != "127.0.0.1" || !strings.Contains(parsed.Path, "test") {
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
	sql := func(q string, args ...any) {
		t.Helper()
		if _, e := store.db.ExecContext(ctx, q, args...); e != nil {
			t.Fatal(e)
		}
	}
	owner, other := id(), id()
	org, e := store.CreateOrganization(owner, "Synthetic organizer pages")
	if e != nil {
		t.Fatal(e)
	}
	foreign, e := store.CreateOrganization(other, "Synthetic other organizer")
	if e != nil {
		t.Fatal(e)
	}
	sql(`INSERT INTO live_events(id,organization_id,organizer_identity_id,title,format,starts_at,ends_at,capacity) SELECT gen_random_uuid(),$1::uuid,$2::uuid,'Synthetic event '||lpad(n::text,3,'0'),'WEBINAR',now()+interval '2 days'+(n/3)*interval '1 minute',now()+interval '2 days'+(n/3)*interval '1 minute'+interval '1 hour',10 FROM generate_series(1,253)n`, org.ID, owner)
	sql(`INSERT INTO live_events(id,organization_id,organizer_identity_id,title,format,starts_at,ends_at,capacity) VALUES(gen_random_uuid(),$1::uuid,$2::uuid,'Foreign event','GROUP',now()+interval '2 days',now()+interval '2 days 1 hour',10)`, foreign.ID, other)
	key := []byte(strings.Repeat("x", 40))
	sign := func(identity string) *http.Cookie {
		payload := "v2." + base64.RawURLEncoding.EncodeToString([]byte(fmt.Sprintf("%s|%s|%d", identity, id(), time.Now().Add(time.Hour).Unix())))
		mac := hmac.New(sha256.New, key)
		mac.Write([]byte(payload))
		return &http.Cookie{Name: "__Host-apgic_session", Value: payload + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))}
	}
	api := httpapi.New(httpapi.Options{LiveEventsEnabled: true, LiveEvents: store, Organizations: store, ClientPersonal: store, ClientSessionKey: key})
	listPath := func(orgID string) string { return "/v1/organizations/" + orgID + "/live-events/owner-v1" }
	call := func(method, path, actor, expected, orgID string, body []byte, idem string, want int) string {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(string(body)))
		r.AddCookie(sign(actor))
		if expected != "" {
			r.Header.Set("X-Live-Identity", expected)
		}
		if orgID != "" {
			r.Header.Set("X-Live-Organization", orgID)
		}
		r.Header.Set("Content-Type", "application/json")
		if idem != "" {
			r.Header.Set("Idempotency-Key", idem)
		}
		w := httptest.NewRecorder()
		api.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s: %d != %d %.500s", method, path, w.Code, want, w.Body.String())
		}
		return w.Body.String()
	}
	read := func(query, expected string) liveevents.OrganizerPage {
		var page liveevents.OrganizerPage
		if e := json.Unmarshal([]byte(call("GET", listPath(org.ID)+query, owner, expected, org.ID, nil, "", 200)), &page); e != nil {
			t.Fatal(e)
		}
		if page.IdentityID != owner || page.OrganizationID != org.ID || page.PageLimit != 50 {
			t.Fatal("owner page not exact")
		}
		return page
	}
	first := read("?limit=50", "")
	if len(first.Events) != 50 || first.NextCursor == "" {
		t.Fatalf("history truncated without continuation: %d rows, next=%q", len(first.Events), first.NextCursor)
	}
	got := []string{}
	page := first
	for {
		for _, event := range page.Events {
			if event.OrganizationID != org.ID || event.OrganizerIdentityID != "" {
				t.Fatal("scope mismatch")
			}
			got = append(got, event.ID)
		}
		if page.NextCursor == "" {
			break
		}
		if page.NextCursor != page.Events[len(page.Events)-1].ID || len(got) > 253 {
			t.Fatal("invalid continuity")
		}
		page = read("?limit=50&after="+page.NextCursor, owner)
	}
	rows, e := store.db.QueryContext(ctx, "SELECT id::text FROM live_events WHERE organization_id=$1::uuid ORDER BY starts_at DESC,id", org.ID)
	if e != nil {
		t.Fatal(e)
	}
	defer rows.Close()
	var expected []string
	for rows.Next() {
		var v string
		if e = rows.Scan(&v); e != nil {
			t.Fatal(e)
		}
		expected = append(expected, v)
	}
	rows.Close()
	if len(got) != 253 || strings.Join(got, ",") != strings.Join(expected, ",") {
		t.Fatalf("history order %d/%d", len(got), len(expected))
	}
	tail := got[252]
	selected := read("?limit=50&selected="+tail, owner)
	if len(selected.Events) != 1 || selected.Events[0].ID != tail || selected.NextCursor != "" {
		t.Fatal("exact tail missing")
	}
	var foreignEvent string
	if e = store.db.QueryRowContext(ctx, "SELECT id::text FROM live_events WHERE organization_id=$1::uuid", foreign.ID).Scan(&foreignEvent); e != nil {
		t.Fatal(e)
	}
	call("GET", listPath(org.ID)+"?limit=50&after="+foreignEvent, owner, owner, org.ID, nil, "", 409)
	call("GET", listPath(org.ID)+"?limit=50&selected="+foreignEvent, owner, owner, org.ID, nil, "", 404)
	call("GET", listPath(org.ID)+"?limit=50&after="+first.NextCursor, owner, "", org.ID, nil, "", 403)
	call("GET", listPath(org.ID)+"?limit=50&after="+first.NextCursor, other, owner, org.ID, nil, "", 403)
	call("GET", listPath(org.ID)+"?limit=50&selected="+tail, other, other, org.ID, nil, "", 403)
	call("GET", listPath(org.ID)+"?limit=50&limit=1", owner, owner, org.ID, nil, "", 400)
	// Draft cancellation is local business state with no media/provider/financial calls.
	call("POST", "/v1/live-events/"+tail+"/cancel/owner-v1", owner, owner, org.ID, nil, "", 200)
	selected = read("?limit=50&selected="+tail, owner)
	if selected.Events[0].State != liveevents.Cancelled {
		t.Fatal("cancelled history lost")
	}
	if os.Getenv("APGIC_RUN_ORGANIZER_HISTORY_BROWSER") == "1" {
		server := httptest.NewServer(api)
		defer server.Close()
		signed := func(who string) string { c := sign(who); return c.Name + "=" + c.Value }
		fixture, _ := json.Marshal(map[string]string{"owner": signed(owner), "other": signed(other), "ownerID": owner, "org": org.ID, "foreign": foreign.ID, "foreignEvent": foreignEvent, "tail": tail, "cancelPhone": got[251], "cancelDesktop": got[250]})
		harness, e := filepath.Abs("../../../apps/web/e2e/live-organizer-history-real.mjs")
		if e != nil {
			t.Fatal(e)
		}
		runCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
		cmd := exec.CommandContext(runCtx, "node", harness)
		cmd.Env = append(os.Environ(), "APGIC_ORGANIZER_HISTORY_ORIGIN="+server.URL, "APGIC_ORGANIZER_HISTORY_FIXTURE="+string(fixture))
		output, e := cmd.CombinedOutput()
		if e != nil {
			t.Fatalf("real history %v %s", e, output)
		}
		t.Logf("%s", output)
		var count int
		if e = store.db.QueryRowContext(ctx, "SELECT count(*) FROM live_events WHERE organization_id=$1::uuid AND state='CANCELLED'", org.ID).Scan(&count); e != nil || count != 3 {
			t.Fatalf("exact local cancellation %d %v", count, e)
		}
	}
	sql("INSERT INTO platform_account_restrictions(identity_id,restricted_by) VALUES($1::uuid,$2::uuid)", owner, other)
	call("GET", listPath(org.ID)+"?limit=50&selected="+tail, owner, owner, org.ID, nil, "", 403)
	t.Log("ORGANIZER_ALL_253_EXACT_HISTORY_OK")
}
