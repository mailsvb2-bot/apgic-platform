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
func proveConsultationPurchaseHistory(t *testing.T, store *Checker, api http.Handler, cookie, foreign *http.Cookie, owner, foreignID, specialistID, originalOrder, secondOrder, bookingID string, originalCreated, originalStart, targetStart time.Time) {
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
		if i == 30 {
			at = now.Add(24*time.Hour + 29*30*time.Minute)
		} // equal timestamp across page boundary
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
	// Upcoming navigation reaches the later confirmed paid appointment without
	// pretending the first 30 rows were the entire personal schedule.
	if ordinary.NextUpcomingCursor == "" {
		t.Fatal("missing upcoming cursor")
	}
	readUpcoming := func(path, expected string, cookie *http.Cookie, want int) []byte {
		t.Helper()
		r := httptest.NewRequest("GET", path, nil)
		if cookie != nil {
			r.AddCookie(cookie)
		}
		if expected != "" {
			r.Header.Set("X-Client-Personal-Identity", expected)
		}
		w := httptest.NewRecorder()
		api.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("upcoming %s: %d want %d %s", path, w.Code, want, w.Body.String())
		}
		return w.Body.Bytes()
	}
	pagePath := "/v1/client/personal/upcoming/confirmed-owner"
	exactPath := func(id string) string { return "/v1/client/personal/upcoming/" + id + "/confirmed-owner" }
	var firstUpcoming, nextUpcoming clientpersonal.UpcomingPage
	if err = json.Unmarshal(readUpcoming(pagePath, owner, cookie, 200), &firstUpcoming); err != nil || len(firstUpcoming.Items) != 30 || firstUpcoming.NextCursor == "" {
		t.Fatalf("first page %+v %v", firstUpcoming, err)
	}
	if err = json.Unmarshal(readUpcoming(pagePath+"?after="+firstUpcoming.NextCursor, owner, cookie, 200), &nextUpcoming); err != nil || len(nextUpcoming.Items) < 5 {
		t.Fatalf("continuation %+v %v", nextUpcoming, err)
	}
	lastFirst, firstNext := firstUpcoming.Items[29], nextUpcoming.Items[0]
	if !lastFirst.StartsAt.Equal(firstNext.StartsAt) || lastFirst.ID >= firstNext.ID {
		t.Fatalf("tied rows not ordered across boundary: %+v %+v", lastFirst, firstNext)
	}
	seen := map[string]bool{}
	for _, row := range append(firstUpcoming.Items, nextUpcoming.Items...) {
		if seen[row.ID] {
			t.Fatal("duplicate upcoming row")
		}
		seen[row.ID] = true
	}
	if !seen[bookingID] {
		t.Fatal("later paid booking still hidden")
	}
	var exact clientpersonal.UpcomingBooking
	if err = json.Unmarshal(readUpcoming(exactPath(bookingID), owner, cookie, 200), &exact); err != nil || exact.Item == nil || exact.Item.ID != bookingID || !exact.Item.StartsAt.Equal(targetStart) || exact.Item.Purchase == nil || !exact.Item.Purchase.PaymentVerified {
		t.Fatalf("later exact booking %+v %v", exact, err)
	}
	if err = json.Unmarshal(readUpcoming(exactPath(bookingID), foreignID, foreign, 200), &exact); err != nil || exact.Item != nil {
		t.Fatal("foreign exact booking exposed")
	}
	readUpcoming(pagePath, owner, foreign, 403)
	readUpcoming(pagePath, "", cookie, 403)
	readUpcoming(pagePath+"?after="+firstUpcoming.NextCursor, foreignID, foreign, 409)
	readUpcoming(pagePath+"?after=invalid", owner, cookie, 400)
	// The actual paid booking was transferred before this fixture. Its old
	// start tuple must no longer anchor the new chronological stream.
	if originalStart.Equal(targetStart) {
		t.Fatal("invalid moved fixture")
	}
	readUpcoming(pagePath+"?after="+clientpersonal.EncodeCursor(originalStart, bookingID), owner, cookie, 409)
	// Remove the exact non-purchase anchor through the existing canonical
	// no-order cancellation owner, then reject the now-stale cursor.
	cancelTx, e := store.db.BeginTx(ctx, nil)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = cancelTx.ExecContext(ctx, "SELECT id FROM bookings WHERE id=$1::uuid FOR UPDATE", lastFirst.ID); e != nil {
		cancelTx.Rollback()
		t.Fatal(e)
	}
	if _, e = cancelUnfundedBookingTx(ctx, cancelTx, lastFirst.ID); e != nil {
		cancelTx.Rollback()
		t.Fatal(e)
	}
	if e = cancelTx.Commit(); e != nil {
		t.Fatal(e)
	}
	readUpcoming(pagePath+"?after="+firstUpcoming.NextCursor, owner, cookie, 409)
	if err = json.Unmarshal(readUpcoming(exactPath(lastFirst.ID), owner, cookie, 200), &exact); err != nil || exact.Item != nil {
		t.Fatal("cancelled anchor still active")
	}
	// Materialize enough synthetic, unfunded reservations and canonical
	// cancellations to exercise the actual default Web/native history page.
	// Never alter a paid booking or add a financial event for this fixture.
	for i := 0; i < 22; i++ {
		slot, hold, historical := id(), id(), id()
		at := now.Add(72*time.Hour + time.Duration(i)*30*time.Minute)
		execSQL("INSERT INTO booking_slots(id,specialist_identity_id,tenant_scope,starts_at,ends_at,exclusive) VALUES($1,$2,'tenant/ci-purchase-history',$3,$4,true)", slot, specialistID, at, at.Add(30*time.Minute))
		var ok bool
		var reason string
		if e := store.db.QueryRowContext(ctx, "SELECT acquired,reason_code FROM apgic_acquire_slot_hold($1::uuid,$2::uuid,$3::uuid,$4,$5)", hold, slot, owner, now.Add(10*time.Minute), now).Scan(&ok, &reason); e != nil || !ok {
			t.Fatalf("history hold %v %s", e, reason)
		}
		if e := store.db.QueryRowContext(ctx, "SELECT created,reason_code FROM apgic_create_booking_from_hold($1::uuid,$2::uuid,$3)", historical, hold, now).Scan(&ok, &reason); e != nil || !ok {
			t.Fatalf("history booking %v %s", e, reason)
		}
		tx, e := store.db.BeginTx(ctx, nil)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = tx.ExecContext(ctx, "SELECT id FROM bookings WHERE id=$1::uuid FOR UPDATE", historical); e != nil {
			tx.Rollback()
			t.Fatal(e)
		}
		if _, e = cancelUnfundedBookingTx(ctx, tx, historical); e != nil {
			tx.Rollback()
			t.Fatal(e)
		}
		if e = tx.Commit(); e != nil {
			t.Fatal(e)
		}
	}
	historyPath := "/v1/client/personal?limit=2"
	var history1, history2 clientpersonal.View
	if e := json.Unmarshal(readUpcoming(historyPath, owner, cookie, 200), &history1); e != nil || len(history1.History) != 2 || history1.NextHistoryCursor == "" {
		t.Fatalf("history first page %+v %v", history1, e)
	}
	if e := json.Unmarshal(readUpcoming(historyPath+"&history_cursor="+history1.NextHistoryCursor, owner, cookie, 200), &history2); e != nil || len(history2.History) < 1 {
		t.Fatalf("history next page %+v %v", history2, e)
	}
	seenHistory := map[string]bool{}
	for _, row := range append(history1.History, history2.History...) {
		if seenHistory[row.ID] {
			t.Fatal("duplicate personal history")
		}
		seenHistory[row.ID] = true
	}
	readUpcoming(historyPath+"&history_cursor="+history1.NextHistoryCursor, foreignID, foreign, 409)
	readUpcoming(historyPath+"&history_cursor="+history1.NextHistoryCursor, owner, foreign, 403)
	anchor := history1.History[len(history1.History)-1]
	readUpcoming(historyPath+"&history_cursor="+clientpersonal.EncodeCursor(anchor.StartsAt.Add(time.Second), anchor.ID), owner, cookie, 409)
	readUpcoming(historyPath+"&history_cursor="+clientpersonal.EncodeCursor(firstUpcoming.Items[3].StartsAt, firstUpcoming.Items[3].ID), owner, cookie, 409)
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
	// The independently selected purchase remains available even when it is on
	// a different page. Foreign owners cannot distinguish its presence.
	readExact := func(query, expected string, c *http.Cookie, want int) clientpersonal.ConsultationPurchasePage {
		t.Helper()
		r := httptest.NewRequest(http.MethodGet, "/v1/client/personal/consultation-purchases?"+query, nil)
		if c != nil {
			r.AddCookie(c)
		}
		r.Header.Set("X-Consultation-Purchase-Identity", expected)
		w := httptest.NewRecorder()
		api.ServeHTTP(w, r)
		if w.Code != want || w.Header().Get("Cache-Control") != "private, no-store" {
			t.Fatalf("exact purchase %d want %d %s", w.Code, want, w.Body.String())
		}
		var page clientpersonal.ConsultationPurchasePage
		if want == 200 && (json.Unmarshal(w.Body.Bytes(), &page) != nil || page.IdentityID != expected || page.Items == nil || page.NextCursor != "") {
			t.Fatalf("invalid exact purchase %s", w.Body.String())
		}
		return page
	}
	q := "booking_id=" + bookingID
	selected := readExact(q, owner, cookie, 200)
	if len(selected.Items) != 1 || selected.Items[0].BookingID != bookingID || selected.Items[0].OrderID != originalOrder || !selected.Items[0].Purchase.PaymentVerified || !selected.Items[0].StartsAt.Equal(targetStart) {
		t.Fatalf("exact purchase changed canonical facts %+v", selected)
	}
	if p := readExact(q, foreignID, foreign, 200); len(p.Items) != 0 {
		t.Fatal("foreign exact purchase leaked")
	}
	readExact(q, owner, foreign, 403)
	readExact(q, owner, nil, 401)
	for _, bad := range []string{q + "&limit=1", q + "&after=" + originalOrder, q + "&booking_id=" + bookingID, "booking_id=bad", "booking_id=%ZZ"} {
		readExact(bad, owner, cookie, 400)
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
