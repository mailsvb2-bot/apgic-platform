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
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/httpapi"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/persistentid"
)

// A historical read projection fixture, not evidence of booking admission,
// payment capture or refund eligibility. Only a disposable loopback test DB
// is accepted, and historical source rows are in a separate synthetic schema.
// The actual responsibility view, report owner and authenticated GET are used.
func TestSignedNoShowFinanceHistoryPagination(t *testing.T) {
	dsn := os.Getenv("APGIC_NO_SHOW_HISTORY_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("isolated no-show history PostgreSQL fixture required")
	}
	dbURL, err := url.Parse(dsn)
	if err != nil || (dbURL.Hostname() != "127.0.0.1" && dbURL.Hostname() != "localhost") || !strings.HasSuffix(dbURL.Path, "_test") {
		t.Fatal("requires disposable loopback _test database")
	}
	ctx := context.Background()
	store, err := Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	actor := createDeletionOwner(t, store)
	if err = store.SetPlatformAdminGrant(ctx, actor, "history-test-operator", "synthetic-read-history", false); err != nil {
		t.Fatal(err)
	}

	id, err := persistentid.New()
	if err != nil {
		t.Fatal(err)
	}
	schema := "no_show_history_" + strings.ReplaceAll(id, "-", "")
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	mustExec(t, tx, "CREATE SCHEMA "+schema)
	mustExec(t, tx, "SET LOCAL search_path TO "+schema+",public")
	for _, table := range []string{"booking_slots", "bookings", "orders", "payment_attempts", "payment_effects"} {
		mustExec(t, tx, "CREATE TABLE "+schema+"."+table+" AS SELECT * FROM public."+table+" WITH NO DATA")
	}
	migration, err := os.ReadFile(filepath.Join("..", "..", "migrations", "000144_booking_no_show_responsibility.sql"))
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"booking_no_show_candidates", "booking_no_show_sources", "booking_no_show_responsibility"} {
		marker := "CREATE VIEW " + name + " AS"
		_, body, ok := strings.Cut(string(migration), marker)
		stmt, _, end := strings.Cut(body, ";")
		if !ok || !end {
			t.Fatalf("missing canonical view: %s", name)
		}
		mustExec(t, tx, marker+stmt)
	}
	// All synthetic cases tie on the same historical timestamp, so a cursor
	// using only ends_at would omit the three older rows. No provider or
	// mutation command is used and there is no real money.
	mustExec(t, tx, `INSERT INTO booking_slots(id,specialist_identity_id,tenant_scope)
 SELECT ('a1000000-0000-0000-0000-'||lpad(i::text,12,'0'))::uuid,'a9000000-0000-0000-0000-000000000001','specialist/live'
 FROM generate_series(1,103) i;`)
	mustExec(t, tx, `INSERT INTO bookings(id,slot_id,client_identity_id,state,starts_at,ends_at,updated_at)
 SELECT ('a2000000-0000-0000-0000-'||lpad(i::text,12,'0'))::uuid,
 ('a1000000-0000-0000-0000-'||lpad(i::text,12,'0'))::uuid,
 'a9000000-0000-0000-0000-000000000002','NO_SHOW',now()-interval '121 days',now()-interval '120 days',now()-interval '119 days'
 FROM generate_series(1,103) i;`)
	mustExec(t, tx, `INSERT INTO orders(id,booking_id,amount_minor,currency)
 SELECT ('a3000000-0000-0000-0000-'||lpad(i::text,12,'0'))::uuid,
 ('a2000000-0000-0000-0000-'||lpad(i::text,12,'0'))::uuid,10000,'RUB' FROM generate_series(1,103) i;`)
	mustExec(t, tx, `INSERT INTO payment_attempts(id,order_id,amount_minor,currency,state)
 SELECT ('a4000000-0000-0000-0000-'||lpad(i::text,12,'0'))::uuid,
 ('a3000000-0000-0000-0000-'||lpad(i::text,12,'0'))::uuid,10000,'RUB','SUCCEEDED' FROM generate_series(1,103) i;`)
	mustExec(t, tx, `INSERT INTO payment_effects(id,attempt_id,effect_kind,occurred_at)
 SELECT ('a5000000-0000-0000-0000-'||lpad(i::text,12,'0'))::uuid,
 ('a4000000-0000-0000-0000-'||lpad(i::text,12,'0'))::uuid,'CAPTURED',now()-interval '122 days' FROM generate_series(1,103) i;`)
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if _, err := store.db.ExecContext(ctx, "DROP SCHEMA "+schema+" CASCADE"); err != nil {
			t.Error(err)
		}
	}()
	q := dbURL.Query()
	q.Set("search_path", schema+",public")
	dbURL.RawQuery = q.Encode()
	reader, err := Open(ctx, dbURL.String())
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	sessionKey := []byte(strings.Repeat("h", 48))
	sessionID, err := persistentid.New()
	if err != nil {
		t.Fatal(err)
	}
	payload := base64.RawURLEncoding.EncodeToString([]byte(actor + "|" + sessionID + "|" + strconv.FormatInt(time.Now().Add(time.Hour).Unix(), 10)))
	token := "v2." + payload
	mac := hmac.New(sha256.New, sessionKey)
	_, _ = mac.Write([]byte(token))
	cookie := &http.Cookie{Name: "__Host-apgic_session", Value: token + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))}
	api := httpapi.New(httpapi.Options{Specialists: reader, ClientPersonal: reader, ClientSessionKey: sessionKey})
	type item struct {
		ID             string `json:"order_id"`
		Responsibility string `json:"responsibility"`
		RefundEligible bool   `json:"refund_eligible"`
	}
	type report struct {
		Items []item `json:"no_show_financial_review"`
		Page  struct {
			Total int    `json:"total_cases"`
			Size  int    `json:"page_size"`
			After string `json:"after"`
			Next  string `json:"next_cursor"`
		} `json:"no_show_financial_review_page"`
	}
	read := func(query string) report {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "https://localhost/v1/admin/finance"+query, nil)
		req.AddCookie(cookie)
		w := httptest.NewRecorder()
		api.ServeHTTP(w, req)
		if w.Code != 200 || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("history status=%d %s", w.Code, w.Body.String())
		}
		var out report
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	first := read("?days=30")
	if first.Page.Total != 103 || first.Page.Size != 100 || first.Page.After != "" || len(first.Items) != 100 || first.Page.Next != "a3000000-0000-0000-0000-000000000100" {
		t.Fatalf("first page: count=%d items=%d cursor=%q", first.Page.Total, len(first.Items), first.Page.Next)
	}
	second := read("?days=7&no_show_after=" + first.Page.Next)
	if second.Page.Total != 103 || second.Page.After != first.Page.Next || second.Page.Next != "" || len(second.Items) != 3 {
		t.Fatalf("second page: %+v", second)
	}
	for i, row := range append(first.Items, second.Items...) {
		if row.ID != fmt.Sprintf("a3000000-0000-0000-0000-%012d", i+1) || row.Responsibility != "UNKNOWN" || row.RefundEligible {
			t.Fatalf("history row %d: %+v", i, row)
		}
	}
	again := read("?days=90")
	if len(again.Items) != 100 || again.Page.Next != first.Page.Next || again.Items[0] != first.Items[0] {
		t.Fatal("history is not independent of reporting period")
	}
	if os.Getenv("APGIC_RUN_NO_SHOW_HISTORY_BROWSER") == "1" {
		server := httptest.NewServer(api)
		defer server.Close()
		harness, err := filepath.Abs("../../../apps/web/e2e/admin-finance-no-show-real.mjs")
		if err != nil {
			t.Fatal(err)
		}
		runCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
		cmd := exec.CommandContext(runCtx, "node", harness)
		cmd.Env = append(os.Environ(), "APGIC_NO_SHOW_HISTORY_ORIGIN="+server.URL, "APGIC_NO_SHOW_HISTORY_COOKIE="+cookie.Name+"="+cookie.Value)
		output, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("real browser: %v %s", err, output)
		}
		t.Logf("%s", output)
	}
}
