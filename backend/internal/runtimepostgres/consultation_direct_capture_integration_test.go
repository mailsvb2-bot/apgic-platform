package runtimepostgres

import (
	"context"
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/connector"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/httpapi"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/persistentid"
)

// Resume only an explicitly identified, isolated synthetic live capture whose
// original signed bank evidence was already verified by the fixture.
func TestRecheckIsolatedDirectCaptureMedia(t *testing.T) {
	dsn, booking := os.Getenv("APGIC_DIRECT_CAPTURE_MEDIA_REUSE_DATABASE_URL"), os.Getenv("APGIC_DIRECT_CAPTURE_MEDIA_REUSE_BOOKING")
	if dsn == "" || booking == "" {
		t.Skip("requires exact isolated synthetic capture")
	}
	ctx := context.Background()
	store, e := Open(ctx, dsn)
	if e != nil {
		t.Fatal(e)
	}
	defer store.Close()
	var client string
	if e = store.db.QueryRowContext(ctx, "SELECT b.client_identity_id::text FROM bookings b JOIN booking_slots s ON s.id=b.slot_id WHERE b.id=$1 AND s.tenant_scope='specialist/live' AND now() BETWEEN b.starts_at-interval '15 minutes' AND b.ends_at", booking).Scan(&client); e != nil {
		t.Fatal(e)
	}
	proveDirectCaptureMedia(t, store, booking, client)
}

func proveDirectCaptureMedia(t *testing.T, store *Checker, bookingID, client string) {
	t.Helper()
	ctx := context.Background()
	id := func() string {
		v, e := persistentid.New()
		if e != nil {
			t.Fatal(e)
		}
		return v
	}
	tx, e := store.db.BeginTx(ctx, nil)
	if e != nil {
		t.Fatal(e)
	}
	e = requireCapturedConsultationEntitlement(ctx, tx, bookingID)
	tx.Rollback()
	if e != nil {
		t.Fatalf("actual signed direct capture denied: %v", e)
	}
	provider := id()
	if _, e = store.db.ExecContext(ctx, "INSERT INTO connector_instances(id,capability_class,provider_kind,status,config_ref) VALUES($1,'COMMUNICATION_PROVIDER','ci-direct-capture','ACTIVE',$2)", provider, "secret://isolated-ci/"+provider); e != nil {
		t.Fatal(e)
	}
	pub, priv, e := ed25519.GenerateKey(nil)
	if e != nil {
		t.Fatal(e)
	}
	keys := connectorWebhookKeyMap{provider + "/direct-capture": pub}
	sessionKey := []byte(strings.Repeat("x", 48))
	api := httpapi.New(httpapi.Options{ConsultationProvider: store, ProviderWebhookKeys: keys, ClientSessionKey: sessionKey})
	post := func(seq uint64, kind, role string) {
		t.Helper()
		payload, _ := json.Marshal(ConsultationProviderEvent{BookingID: bookingID, FactType: kind, Role: role, ProviderReference: "fixture-room/" + bookingID, EvidenceRef: "fixture-evidence/" + kind + "/" + role})
		raw := connectorWebhookSigningPayload{ConnectorInstanceID: provider, ExternalEventID: id(), StreamID: "consultation/" + bookingID, Sequence: seq, KeyID: "direct-capture", OccurredAt: time.Now().UTC().Truncate(time.Microsecond), Payload: payload}
		message, _ := json.Marshal(raw)
		envelope := connector.WebhookEnvelope{ConnectorInstanceID: raw.ConnectorInstanceID, ExternalEventID: raw.ExternalEventID, StreamID: raw.StreamID, Sequence: seq, KeyID: raw.KeyID, OccurredAt: raw.OccurredAt, Payload: payload, Signature: base64.StdEncoding.EncodeToString(ed25519.Sign(priv, message))}
		bytes, _ := json.Marshal(envelope)
		w := httptest.NewRecorder()
		api.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/v1/consultation-provider-webhooks", strings.NewReader(string(bytes))))
		if w.Code != 200 {
			_, err := store.ApplyConsultationProviderWebhook(ctx, envelope, keys)
			t.Fatalf("signed provider %s %d: %s (%v)", kind, w.Code, w.Body.String(), err)
		}
	}
	post(1, "JOINED", "CLIENT")
	post(2, "JOINED", "SPECIALIST")
	post(3, "STARTED", "SYSTEM")
	result, e := store.ReadConsultationResult(ctx, bookingID, client)
	if e != nil || result == nil || result.State != "IN_PROGRESS" || result.ProviderInstanceID != provider {
		t.Fatalf("canonical signed lifecycle result: %+v %v", result, e)
	}
	if result, e = store.ReadConsultationResult(ctx, bookingID, id()); e != nil || result != nil {
		t.Fatalf("foreign read leaked %+v %v", result, e)
	}
	read := func(actor string, want int) connector.ConsultationResult {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/v1/consultations/"+bookingID+"/result", nil)
		if actor != "" {
			data := "v2." + base64.RawURLEncoding.EncodeToString([]byte(actor+"|"+id()+"|"+strconv.FormatInt(time.Now().Add(time.Hour).Unix(), 10)))
			mac := hmac.New(sha256.New, sessionKey)
			mac.Write([]byte(data))
			req.AddCookie(&http.Cookie{Name: "__Host-apgic_session", Value: data + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))})
		}
		rec := httptest.NewRecorder()
		api.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Fatalf("signed result %d want %d %s", rec.Code, want, rec.Body.String())
		}
		var view connector.ConsultationResult
		if want == 200 && json.Unmarshal(rec.Body.Bytes(), &view) != nil {
			t.Fatal(rec.Body.String())
		}
		return view
	}
	if view := read(client, 200); view.BookingID != bookingID || view.State != "IN_PROGRESS" || view.ProviderInstanceID != provider {
		t.Fatal("signed result mismatch")
	}
	read(id(), 404)
	read("", 401)
	var count int
	if e = store.db.QueryRowContext(ctx, "SELECT count(*) FROM consultation_lifecycle_facts f JOIN consultation_sessions s ON s.id=f.session_id WHERE s.booking_id=$1", bookingID).Scan(&count); e != nil || count != 3 {
		t.Fatalf("signed facts %d %v", count, e)
	}
	t.Log("DIRECT_CAPTURE_SIGNED_MEDIA_ADMISSION_OK")
}
