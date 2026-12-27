package runtimepostgres

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/clientpersonal"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/persistentid"
)

func readConsultationPurchaseHistoryProof(t *testing.T, api http.Handler, cookie *http.Cookie, owner, after string, limit, want int) clientpersonal.ConsultationPurchasePage {
	t.Helper()
	r := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/v1/client/personal/consultation-purchases?limit=%d&after=%s", limit, after), nil)
	if cookie != nil {
		r.AddCookie(cookie)
	}
	r.Header.Set("X-Consultation-Purchase-Identity", owner)
	w := httptest.NewRecorder()
	api.ServeHTTP(w, r)
	if w.Code != want || w.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("purchase history code %d want %d %s", w.Code, want, w.Body.String())
	}
	var page clientpersonal.ConsultationPurchasePage
	if want == 200 && (json.Unmarshal(w.Body.Bytes(), &page) != nil || page.IdentityID != owner || page.Items == nil) {
		t.Fatalf("invalid owner purchase page %s", w.Body.String())
	}
	return page
}
func proveConsultationPurchaseHistory(t *testing.T, store *Checker, api http.Handler, cookie, foreign *http.Cookie, owner, foreignID, specialistID, originalOrder, secondOrder, bookingID string, originalCreated, targetStart time.Time) {
	t.Helper()
	ctx := context.Background()
	id := func() string {
		v, e := persistentid.New()
		if e != nil {
			t.Fatal(e)
		}
		return v
	}
	execSQL := func(q string, args ...any) {
		if _, e := store.db.ExecContext(ctx, q, args...); e != nil {
			t.Fatal(e)
		}
	}
	var beforeMoney, beforeAttempts int
	if err := store.db.QueryRowContext(ctx, "SELECT (SELECT count(*) FROM ledger_entries),(SELECT count(*) FROM payment_attempts)").Scan(&beforeMoney, &beforeAttempts); err != nil {
		t.Fatal(err)
	}
	// Canonical non-purchase reservations crowd out the 30 upcoming rows.
	// Materialize each through the existing hold/booking functions; no order,
	// payment, consultation result or private message is manufactured.
	now := time.Now().UTC()
	for i := 0; i < 35; i++ {
		slot, hold, booking := id(), id(), id()
		at := now.Add(24*time.Hour + time.Duration(i)*30*time.Minute)
		execSQL("INSERT INTO booking_slots(id,specialist_identity_id,tenant_scope,starts_at,ends_at,exclusive) VALUES($1,$2,'tenant/ci-purchase-history',$3,$4,true)", slot, specialistID, at, at.Add(30*time.Minute))
		var ok bool
		var reason string
		if e := store.db.QueryRowContext(ctx, "SELECT acquired,reason_code FROM apgic_acquire_slot_hold($1::uuid,$2::uuid,$3::uuid,$4,$5)", hold, slot, owner, now.Add(10*time.Minute), now).Scan(&ok, &reason); e != nil || !ok {
			t.Fatalf("nonpurchase hold %v %s", e, reason)
		}
		if e := store.db.QueryRowContext(ctx, "SELECT created,reason_code FROM apgic_create_booking_from_hold($1::uuid,$2::uuid,$3)", booking, hold, now).Scan(&ok, &reason); e != nil || !ok {
			t.Fatalf("nonpurchase booking %v %s", e, reason)
		}
	}
	ordinary, err := store.ReadClientPersonal(ctx, owner, 20, nil, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(ordinary.Upcoming) != 30 {
		t.Fatalf("expected capped upcoming projection %d", len(ordinary.Upcoming))
	}
	for _, row := range ordinary.Upcoming {
		if row.ID == bookingID || row.Purchase != nil {
			t.Fatalf("paid booking was not outside capped list: %+v", row)
		}
	}
	readConsultationPurchaseHistoryProof(t, api, nil, owner, "", 20, 401)
	readConsultationPurchaseHistoryProof(t, api, foreign, owner, "", 20, 403)
	foreignPage := readConsultationPurchaseHistoryProof(t, api, foreign, foreignID, "", 20, 200)
	if len(foreignPage.Items) != 0 {
		t.Fatal("foreign orders leaked")
	}
	readConsultationPurchaseHistoryProof(t, api, foreign, foreignID, originalOrder, 1, 404)
	first := readConsultationPurchaseHistoryProof(t, api, cookie, owner, "", 1, 200)
	if len(first.Items) != 1 || first.Items[0].OrderID != secondOrder || first.NextCursor != secondOrder || first.Items[0].Purchase.PaymentVerified {
		t.Fatalf("wrong recent pending order %+v", first)
	}
	second := readConsultationPurchaseHistoryProof(t, api, cookie, owner, first.NextCursor, 1, 200)
	if len(second.Items) != 1 || second.NextCursor != "" || second.Items[0].OrderID != originalOrder || second.Items[0].BookingID != bookingID || !second.Items[0].OrderCreatedAt.Equal(originalCreated) || !second.Items[0].StartsAt.Equal(targetStart) || !second.Items[0].Purchase.PaymentVerified {
		t.Fatalf("immutable paid order chronology lost %+v", second)
	}
	if os.Getenv("APGIC_RUN_CONSULTATION_PURCHASE_HISTORY_BROWSER") == "1" {
		server := httptest.NewServer(api)
		defer server.Close()
		payload, err := json.Marshal([]map[string]string{{"identity": owner, "cookie": cookie.Name + "=" + cookie.Value}, {"identity": foreignID, "cookie": foreign.Name + "=" + foreign.Value}})
		if err != nil {
			t.Fatal(err)
		}
		harness, err := filepath.Abs("../../../apps/web/e2e/consultation-purchase-history-real.mjs")
		if err != nil {
			t.Fatal(err)
		}
		runCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
		cmd := exec.CommandContext(runCtx, "node", harness)
		cmd.Env = append(os.Environ(), "APGIC_PURCHASE_HISTORY_TEST_ORIGIN="+server.URL, "APGIC_PURCHASE_HISTORY_TEST_BUYERS="+string(payload), "APGIC_PURCHASE_HISTORY_TEST_ORDER="+originalOrder, "APGIC_PURCHASE_HISTORY_TEST_BOOKING="+bookingID)
		output, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("signed purchase history browser %v %s", err, output)
		}
		t.Logf("%s", output)
	}
	var money, attempts int
	if err := store.db.QueryRowContext(ctx, "SELECT (SELECT count(*) FROM ledger_entries),(SELECT count(*) FROM payment_attempts)").Scan(&money, &attempts); err != nil || money != beforeMoney || attempts != beforeAttempts {
		t.Fatalf("read-only recovery changed money/effects %d/%d %v", money, attempts, err)
	}
	// The signed direct booking owner remains sole access authority.
	r := httptest.NewRequest(http.MethodGet, "/v1/bookings/"+bookingID+"/order", nil)
	r.AddCookie(foreign)
	w := httptest.NewRecorder()
	api.ServeHTTP(w, r)
	if w.Code != 404 || strings.Contains(w.Body.String(), originalOrder) {
		t.Fatalf("foreign original order %d %s", w.Code, w.Body.String())
	}
}
