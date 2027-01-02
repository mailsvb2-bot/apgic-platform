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
	execCommand "os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/demand"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/httpapi"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/persistentid"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/specialist"
)

// Existing live consultation fixtures invoke this after actual signed
// fulfillment, rescheduling, refunded cancellation or canonical provider failure.
// No separate booking source, fake time or external service is introduced.
func proveSpecialistWorkspaceJourney(t *testing.T, store *Checker, service *demand.Service, bookingID, seller string, clientCookie, foreignCookie *http.Cookie, key []byte, start time.Time, mode string) {
	t.Helper()
	id, e := persistentid.New()
	if e != nil {
		t.Fatal(e)
	}
	payload := "v2." + base64.RawURLEncoding.EncodeToString([]byte(fmt.Sprintf("%s|%s|%d", seller, id, time.Now().Add(time.Hour).Unix())))
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(payload))
	sellerCookie := &http.Cookie{Name: "__Host-apgic_session", Value: payload + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))}
	api := httpapi.New(httpapi.Options{Specialists: store, MobileWorkspaces: store, ConsultationJourney: store, ConsultationProvider: store, ClientPersonal: store, AccountDeletionIntake: store, Demand: service, Academy: store, Finance: store, ClientSessionKey: key})
	from := time.Date(start.UTC().Year(), start.UTC().Month(), 1, 0, 0, 0, 0, time.UTC)
	until := from.AddDate(0, 1, 0)
	path := "/v1/specialist/workspace?" + url.Values{"from": {from.Format(time.RFC3339)}, "until": {until.Format(time.RFC3339)}}.Encode()
	call := func(path string, cookie *http.Cookie, expected string, want int) string {
		t.Helper()
		r := httptest.NewRequest("GET", path, nil)
		if cookie != nil {
			r.AddCookie(cookie)
		}
		if expected != "" {
			r.Header.Set("X-Specialist-Workspace-Identity", expected)
		}
		w := httptest.NewRecorder()
		api.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("workspace %s HTTP %d want %d %s", path, w.Code, want, w.Body.String())
		}
		return w.Body.String()
	}
	raw := call(path, sellerCookie, seller, 200)
	var data struct {
		IdentityID  string `json:"identity_id"`
		From, Until time.Time
		Entries     []specialist.WorkspaceEntry `json:"entries"`
	}
	if json.Unmarshal([]byte(raw), &data) != nil || data.IdentityID != seller || !data.From.Equal(from) || !data.Until.Equal(until) {
		t.Fatal("owner/range envelope missing")
	}
	var entry *specialist.WorkspaceEntry
	for i := range data.Entries {
		if data.Entries[i].BookingID == bookingID {
			entry = &data.Entries[i]
			break
		}
	}
	if entry == nil || !entry.StartsAt.Equal(start) {
		t.Fatal("canonical booking missing or stale")
	}
	expectedState := "CONFIRMED"
	if mode == "cancelled" {
		expectedState = "CANCELLED"
	}
	if entry.BookingState != expectedState || (mode == "technical" && entry.ConsultationState != "TECHNICAL_FAILURE") {
		t.Fatalf("incorrect canonical booking %v", entry)
	}
	if strings.Contains(raw, "client_identity_id") || strings.Contains(raw, "provider_evidence") || strings.Contains(raw, "join_uri") {
		t.Fatal("private raw data or room grant exposed")
	}
	call(path, nil, "", 401)
	call(path, foreignCookie, seller, 403)
	call(path, clientCookie, seller, 403)
	foreign := call(path, foreignCookie, "", 200)
	if strings.Contains(foreign, bookingID) {
		t.Fatal("foreign workspace leaks booking")
	}
	// A switch to the other real participant cannot use a selected specialist
	// booking to read readiness or request a room under the new account.
	for _, action := range []string{"ready", "join"} {
		method := "GET"
		if action == "join" {
			method = "POST"
		}
		r := httptest.NewRequest(method, "/v1/consultations/"+bookingID+"/"+action, nil)
		r.AddCookie(clientCookie)
		r.Header.Set("X-Consultation-Participant-Identity", seller)
		r.Header.Set("X-APGIC-Request", "consultation-v1")
		w := httptest.NewRecorder()
		api.ServeHTTP(w, r)
		if w.Code != 403 || !strings.Contains(w.Body.String(), "CONSULT_PARTICIPANT_CHANGED") {
			t.Fatalf("cross-role action admitted %s HTTP %d", action, w.Code)
		}
	}
	if mode == "confirmed" {
		calendar := call("/v1/bookings/"+bookingID+"/calendar.ics", sellerCookie, "", 200)
		if !strings.Contains(calendar, "DTSTART:"+start.UTC().Format("20060102T150405Z")) {
			t.Fatal("calendar uses stale appointment")
		}
		for _, row := range []struct {
			cookie *http.Cookie
			want   int
		}{{sellerCookie, 200}, {clientCookie, 403}, {foreignCookie, 403}} {
			r := httptest.NewRequest("GET", "/v1/bookings/"+bookingID+"/calendar.ics", nil)
			r.AddCookie(row.cookie)
			r.Header.Set("X-Client-Personal-Identity", seller)
			w := httptest.NewRecorder()
			api.ServeHTTP(w, r)
			if w.Code != row.want {
				t.Fatalf("calendar owner fence HTTP %d want %d", w.Code, row.want)
			}
		}
	}
	financial := func() string {
		var value string
		if e := store.db.QueryRow(`SELECT jsonb_build_object('orders',(SELECT jsonb_agg(to_jsonb(o) ORDER BY o.id) FROM orders o WHERE o.booking_id=$1),'attempts',(SELECT jsonb_agg(to_jsonb(p) ORDER BY p.id) FROM payment_attempts p JOIN orders o ON o.id=p.order_id WHERE o.booking_id=$1),'refunds',(SELECT jsonb_agg(to_jsonb(r) ORDER BY r.id) FROM refund_requests r JOIN orders o ON o.id=r.order_id WHERE o.booking_id=$1))::text`, bookingID).Scan(&value); e != nil {
			t.Fatal(e)
		}
		return value
	}
	beforeFinancial := financial()
	if os.Getenv("APGIC_RUN_SPECIALIST_WORKSPACE_BROWSER") == "1" {
		server := httptest.NewServer(api)
		defer server.Close()
		signed := func(cookie *http.Cookie) string { return cookie.Name + "=" + cookie.Value }
		fixture, _ := json.Marshal(map[string]string{"seller": signed(sellerCookie), "sellerID": seller, "client": signed(clientCookie), "foreign": signed(foreignCookie), "booking": bookingID, "start": start.UTC().Format(time.RFC3339Nano), "state": mode})
		harness, e := filepath.Abs("../../../apps/web/e2e/specialist-workspace-real.mjs")
		if e != nil {
			t.Fatal(e)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
		defer cancel()
		cmd := execCommand.CommandContext(ctx, "node", harness)
		cmd.Env = append(os.Environ(), "APGIC_SPECIALIST_WORKSPACE_ORIGIN="+server.URL, "APGIC_SPECIALIST_WORKSPACE_FIXTURE="+string(fixture))
		output, e := cmd.CombinedOutput()
		if e != nil {
			t.Fatalf("native/web workspace %v %s", e, output)
		}
		t.Logf("%s", output)
		if mode == "confirmed" {
			var moved time.Time
			if e := store.db.QueryRow("SELECT starts_at FROM bookings WHERE id=$1", bookingID).Scan(&moved); e != nil || !moved.Equal(start.Add(time.Minute)) {
				t.Fatalf("native agreed transfer did not persist: %v %v", moved, e)
			}
		}
		if financial() != beforeFinancial {
			t.Fatal("specialist workspace changed financial owner")
		}
	}
	t.Log("SPECIALIST_WORKSPACE_SIGNED_CANONICAL_OWNER_OK", mode)
}
