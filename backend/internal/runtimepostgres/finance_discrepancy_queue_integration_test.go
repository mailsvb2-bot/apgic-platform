package runtimepostgres

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	execCommand "os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/finance"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/persistentid"
)

// Called by the existing isolated, signed specialist finance journey before
// the synthetic provider's final contradictory payout observation. All new
// queue rows come from verified provider observations and canonical
// reconciliation, not direct inserts or bypassing the append-only guards.
func proveDiscrepancyQueueJourney(t *testing.T, store *Checker, instructionID string, signed func(FinanceEvidencePayload, bool, int) time.Time) {
	t.Helper()
	ctx := context.Background()
	newID := func() string {
		id, err := persistentid.New()
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	actor := newID()
	if _, err := store.db.ExecContext(ctx, `INSERT INTO identities(id) VALUES ($1::uuid)`, actor); err != nil {
		t.Fatal(err)
	}
	f := newEventRefundOperator(t, store, actor)
	const path = "/v1/finance/operations/discrepancies"
	call := func(method, url, body string, want int, cookies ...*http.Cookie) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, "https://localhost"+url, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		for _, cookie := range cookies {
			req.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		f.api.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("queue %s %s got %d want %d: %s", method, url, w.Code, want, w.Body.String())
		}
		return w
	}
	read := func(query string) finance.OpenDiscrepancyPage {
		t.Helper()
		w := call(http.MethodGet, path+query, "", 200, f.session)
		var page finance.OpenDiscrepancyPage
		if err := json.Unmarshal(w.Body.Bytes(), &page); err != nil || page.Items == nil || page.OperatorIdentityID != actor || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("invalid page %v %s", err, w.Body.String())
		}
		return page
	}
	if before := read("?limit=100"); before.TotalOpen != 0 || len(before.Items) != 0 || before.NextCursor != "" {
		t.Fatalf("queue fixture must start empty: %+v", before)
	}
	// Financial writes below are synthetic signed evidence, followed by
	// internal reconciliation. No provider request, payment or payout.
	start := time.Now().UTC().Add(-time.Hour)
	for i := 0; i < 103; i++ {
		signed(FinanceEvidencePayload{
			EvidenceKind: "STATEMENT_LINE", SettlementInstructionID: instructionID,
			ProviderReference: fmt.Sprintf("queue-test-statement/%d", i),
			GrossAmountMinor:  20000, ProviderFeeMinor: int64(350 + i), Currency: "RUB",
		}, true, 200)
		report, err := store.ReconcileFinanceProvider(ctx, financeTestProviderB, start, start.Add(2*time.Hour+time.Duration(i)*time.Second))
		if err != nil || report.Mismatched != 1 || report.Pending != 0 || report.Matched != 0 {
			t.Fatalf("synthetic reconciliation %d: %+v %v", i, report, err)
		}
	}
	economicCounts := func() [4]int {
		t.Helper()
		var result [4]int
		if err := store.db.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM ledger_entries),
(SELECT count(*) FROM payment_effects),(SELECT count(*) FROM finance_payout_decisions),
(SELECT count(*) FROM finance_discrepancy_resolutions)`).Scan(&result[0], &result[1], &result[2], &result[3]); err != nil {
			t.Fatal(err)
		}
		return result
	}
	before := economicCounts()
	first := read("?limit=100")
	if first.TotalOpen != 103 || len(first.Items) != 100 || first.NextCursor != first.Items[99].DiscrepancyID {
		t.Fatalf("first page: count=%d items=%d cursor=%q", first.TotalOpen, len(first.Items), first.NextCursor)
	}
	cursor := first.NextCursor
	browserEnabled := os.Getenv("APGIC_RUN_FINANCE_QUEUE_BROWSER") == "1"
	if browserEnabled {
		server := httptest.NewServer(f.api)
		defer server.Close()
		harness, err := filepath.Abs("../../../apps/web/e2e/finance-discrepancy-queue-real.mjs")
		if err != nil {
			t.Fatal(err)
		}
		runCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
		cmd := execCommand.CommandContext(runCtx, "node", harness)
		cmd.Env = append(os.Environ(), "APGIC_FINANCE_QUEUE_TEST_ORIGIN="+server.URL,
			"APGIC_FINANCE_QUEUE_TEST_COOKIE="+f.session.Name+"="+f.session.Value,
			"APGIC_FINANCE_QUEUE_TEST_CURSOR="+cursor)
		output, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("real finance queue browser: %v %s", err, output)
		}
		t.Logf("%s", output)
	}
	// Resolve exactly the cursor with a real synthetic TOTP and signed
	// operator session. Its immutable position must remain usable.
	request := `{"idempotency_key":"queue-boundary-test","kind":"OPERATIONAL_EXCEPTION_ACCEPTED","reason":"Synthetic reconciliation review accepted","evidence_refs":["ticket/queue-boundary"]}`
	call(http.MethodPost, path+"/"+cursor+"/resolutions", request, 428, f.session)
	f.verify()
	call(http.MethodPost, path+"/"+cursor+"/resolutions", request, 201, f.session, f.step)
	call(http.MethodGet, path+"/"+cursor, "", 200, f.session)
	second := read("?limit=100&after=" + cursor)
	if second.TotalOpen != 102 || len(second.Items) != 3 || second.NextCursor != "" {
		t.Fatalf("resolved boundary page: %+v", second)
	}
	seen := map[string]bool{}
	for _, item := range first.Items {
		seen[item.DiscrepancyID] = true
	}
	for i, item := range second.Items {
		if seen[item.DiscrepancyID] || item.CreatedAt.Before(first.Items[99].CreatedAt) || item.ProviderFeeMinor != int64(450+i) {
			t.Fatalf("incorrect continuation %+v", item)
		}
		seen[item.DiscrepancyID] = true
	}
	if len(seen) != 103 {
		t.Fatal("omitted or repeated open history")
	}
	call(http.MethodGet, path+"?after="+cursor, "", 401)
	call(http.MethodGet, path+"?after="+cursor, "", 403, f.signedCookie(financeTestClientID))
	for _, query := range []string{"?after=", "?after=bad", "?after=%zz", "?after=" + cursor + "&after=" + cursor, "?after=" + newID()} {
		call(http.MethodGet, path+query, "", 400, f.session)
	}
	var audited int
	expectedAudits := 9
	if browserEnabled {
		expectedAudits += 6 // Two independent browser journeys, each with three pages.
	}
	if err := store.db.QueryRowContext(ctx, `SELECT count(*) FROM audit_records WHERE actor_id=$1 AND action='authorization.decision' AND new_state->>'action'='finance.discrepancy.list'`, actor).Scan(&audited); err != nil || audited != expectedAudits {
		t.Fatalf("every continuation must create the existing authorization audit: %d %v", audited, err)
	}
	after := economicCounts()
	before[3]++
	if after != before {
		t.Fatalf("paging/operational review changed financial effects: before %v after %v", before, after)
	}
	// The same signed session must lose access immediately when its grant
	// is revoked, even though its continuation cursor was valid.
	if err := store.RevokeFinanceOperator(ctx, f.grant, "synthetic/approval", "isolated queue test", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	call(http.MethodGet, path+"?after="+cursor, "", 403, f.session)
	var denied int
	if err := store.db.QueryRowContext(ctx, `SELECT count(*) FROM audit_records WHERE actor_id=$1 AND action='authorization.decision' AND new_state->>'action'='finance.discrepancy.list' AND new_state->>'decision'='DENY'`, actor).Scan(&denied); err != nil || denied != 1 {
		t.Fatalf("revoked page denial audit: %d %v", denied, err)
	}
	// Regrant restores only this authenticated operator's read authority;
	// it does not change the resolved cursor or financial state.
	if _, err := store.GrantFinanceOperator(ctx, actor, "synthetic/approval", "isolated-queue-regrant", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	regranted := read("?limit=100&after=" + cursor)
	if regranted.TotalOpen != 102 || len(regranted.Items) != 3 || regranted.NextCursor != "" || economicCounts() != before {
		t.Fatal("regrant changed queue truth or financial effects")
	}
	call(http.MethodGet, path+"?after="+cursor, "", 403, f.signedCookie(financeTestClientID))
	// Even a different operator with a valid grant cannot consume a stale
	// page, pinned outcome or draft bound to the first operator.
	other := newID()
	if _, err := store.db.ExecContext(ctx, `INSERT INTO identities(id) VALUES ($1::uuid)`, other); err != nil {
		t.Fatal(err)
	}
	if _, err := store.GrantFinanceOperator(ctx, other, "synthetic/approval", "isolated-other-operator", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	for _, req := range []struct{ method, url, body string }{
		{http.MethodGet, path + "?after=" + cursor, ""},
		{http.MethodGet, path + "/" + second.Items[0].DiscrepancyID, ""},
		{http.MethodPost, path + "/" + second.Items[0].DiscrepancyID + "/resolutions", request},
	} {
		r := httptest.NewRequest(req.method, "https://localhost"+req.url, strings.NewReader(req.body))
		r.Header.Set("X-Finance-Identity", actor)
		r.AddCookie(f.signedCookie(other))
		w := httptest.NewRecorder()
		f.api.ServeHTTP(w, r)
		if w.Code != 403 {
			t.Fatalf("changed operator request %s %s got %d: %s", req.method, req.url, w.Code, w.Body.String())
		}
	}
	var switchedDenied int
	if err := store.db.QueryRowContext(ctx, `SELECT count(*) FROM audit_records WHERE actor_id=$1 AND action='authorization.decision'
AND new_state->>'decision'='DENY'`, other).Scan(&switchedDenied); err != nil || switchedDenied != 3 || economicCounts() != before {
		t.Fatalf("switched operator denial audits %d %v", switchedDenied, err)
	}
	t.Log("REAL_SIGNED_FINANCE_DISCREPANCY_QUEUE_103_AND_RESOLVED_CURSOR_OK")
}
