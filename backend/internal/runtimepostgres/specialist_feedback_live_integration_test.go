package runtimepostgres

import (
	"context"
	"crypto/ed25519"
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

// Existing live slot, signed synthetic bank capture and signed synthetic
// provider events, at actual wall clock start/end. No network media nor
// banking operation; no bypass of the future slot/rating guards.
func proveLiveFeedbackAfterSlot(t *testing.T, store *Checker, service *demand.Service, bookingID, client, seller, foreign string, cookie, foreignCookie *http.Cookie, key []byte, start, end time.Time) {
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
	if _, e := store.db.ExecContext(ctx, "INSERT INTO connector_instances(id,capability_class,provider_kind,status,config_ref) VALUES($1,'COMMUNICATION_PROVIDER','ci-feedback','ACTIVE',$2)", provider, "secret://isolated-ci/"+provider); e != nil {
		t.Fatal(e)
	}
	pub, priv, e := ed25519.GenerateKey(nil)
	if e != nil {
		t.Fatal(e)
	}
	api := httpapi.New(httpapi.Options{Demand: service, Specialists: store, ClientPersonal: store, ConsultationProvider: store, ConsultationJourney: store, ProviderWebhookKeys: connectorWebhookKeyMap{provider + "/feedback-fixture": pub}, ClientSessionKey: key})
	path := "/v1/client/bookings/" + bookingID + "/specialist-feedback"
	request := func(method, path, body string, actor *http.Cookie, expected string, want int) string {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		if actor != nil {
			req.AddCookie(actor)
		}
		if expected != "" {
			req.Header.Set("X-Feedback-Identity", expected)
		}
		rec := httptest.NewRecorder()
		api.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Fatalf("%s %s: %d want %d %s", method, path, rec.Code, want, rec.Body.String())
		}
		return rec.Body.String()
	}
	read := func(eligible bool, state string, rating int) specialist.FeedbackView {
		t.Helper()
		raw := request("GET", path, "", cookie, client, 200)
		var out specialist.FeedbackView
		if json.Unmarshal([]byte(raw), &out) != nil || out.IdentityID != client || out.BookingID != bookingID || out.Eligible != eligible {
			t.Fatal(raw)
		}
		if strings.Contains(raw, "provider-evidence") || strings.Contains(raw, "reviewer:") || strings.Contains(raw, "match_satisfaction") {
			t.Fatal("private evidence exposed")
		}
		if state == "" {
			if out.Feedback != nil {
				t.Fatal(raw)
			}
		} else if out.Feedback == nil || out.Feedback.State != state || out.Feedback.Rating != rating || out.Feedback.SubmittedAt.IsZero() {
			t.Fatal(raw)
		}
		return out
	}
	read(false, "", 0)
	request("GET", path, "", foreignCookie, foreign, 404)
	request("GET", path, "", foreignCookie, client, 403)
	request("GET", path+"?identity_id="+foreign, "", cookie, client, 400)
	request("GET", path, "", nil, "", 401)
	request("POST", "/v1/specialist-feedback", fmt.Sprintf(`{"booking_id":%q,"rating":4}`, bookingID), cookie, client, 409)
	t.Logf("real live feedback waits until scheduled start %s / end %s; now %s", start.UTC().Format(time.RFC3339), end.UTC().Format(time.RFC3339), time.Now().UTC().Format(time.RFC3339))
	if delay := time.Until(start); delay > 0 {
		time.Sleep(delay)
	}
	postFact := func(seq uint64, kind, role string) {
		t.Helper()
		payload, _ := json.Marshal(ConsultationProviderEvent{BookingID: bookingID, FactType: kind, Role: role, ProviderReference: "fixture-room/" + bookingID, EvidenceRef: "provider-evidence/" + kind + "/" + role})
		raw := connectorWebhookSigningPayload{ConnectorInstanceID: provider, ExternalEventID: id(), StreamID: "consultation/" + bookingID, Sequence: seq, KeyID: "feedback-fixture", OccurredAt: time.Now().UTC().Truncate(time.Microsecond), Payload: payload}
		message, _ := json.Marshal(raw)
		envelope := connector.WebhookEnvelope{ConnectorInstanceID: raw.ConnectorInstanceID, ExternalEventID: raw.ExternalEventID, StreamID: raw.StreamID, Sequence: raw.Sequence, KeyID: raw.KeyID, OccurredAt: raw.OccurredAt, Payload: raw.Payload, Signature: base64.StdEncoding.EncodeToString(ed25519.Sign(priv, message))}
		bytes, _ := json.Marshal(envelope)
		request("POST", "/v1/consultation-provider-webhooks", string(bytes), nil, "", 200)
	}
	postFact(1, "JOINED", "CLIENT")
	postFact(2, "JOINED", "SPECIALIST")
	postFact(3, "STARTED", "SYSTEM")
	read(false, "", 0)
	if delay := time.Until(end.Add(time.Second)); delay > 0 {
		time.Sleep(delay)
	}
	postFact(4, "ENDED", "SYSTEM")
	read(true, "", 0)
	if os.Getenv("APGIC_RUN_VERIFIED_FEEDBACK_BROWSER") == "1" {
		server := httptest.NewServer(api)
		defer server.Close()
		signed := func(c *http.Cookie) string { return c.Name + "=" + c.Value }
		fixture, _ := json.Marshal(map[string]string{"owner": signed(cookie), "foreign": signed(foreignCookie), "ownerID": client, "foreignID": foreign, "bookingID": bookingID})
		harness, e := filepath.Abs("../../../apps/web/e2e/verified-feedback-real.mjs")
		if e != nil {
			t.Fatal(e)
		}
		runCtx, stop := context.WithTimeout(ctx, 2*time.Minute)
		defer stop()
		cmd := execCommand.CommandContext(runCtx, "node", harness)
		cmd.Env = append(os.Environ(), "APGIC_FEEDBACK_TEST_ORIGIN="+server.URL, "APGIC_FEEDBACK_TEST_FIXTURE="+string(fixture))
		output, e := cmd.CombinedOutput()
		if e != nil {
			t.Fatalf("verified feedback browser %v %s", e, output)
		}
		t.Logf("%s", output)
	} else {
		request("POST", "/v1/specialist-feedback", fmt.Sprintf(`{"booking_id":%q,"rating":4}`, bookingID), cookie, client, 201)
	}
	pending := read(false, "PENDING", 4)
	request("POST", "/v1/specialist-feedback", fmt.Sprintf(`{"booking_id":%q,"rating":5}`, bookingID), cookie, client, 409)
	if e := store.ReviewVerifiedFeedback(pending.Feedback.ID, true, "reviewer:isolated-feedback"); e != nil {
		t.Fatal(e)
	}
	approved := read(false, "APPROVED", 4)
	if approved.Feedback.ID != pending.Feedback.ID {
		t.Fatal("moderation rewrote rating id")
	}
	if e := store.ReviewVerifiedFeedback(pending.Feedback.ID, false, "reviewer:isolated-feedback"); e != nil {
		t.Fatal(e)
	}
	read(false, "WITHDRAWN", 4)
	var count int
	if e := store.db.QueryRowContext(ctx, "SELECT count(*) FROM specialist_verified_feedback WHERE booking_id=$1", bookingID).Scan(&count); e != nil || count != 1 {
		t.Fatalf("feedback mutation count=%d %v", count, e)
	}
	if _, e := store.db.ExecContext(ctx, "INSERT INTO platform_account_restrictions(identity_id,restricted_by) VALUES($1,$2)", client, seller); e != nil {
		t.Fatal(e)
	}
	if _, e := store.ReadVerifiedFeedback(ctx, client, bookingID); e != specialist.ErrFeedbackNotFound {
		t.Fatalf("restricted actor read %v", e)
	}
}
