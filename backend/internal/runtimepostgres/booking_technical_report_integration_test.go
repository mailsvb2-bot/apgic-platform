package runtimepostgres

import (
	"context"
	"crypto/ed25519"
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
		fixture, _ := json.Marshal(map[string]string{"owner": cookie.Name + "=" + cookie.Value, "foreign": foreignCookie.Name + "=" + foreignCookie.Value, "ownerID": client, "booking": bookingID})
		harness, e := filepath.Abs("../../../apps/web/e2e/booking-technical-report-real.mjs")
		if e != nil {
			t.Fatal(e)
		}
		runCtx, stop := context.WithTimeout(ctx, 2*time.Minute)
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
	}
	first := read(true, 1).Reports[0]
	request("POST", "/v1/booking-service-reports", body, cookie, client, 200)
	if first.Kind != "TECHNICAL_FAILURE" || first.State != "RECEIVED" || first.ID != read(true, 1).Reports[0].ID {
		t.Fatal("incorrect receipt")
	}
	var count int
	if e := store.db.QueryRowContext(ctx, "SELECT count(*) FROM booking_service_reports WHERE booking_id=$1", bookingID).Scan(&count); e != nil || count != 1 {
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
	if financial() != beforeFinancial {
		t.Fatal("support report/review mutated financial owner")
	}
	snapshot, e := store.PlatformAdminOperations(ctx, admin, "")
	if e != nil {
		t.Fatal(e)
	}
	var ops struct {
		Counts map[string]int `json:"counts"`
	}
	if json.Unmarshal(snapshot, &ops) != nil || ops.Counts["booking_technical_reports"] != 1 || ops.Counts["booking_confirmed_safety_incidents"] != 0 || ops.Counts["booking_complaints"] != 0 {
		t.Fatal("technical report misclassified")
	}
	if _, e := store.db.ExecContext(ctx, "INSERT INTO platform_account_restrictions(identity_id,restricted_by) VALUES($1,$2)", client, seller); e != nil {
		t.Fatal(e)
	}
	request("GET", path, "", cookie, client, 403)
	request("POST", "/v1/booking-service-reports", body, cookie, client, 403)
	t.Log("TECHNICAL_REPORT_SIGNED_CANONICAL_LIFECYCLE_OK")
}
