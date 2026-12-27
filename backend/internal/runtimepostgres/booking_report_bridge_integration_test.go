package runtimepostgres

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/httpapi"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/specialist"
)

// Run this exact pre-activation bridge binary against the synthetic migrated
// fixture of Stage26, including the specialist receipt. No fixture secrets are logged.
func TestBookingReportRollbackBridgePostgres(t *testing.T) {
	raw := os.Getenv("APGIC_REPORT_BRIDGE_FIXTURE")
	if raw == "" {
		t.Skip("requires isolated Stage26 fixture")
	}
	var f struct{ DSN, Key, Booking, Client, ClientCookie, Seller, SellerCookie, ClientReceipt, SellerReceipt string }
	if json.Unmarshal([]byte(raw), &f) != nil || f.DSN == "" || f.ClientReceipt == f.SellerReceipt || f.SellerReceipt == "" {
		t.Fatal("invalid fixture")
	}
	key, e := base64.StdEncoding.DecodeString(f.Key)
	if e != nil {
		t.Fatal(e)
	}
	ctx := context.Background()
	store, e := Open(ctx, f.DSN)
	if e != nil {
		t.Fatal(e)
	}
	defer store.Close()
	api := httpapi.New(httpapi.Options{Specialists: store, ClientPersonal: store, ClientSessionKey: key})
	meta := httptest.NewRecorder()
	api.ServeHTTP(meta, httptest.NewRequest("GET", "/v1/meta", nil))
	if meta.Code != 200 || !strings.Contains(meta.Body.String(), `"booking_report_compatibility":"participant-receipts-v1"`) {
		t.Fatal("compiled bridge metadata missing")
	}
	path := "/v1/client/bookings/" + f.Booking + "/service-reports"
	call := func(method, path, body, cookie, identity string, want int) string {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.AddCookie(&http.Cookie{Name: "__Host-apgic_session", Value: cookie})
		r.Header.Set("X-Booking-Report-Identity", identity)
		w := httptest.NewRecorder()
		api.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s status=%d want=%d", method, path, w.Code, want)
		}
		return w.Body.String()
	}
	read := func(want int) specialist.BookingServiceReportView {
		raw := call("GET", path, "", f.ClientCookie, f.Client, 200)
		var r specialist.BookingServiceReportView
		if json.Unmarshal([]byte(raw), &r) != nil || r.IdentityID != f.Client || r.ReporterRole != "CLIENT" || len(r.Reports) != want || strings.Contains(raw, f.SellerReceipt) {
			t.Fatal("bridge leaked or lost receipt")
		}
		return r
	}
	if read(1).Reports[0].ID != f.ClientReceipt {
		t.Fatal("original client receipt not restored")
	}
	call("GET", path, "", f.SellerCookie, f.Seller, 403)
	technical := fmt.Sprintf(`{"booking_id":%q,"kind":"TECHNICAL_FAILURE"}`, f.Booking)
	replay := call("POST", "/v1/booking-service-reports", technical, f.ClientCookie, f.Client, 200)
	if !strings.Contains(replay, f.ClientReceipt) || strings.Contains(replay, f.SellerReceipt) {
		t.Fatal("replay chose wrong participant")
	}
	complaint := fmt.Sprintf(`{"booking_id":%q,"kind":"COMPLAINT"}`, f.Booking)
	added := call("POST", "/v1/booking-service-reports", complaint, f.ClientCookie, f.Client, 200)
	if !strings.Contains(added, "COMPLAINT") {
		t.Fatal("bridge could not write after schema change")
	}
	read(2)
	call("POST", "/v1/booking-service-reports", complaint, f.ClientCookie, f.Client, 200)
	var n int
	if e := store.db.QueryRowContext(ctx, "SELECT count(*) FROM booking_service_reports WHERE booking_id=$1", f.Booking).Scan(&n); e != nil || n != 3 {
		t.Fatal("duplicate/lost participant data")
	}
	t.Log("ROLLBACK_BRIDGE_CLIENT_READ_REPLAY_NEW_WRITE_AND_ROLE_ISOLATION_OK")
}
