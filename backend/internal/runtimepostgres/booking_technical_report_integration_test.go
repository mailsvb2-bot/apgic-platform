package runtimepostgres

import (
	"context"
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base32"
	"encoding/base64"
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

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/connector"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/demand"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/httpapi"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/persistentid"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/specialist"
)

// Existing live slot, signed synthetic payment and provider lifecycle at the actual readiness window. No external actions.
func proveTechnicalFailureReport(t *testing.T, store *Checker, service *demand.Service, bookingID, client, seller, foreign string, cookie, foreignCookie *http.Cookie, key []byte, start time.Time) {
	t.Helper()
	ctx := context.Background()
	id := func() string {
		v, e := persistentid.New()
		if e != nil {
			t.Fatal(e)
		}
		return v
	}
	provider := id()
	if _, e := store.db.ExecContext(ctx, "INSERT INTO connector_instances(id,capability_class,provider_kind,status,config_ref) VALUES($1,'COMMUNICATION_PROVIDER','ci-technical','ACTIVE',$2)", provider, "secret://isolated-ci/"+provider); e != nil {
		t.Fatal(e)
	}
	pub, priv, e := ed25519.GenerateKey(nil)
	if e != nil {
		t.Fatal(e)
	}
	adminKey := [32]byte{4, 5, 6}
	api := httpapi.New(httpapi.Options{ModerationMFAKey: adminKey, Demand: service, Specialists: store, ClientPersonal: store, ConsultationProvider: store, ConsultationJourney: store, ProviderWebhookKeys: connectorWebhookKeyMap{provider + "/technical-fixture": pub}, ClientSessionKey: key})
	path := "/v1/client/bookings/" + bookingID + "/service-reports"
	request := func(method, path, body string, actor *http.Cookie, expected string, want int) string {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		if actor != nil {
			req.AddCookie(actor)
		}
		if expected != "" {
			req.Header.Set("X-Booking-Report-Identity", expected)
		}
		rec := httptest.NewRecorder()
		api.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Fatalf("%s %s: %d want %d %s", method, path, rec.Code, want, rec.Body.String())
		}
		return rec.Body.String()
	}
	payload := "v2." + base64.RawURLEncoding.EncodeToString([]byte(fmt.Sprintf("%s|%s|%d", seller, id(), time.Now().Add(time.Hour).Unix())))
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(payload))
	sellerCookie := &http.Cookie{Name: "__Host-apgic_session", Value: payload + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))}
	specialistPath := "/v1/specialist/bookings/" + bookingID + "/technical-reports"
	specialistPost := "/v1/specialist/booking-technical-reports"
	body := fmt.Sprintf(`{"booking_id":%q,"kind":"TECHNICAL_FAILURE"}`, bookingID)
	read := func(eligible bool, count int) specialist.BookingServiceReportView {
		raw := request("GET", path, "", cookie, client, 200)
		var out specialist.BookingServiceReportView
		if json.Unmarshal([]byte(raw), &out) != nil || out.IdentityID != client || out.BookingID != bookingID || out.TechnicalFailureEligible != eligible || len(out.Reports) != count || strings.Contains(raw, "provider-evidence") {
			t.Fatal(raw)
		}
		return out
	}
	read(false, 0)
	readSeller := func(eligible bool, count int) specialist.BookingServiceReportView {
		raw := request("GET", specialistPath, "", sellerCookie, seller, 200)
		var out specialist.BookingServiceReportView
		if json.Unmarshal([]byte(raw), &out) != nil || out.IdentityID != seller || out.ReporterRole != "SPECIALIST" || out.BookingID != bookingID || out.TechnicalFailureEligible != eligible || len(out.Reports) != count || strings.Contains(raw, "provider-evidence") {
			t.Fatal(raw)
		}
		return out
	}
	readSeller(false, 0)
	request("POST", specialistPost, body, sellerCookie, seller, 403)
	request("GET", specialistPath, "", cookie, client, 403)
	request("GET", specialistPath, "", foreignCookie, foreign, 403)
	request("GET", specialistPath, "", nil, "", 401)
	request("GET", path, "", sellerCookie, seller, 403)
	request("POST", specialistPost, fmt.Sprintf(`{"booking_id":%q,"kind":"COMPLAINT"}`, bookingID), sellerCookie, seller, 400)
	if _, e := store.db.ExecContext(ctx, "INSERT INTO booking_service_reports(id,booking_id,kind) VALUES($1,$2,'TECHNICAL_FAILURE')", id(), bookingID); e == nil {
		t.Fatal("direct insert without lifecycle evidence succeeded")
	}
	request("POST", "/v1/booking-service-reports", body, cookie, client, 403)
	request("GET", path, "", foreignCookie, client, 403)
	request("GET", path, "", foreignCookie, foreign, 403)
	request("GET", path, "", nil, "", 401)
	t.Logf("real readiness window opens %s", start.Add(-15*time.Minute))
	if delay := time.Until(start.Add(-14 * time.Minute)); delay > 0 {
		time.Sleep(delay)
	}
	postFact := func(seq uint64, kind, role string) {
		t.Helper()
		payload, _ := json.Marshal(ConsultationProviderEvent{BookingID: bookingID, FactType: kind, Role: role, ProviderReference: "fixture-room/" + bookingID, EvidenceRef: "provider-evidence/" + kind + "/" + role})
		raw := connectorWebhookSigningPayload{ConnectorInstanceID: provider, ExternalEventID: id(), StreamID: "consultation/" + bookingID, Sequence: seq, KeyID: "technical-fixture", OccurredAt: time.Now().UTC().Truncate(time.Microsecond), Payload: payload}
		message, _ := json.Marshal(raw)
		envelope := connector.WebhookEnvelope{ConnectorInstanceID: raw.ConnectorInstanceID, ExternalEventID: raw.ExternalEventID, StreamID: raw.StreamID, Sequence: raw.Sequence, KeyID: raw.KeyID, OccurredAt: raw.OccurredAt, Payload: raw.Payload, Signature: base64.StdEncoding.EncodeToString(ed25519.Sign(priv, message))}
		bytes, _ := json.Marshal(envelope)
		request("POST", "/v1/consultation-provider-webhooks", string(bytes), nil, "", 200)
	}
	postFact(1, "JOINED", "CLIENT")
	postFact(2, "JOINED", "SPECIALIST")
	postFact(3, "STARTED", "SYSTEM")
	postFact(4, "RECOVERY_STARTED", "SYSTEM")
	postFact(5, "TECHNICAL_FAILURE", "SYSTEM")
	read(true, 0)
	readSeller(true, 0)
	if os.Getenv("APGIC_RUN_SPECIALIST_WORKSPACE_BROWSER") == "1" {
		proveSpecialistWorkspaceJourney(t, store, service, bookingID, seller, cookie, foreignCookie, key, start, "technical")
	}
	financial := func() string {
		var state string
		if e := store.db.QueryRowContext(ctx, `SELECT jsonb_build_object('orders',(SELECT jsonb_agg(to_jsonb(o) ORDER BY o.id) FROM orders o WHERE o.booking_id=$1),'refunds',(SELECT jsonb_agg(to_jsonb(r) ORDER BY r.id) FROM refund_requests r JOIN orders o ON o.id=r.order_id WHERE o.booking_id=$1),'attempts',(SELECT jsonb_agg(to_jsonb(p) ORDER BY p.id) FROM payment_attempts p JOIN orders o ON o.id=p.order_id WHERE o.booking_id=$1))::text`, bookingID).Scan(&state); e != nil {
			t.Fatal(e)
		}
		return state
	}
	beforeFinancial := financial()
	if os.Getenv("APGIC_RUN_TECHNICAL_REPORT_BROWSER") == "1" {
		server := httptest.NewServer(api)
		defer server.Close()
		fixture, _ := json.Marshal(map[string]string{"owner": cookie.Name + "=" + cookie.Value, "foreign": foreignCookie.Name + "=" + foreignCookie.Value, "ownerID": client, "seller": sellerCookie.Name + "=" + sellerCookie.Value, "sellerID": seller, "booking": bookingID})
		harness, e := filepath.Abs("../../../apps/web/e2e/booking-technical-report-real.mjs")
		if e != nil {
			t.Fatal(e)
		}
		runCtx, stop := context.WithTimeout(ctx, 4*time.Minute)
		defer stop()
		cmd := execCommand.CommandContext(runCtx, "node", harness)
		cmd.Env = append(os.Environ(), "APGIC_BOOKING_REPORT_ORIGIN="+server.URL, "APGIC_BOOKING_REPORT_FIXTURE="+string(fixture))
		output, e := cmd.CombinedOutput()
		if e != nil {
			t.Fatalf("technical report browser %v %s", e, output)
		}
		t.Logf("%s", output)
	} else {
		request("POST", "/v1/booking-service-reports", body, cookie, client, 200)
		request("POST", specialistPost, body, sellerCookie, seller, 200)
	}
	first := read(true, 1).Reports[0]
	sellerFirst := readSeller(true, 1).Reports[0]
	if first.ID == sellerFirst.ID || sellerFirst.Kind != "TECHNICAL_FAILURE" || sellerFirst.State != "RECEIVED" {
		t.Fatal("role receipt leaked or incorrect")
	}
	request("POST", specialistPost, body, sellerCookie, seller, 200)
	if readSeller(true, 1).Reports[0].ID != sellerFirst.ID {
		t.Fatal("seller replay changed receipt")
	}
	if _, e := store.db.ExecContext(ctx, "INSERT INTO booking_service_reports(id,booking_id,kind,reporter_role) VALUES($1,$2,'SAFETY_REPORT','SPECIALIST')", id(), bookingID); e == nil {
		t.Fatal("direct specialist safety report allowed")
	}

	request("POST", "/v1/booking-service-reports", body, cookie, client, 200)
	if first.Kind != "TECHNICAL_FAILURE" || first.State != "RECEIVED" || first.ID != read(true, 1).Reports[0].ID {
		t.Fatal("incorrect receipt")
	}
	var count int
	if e := store.db.QueryRowContext(ctx, "SELECT count(*) FROM booking_service_reports WHERE booking_id=$1", bookingID).Scan(&count); e != nil || count != 2 {
		t.Fatalf("incorrect count %d %v", count, e)
	}
	admin := createDeletionOwner(t, store)
	if e := store.SetPlatformAdminGrant(ctx, admin, "ci-operator", "synthetic technical review", false); e != nil {
		t.Fatal(e)
	}
	encoded, e := store.ProvisionSpecialistModerator(ctx, admin, "ci-operator", "synthetic technical review", adminKey)
	if e != nil {
		t.Fatal(e)
	}
	secret, e := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(encoded)
	if e != nil {
		t.Fatal(e)
	}
	now := time.Now().UTC()
	if e = store.ReviewBookingServiceReport(ctx, seller, first.ID, "CONFIRMED", "isolated technical finding", financeMFACode(secret, now.Unix()/30), adminKey, now); e == nil {
		t.Fatal("participant reviewed own report")
	}
	if e = store.ReviewBookingServiceReport(ctx, admin, first.ID, "CONFIRMED", "isolated technical finding", financeMFACode(secret, now.Unix()/30), adminKey, now); e != nil {
		t.Fatal(e)
	}
	approved := read(true, 1).Reports[0]
	if approved.ID != first.ID || approved.State != "CONFIRMED" || approved.DecidedAt == nil {
		t.Fatal("technical review not canonical")
	}
	if readSeller(true, 1).Reports[0].State != "RECEIVED" {
		t.Fatal("client review changed specialist receipt")
	}
	if financial() != beforeFinancial {
		t.Fatal("support report/review mutated financial owner")
	}
	snapshot, e := store.PlatformAdminOperations(ctx, admin, "")
	if e != nil {
		t.Fatal(e)
	}
	var ops struct {
		Counts map[string]int `json:"counts"`
		Queue  []struct {
			ID   string `json:"id"`
			Role string `json:"reporter_role"`
		} `json:"booking_report_queue"`
	}
	if json.Unmarshal(snapshot, &ops) != nil || ops.Counts["booking_technical_reports"] != 2 || ops.Counts["booking_confirmed_safety_incidents"] != 0 || ops.Counts["booking_complaints"] != 0 {
		t.Fatal("technical report misclassified")
	}
	foundSeller := false
	for _, queued := range ops.Queue {
		if queued.ID == sellerFirst.ID && queued.Role == "SPECIALIST" {
			foundSeller = true
		}
	}
	if !foundSeller {
		t.Fatal("specialist report not in canonical admin queue")
	}
	// Actual distinct TOTP time step; do not bypass the existing anti-replay owner.
	if delay := time.Until(time.Unix((now.Unix()/30+1)*30, 0).Add(time.Second)); delay > 0 {
		time.Sleep(delay)
	}
	next := time.Now().UTC()
	if e = store.ReviewBookingServiceReport(ctx, admin, sellerFirst.ID, "NOT_CONFIRMED", "isolated independent finding", financeMFACode(secret, next.Unix()/30), adminKey, next); e != nil {
		t.Fatal(e)
	}
	if readSeller(true, 1).Reports[0].State != "NOT_CONFIRMED" || read(true, 1).Reports[0].State != "CONFIRMED" {
		t.Fatal("independent outcomes leaked")
	}
	if binary := os.Getenv("APGIC_BOOKING_REPORT_BRIDGE_BINARY"); binary != "" {
		fixture, _ := json.Marshal(map[string]string{"DSN": os.Getenv("APGIC_TECHNICAL_REPORT_TEST_DATABASE_URL"), "Key": base64.StdEncoding.EncodeToString(key), "Booking": bookingID, "Client": client, "ClientCookie": cookie.Value, "Seller": seller, "SellerCookie": sellerCookie.Value, "ClientReceipt": first.ID, "SellerReceipt": sellerFirst.ID})
		check := execCommand.Command(binary, "-test.run", "^TestBookingReportRollbackBridgePostgres$", "-test.v", "-test.count=1", "-test.timeout=30s")
		check.Env = append(os.Environ(), "APGIC_REPORT_BRIDGE_FIXTURE="+string(fixture))
		output, e := check.CombinedOutput()
		if e != nil {
			t.Fatalf("exact rollback bridge failed: %v %s", e, output)
		}
		t.Logf("%s", output)
		read(true, 2)
		readSeller(true, 1)
		if financial() != beforeFinancial {
			t.Fatal("rollback bridge changed financial owner")
		}
	}
	if _, e := store.db.ExecContext(ctx, "INSERT INTO platform_account_restrictions(identity_id,restricted_by) VALUES($1,$2)", client, seller); e != nil {
		t.Fatal(e)
	}
	request("GET", path, "", cookie, client, 403)
	request("POST", "/v1/booking-service-reports", body, cookie, client, 403)
	readSeller(true, 1)
	if _, e := store.db.ExecContext(ctx, "INSERT INTO platform_account_restrictions(identity_id,restricted_by) VALUES($1,$2)", seller, admin); e != nil {
		t.Fatal(e)
	}
	request("GET", specialistPath, "", sellerCookie, seller, 403)
	request("POST", specialistPost, body, sellerCookie, seller, 403)
	t.Log("TECHNICAL_REPORT_SIGNED_CANONICAL_LIFECYCLE_OK")
}
