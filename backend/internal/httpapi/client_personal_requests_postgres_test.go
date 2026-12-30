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

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/clientpersonal"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/runtimepostgres"
)

func TestClientPersonalRequestHistoryPostgres(t *testing.T) {
	dsn := os.Getenv("APGIC_PERSONAL_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("requires isolated request history PostgreSQL")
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
	owner, foreign := id(), id()
	// Only synthetic request records; exact timestamp ties test deterministic UUID ordering.
	for i, actor := range []string{owner, foreign} {
		role := "owner"
		if i == 1 {
			role = "foreign"
		}
		_, err = db.Exec(`INSERT INTO help_intents(id,identity_id,free_text,topics,goals,context,state,created_at,updated_at,confirmed_at)
  SELECT gen_random_uuid(),$1::uuid,'synthetic private raw text',CASE WHEN $2='foreign' THEN ARRAY['relationships'] WHEN i=13 THEN ARRAY['career'] WHEN i%2=0 THEN ARRAY['anxiety','sleep'] ELSE ARRAY[]::text[] END,
  ARRAY['synthetic private goal'],'{"private":"synthetic context"}'::jsonb,CASE WHEN i%2=0 OR i=13 OR $2='foreign' THEN 'CONFIRMED' ELSE 'DRAFT' END,
  now()-(i/3)*interval '1 minute',now(),CASE WHEN i%2=0 OR i=13 OR $2='foreign' THEN now() END FROM generate_series(1,13)i`, actor, role)
		if err != nil {
			t.Fatal(err)
		}
	}
	key := []byte(strings.Repeat("x", 48))
	manager, e := newClientSessionManager(key, nil)
	if e != nil {
		t.Fatal(e)
	}
	api := New(Options{ClientPersonal: store, ClientSessionKey: key})
	call := func(who, expected, path string, want int) []byte {
		t.Helper()
		r := httptest.NewRequest("GET", "https://localhost"+path, nil)
		if who != "" {
			c, e := manager.issue(who)
			if e != nil {
				t.Fatal(e)
			}
			r.AddCookie(c)
		}
		if expected != "" {
			r.Header.Set("X-Client-Personal-Identity", expected)
		}
		w := httptest.NewRecorder()
		api.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s => %d want %d %s", path, w.Code, want, w.Body.String())
		}
		if strings.Contains(w.Body.String(), "synthetic private raw text") || strings.Contains(w.Body.String(), "synthetic private goal") || strings.Contains(w.Body.String(), "synthetic context") {
			t.Fatal("private raw content leaked")
		}
		return w.Body.Bytes()
	}
	raw := call(owner, owner, "/v1/client/personal", 200)
	var v clientpersonal.View
	if json.Unmarshal(raw, &v) != nil || len(v.Requests) != 10 {
		t.Fatal("first page not bounded")
	}
	var page map[string]any
	if json.Unmarshal(raw, &page) != nil || page["next_request_cursor"] == nil {
		t.Fatalf("13 requests but no continuation from first 10: %s", raw)
	}
	endpoint := "/v1/client/personal/requests/confirmed-owner"
	var first, tail, foreignPage clientpersonal.RequestPage
	if v.NextRequestCursor != v.Requests[9].ID {
		t.Fatal("cursor not exact last row")
	}
	if json.Unmarshal(call(owner, owner, endpoint, 200), &first) != nil {
		t.Fatal("first")
	}
	if json.Unmarshal(call(owner, owner, endpoint+"?after="+v.NextRequestCursor, 200), &tail) != nil || len(tail.Items) != 3 || tail.NextCursor != "" || tail.IdentityID != owner {
		t.Fatal("tail readback")
	}
	if json.Unmarshal(call(foreign, foreign, endpoint, 200), &foreignPage) != nil || len(foreignPage.Items) != 10 {
		t.Fatal("foreign owner first")
	}
	call(owner, "", endpoint, 403)
	call(owner, foreign, endpoint, 403)
	call("", owner, endpoint, 401)
	call(owner, owner, endpoint+"?after="+foreignPage.NextCursor, 409)
	call(foreign, foreign, endpoint+"?after="+v.NextRequestCursor, 409)
	call(owner, owner, endpoint+"?after=invalid", 400)
	call(owner, owner, endpoint+"?after="+v.NextRequestCursor+"&after="+v.NextRequestCursor, 400)
	call(owner, owner, endpoint+"?identity_id="+foreign, 400)
	seen := map[string]bool{}
	for _, r := range append(first.Items, tail.Items...) {
		if seen[r.ID] {
			t.Fatal("duplicate")
		}
		seen[r.ID] = true
	}
	rows, e := db.Query("SELECT id::text FROM help_intents WHERE identity_id=$1::uuid ORDER BY created_at DESC,id DESC", owner)
	if e != nil {
		t.Fatal(e)
	}
	all := append(first.Items, tail.Items...)
	n := 0
	for rows.Next() {
		var expected string
		if e = rows.Scan(&expected); e != nil {
			t.Fatal(e)
		}
		if n >= len(all) || all[n].ID != expected {
			t.Fatal("order/owner mismatch")
		}
		n++
	}
	rows.Close()
	if n != 13 {
		t.Fatalf("count %d", n)
	}
	if os.Getenv("APGIC_RUN_PERSONAL_REQUEST_BROWSER") == "1" {
		server := httptest.NewServer(api)
		defer server.Close()
		signed := func(who string) string {
			c, e := manager.issue(who)
			if e != nil {
				t.Fatal(e)
			}
			return c.Name + "=" + c.Value
		}
		fixture, _ := json.Marshal(map[string]string{"owner": signed(owner), "ownerID": owner, "foreign": signed(foreign), "foreignID": foreign})
		harness, e := filepath.Abs("../../../apps/web/e2e/client-personal-requests-real.mjs")
		if e != nil {
			t.Fatal(e)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		cmd := exec.CommandContext(ctx, "node", harness)
		cmd.Env = append(os.Environ(), "APGIC_PERSONAL_REQUEST_ORIGIN="+server.URL, "APGIC_PERSONAL_REQUEST_FIXTURE="+string(fixture))
		output, e := cmd.CombinedOutput()
		if e != nil {
			t.Fatalf("real personal request history %v %s", e, output)
		}
		t.Logf("%s", output)
	}
	if _, err = db.Exec("INSERT INTO platform_account_restrictions(identity_id,restricted_by) VALUES($1::uuid,$2::uuid)", owner, foreign); err != nil {
		t.Fatal(err)
	}
	call(owner, owner, endpoint, 403)
	t.Log("CLIENT_REQUEST_HISTORY_SIGNED_READBACK_OK")
}
