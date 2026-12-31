package httpapi

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/connector"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/liveevents"
)

type liveEventStub struct {
	LiveEventStore // non-invoked methods deliberately panic on unexpected route
	actor          string
	registerCount  int
	webhookApplied int
}

func (s *liveEventStub) ApplyLiveProviderWebhook(_ context.Context, _ connector.WebhookEnvelope, _ connector.WebhookPublicKeyResolver) (connector.DeliveryDecision, error) {
	s.webhookApplied++
	return connector.DeliveryApply, nil
}

func (s *liveEventStub) RegisterLiveEvent(_ context.Context, actor, id string, at time.Time) (liveevents.Registration, error) {
	s.actor = actor
	s.registerCount++
	return liveevents.Registration{ID: "reg-test", EventID: id, IdentityID: actor, State: "REGISTERED", RegisteredAt: at}, nil
}
func (s *liveEventStub) LiveEventAccess(_ context.Context, actor, id string, at time.Time) (liveevents.Access, error) {
	s.actor = actor
	return liveevents.Access{Allowed: true, ProviderReady: true, ReasonCode: "LIVE_JOIN_ELIGIBLE"}, nil
}
func (s *liveEventStub) CreateLiveEvent(_ context.Context, actor, org, idem string, in liveevents.DraftInput, now time.Time) (liveevents.Event, error) {
	s.actor = actor
	return liveevents.Event{ID: "created", OrganizationID: org, Title: in.Title, State: liveevents.Draft}, nil
}
func issueLiveCookie(t *testing.T, id string) *http.Cookie {
	t.Helper()
	session, err := newClientSessionManager([]byte(strings.Repeat("s", 40)), time.Now)
	if err != nil {
		t.Fatal(err)
	}
	cookie, err := session.issue(id)
	if err != nil {
		t.Fatal(err)
	}
	return cookie
}
func TestLiveEventsOffByDefault(t *testing.T) {
	for _, path := range []string{"/v1/live-events", "/v1/live-events/a/registrations", "/v1/live-provider-webhooks"} {
		request := httptest.NewRequest("GET", path, nil)
		response := httptest.NewRecorder()
		New(Options{}).ServeHTTP(response, request)
		if response.Code != 404 {
			t.Errorf("%s: want 404 got %d", path, response.Code)
		}
	}
}
func TestLiveEventsFailClosedWithoutStorage(t *testing.T) {
	h := New(Options{LiveEventsEnabled: true})
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/v1/live-events", nil))
	if w.Code != 503 || !strings.Contains(w.Body.String(), "LIVE_PROVIDER_UNAVAILABLE") {
		t.Fatalf("status %d %s", w.Code, w.Body.String())
	}
}
func TestLiveRegistrationRequiresSessionAndDoesNotTrustBody(t *testing.T) {
	stub := &liveEventStub{}
	h := New(Options{LiveEventsEnabled: true, LiveEvents: stub, ClientSessionKey: []byte(strings.Repeat("s", 40))})
	absent := httptest.NewRecorder()
	h.ServeHTTP(absent, httptest.NewRequest("GET", "/v1/live-events/a/access", nil))
	if absent.Code != 401 || stub.actor != "" {
		t.Fatalf("unauthorized access %d", absent.Code)
	}
	actor := "11111111-1111-4111-8111-111111111111"
	req := httptest.NewRequest("POST", "/v1/live-events/a/registrations", nil)
	req.AddCookie(issueLiveCookie(t, actor))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != 201 || stub.actor != actor || stub.registerCount != 1 {
		t.Fatalf("registrations %d actor=%q body=%s", w.Code, stub.actor, w.Body.String())
	}
}

type conditionalLiveEventStub struct {
	liveEventStub
	mutations  int
	expectedID string
	expectedAt time.Time
}

func (s *conditionalLiveEventStub) MyLiveRegistration(_ context.Context, _, _ string) (*liveevents.Registration, error) {
	return nil, nil
}
func (s *conditionalLiveEventStub) RegisterLiveEventExpected(_ context.Context, actor, event string, at time.Time, expectedID string, expectedAt time.Time) (liveevents.Registration, error) {
	s.mutations++
	s.expectedID, s.expectedAt = expectedID, expectedAt
	return liveevents.Registration{ID: "reg-test", EventID: event, IdentityID: actor, State: "REGISTERED", RegisteredAt: at}, nil
}
func (s *conditionalLiveEventStub) CancelLiveRegistrationExpected(_ context.Context, actor, event string, _ time.Time, expectedID string, expectedAt time.Time) (liveevents.Registration, error) {
	s.mutations++
	s.expectedID, s.expectedAt = expectedID, expectedAt
	return liveevents.Registration{ID: expectedID, EventID: event, IdentityID: actor, State: "CANCELLED", RegisteredAt: expectedAt}, nil
}

func TestConditionalLiveRegistrationVersionedMutationNeverFallsBack(t *testing.T) {
	const actor = "11111111-1111-4111-8111-111111111111"
	const event = "22222222-2222-4222-8222-222222222222"
	const episode = "33333333-3333-4333-8333-333333333333"
	const stamp = "2030-01-01T10:00:00.123456Z"
	path := "/v1/live-events/" + event
	stub := &conditionalLiveEventStub{}
	h := New(Options{LiveEventsEnabled: true, LiveEvents: stub, ClientSessionKey: []byte(strings.Repeat("s", 40))})
	request := func(method, suffix, expected, incarnation, registeredAt string) *http.Request {
		req := httptest.NewRequest(method, path+suffix, nil)
		req.AddCookie(issueLiveCookie(t, actor))
		if expected != "" {
			req.Header.Set("X-Live-Identity", expected)
		}
		if incarnation != "" {
			req.Header.Set("X-Live-Registration", incarnation)
		}
		if registeredAt != "" {
			req.Header.Set("X-Live-Registered-At", registeredAt)
		}
		return req
	}
	check := func(handler http.Handler, req *http.Request, code int) *httptest.ResponseRecorder {
		t.Helper()
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != code {
			t.Fatalf("%s %s: %d != %d %s", req.Method, req.URL.Path, w.Code, code, w.Body.String())
		}
		return w
	}
	read := check(h, request("GET", "/registration", actor, "", ""), 404)
	if read.Header().Get("X-Live-Registration-Conditional") != "v1" {
		t.Fatal("supported signed absent read must advertise conditional capability")
	}
	// The old node can have the legacy routes but no versioned routes. An
	// upgraded GET followed by a POST to this node cannot mutate anything.
	legacy := http.NewServeMux()
	legacyCalls := 0
	legacy.HandleFunc("POST /v1/live-events/{eventID}/registrations", func(w http.ResponseWriter, _ *http.Request) {
		legacyCalls++
		w.WriteHeader(201)
	})
	legacy.HandleFunc("POST /v1/live-events/{eventID}/unregister", func(w http.ResponseWriter, _ *http.Request) {
		legacyCalls++
		w.WriteHeader(200)
	})
	check(legacy, request("POST", "/registrations/conditional-v1", actor, "ABSENT", ""), 404)
	check(legacy, request("POST", "/unregister/conditional-v1", actor, episode, stamp), 404)
	if legacyCalls != 0 {
		t.Fatal("old node mutated a versioned request")
	}
	for _, suffix := range []string{"/registrations/conditional-v1", "/unregister/conditional-v1"} {
		check(h, request("POST", suffix, "", "", ""), 400)
		check(h, request("POST", suffix, "", episode, stamp), 403)
	}
	if stub.mutations != 0 || stub.registerCount != 0 {
		t.Fatal("unguarded versioned requests reached a mutation owner")
	}
	check(h, request("POST", "/registrations/conditional-v1", actor, "ABSENT", ""), 201)
	if stub.mutations != 1 || stub.expectedID != "ABSENT" || !stub.expectedAt.IsZero() {
		t.Fatal("exact absence was not sent to conditional owner")
	}
	check(h, request("POST", "/unregister/conditional-v1", actor, episode, stamp), 200)
	if stub.mutations != 2 || stub.expectedID != episode || stub.expectedAt.Format(time.RFC3339Nano) != stamp {
		t.Fatal("exact incarnation was not sent to conditional owner")
	}
	// A new router over an unupgraded owner also refuses the new path.
	oldStore := &liveEventStub{}
	oldRouter := New(Options{LiveEventsEnabled: true, LiveEvents: oldStore, ClientSessionKey: []byte(strings.Repeat("s", 40))})
	check(oldRouter, request("POST", "/registrations/conditional-v1", actor, "ABSENT", ""), 503)
	if oldStore.registerCount != 0 {
		t.Fatal("unupgraded owner silently fell back")
	}
	// The existing legacy client route remains operational.
	check(h, request("POST", "/registrations", "", "", ""), 201)
	if stub.registerCount != 1 || stub.mutations != 2 {
		t.Fatal("legacy behavior changed")
	}
}

func TestLiveAccessNeverFabricatesProviderTicket(t *testing.T) {
	stub := &liveEventStub{}
	h := New(Options{LiveEventsEnabled: true, LiveEvents: stub, ClientSessionKey: []byte(strings.Repeat("s", 40))})
	req := httptest.NewRequest("GET", "/v1/live-events/event/access", nil)
	req.AddCookie(issueLiveCookie(t, "11111111-1111-4111-8111-111111111111"))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != 200 || strings.Contains(w.Body.String(), `"allowed":true`) ||
		!strings.Contains(w.Body.String(), "LIVE_PROVIDER_TICKET_NOT_CONFIGURED") {
		t.Fatalf("failed closed media ticket: %d %s", w.Code, w.Body.String())
	}
}
func TestLiveUnsafeOriginAndPaidAttemptsRejected(t *testing.T) {
	stub := &liveEventStub{}
	h := New(Options{LiveEventsEnabled: true, LiveEvents: stub, ClientSessionKey: []byte(strings.Repeat("s", 40))})
	actor := "11111111-1111-4111-8111-111111111111"
	for _, tc := range []struct{ name, origin, payload, reason string }{
		{"cross site", "https://attacker.example", `{"title":"Допустимый вебинар"}`, "LIVE_EVENT_FORBIDDEN"},
		{"untrusted fields", "", "not-json", "LIVE_EVENT_INVALID"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest("POST", "/v1/organizations/org/live-events", strings.NewReader(tc.payload))
			req.AddCookie(issueLiveCookie(t, actor))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Idempotency-Key", "test-idempotency-key-long")
			if tc.origin != "" {
				req.Header.Set("Origin", tc.origin)
			}
			w := httptest.NewRecorder()
			h.ServeHTTP(w, req)
			if !strings.Contains(w.Body.String(), tc.reason) {
				t.Fatalf("status %d %s", w.Code, w.Body.String())
			}
		})
	}
}

type rejectLiveResolver struct{}

func (rejectLiveResolver) ResolveWebhookPublicKey(string, string) (ed25519.PublicKey, bool) {
	return nil, false
}
func TestLiveUnsignedProviderFactsCannotChangeAttendance(t *testing.T) {
	stub := &liveEventStub{}
	h := New(Options{LiveEventsEnabled: true, LiveEvents: stub, ProviderWebhookKeys: rejectLiveResolver{}})
	req := httptest.NewRequest("POST", "/v1/live-provider-webhooks", strings.NewReader(`{"connector_instance_id":"fake","payload":{}}`))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != 401 || !strings.Contains(w.Body.String(), "LIVE_PROVIDER_EVIDENCE_UNVERIFIED") {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
}

var _ connector.WebhookPublicKeyResolver = rejectLiveResolver{}

func (s *liveEventStub) ListOrganizationLiveEvents(_ context.Context, actor, org string) ([]liveevents.Event, error) {
	s.actor = actor
	if org != "00000000-0000-4000-8000-000000000010" {
		return nil, liveevents.ErrForbidden
	}
	return []liveevents.Event{{ID: "owned", OrganizationID: org, Title: "Only owner draft", State: liveevents.Draft}}, nil
}

func TestLiveOrganizationListNeverTrustsCallerSuppliedIdentity(t *testing.T) {
	stub := &liveEventStub{}
	handler := New(Options{LiveEventsEnabled: true, LiveEvents: stub, ClientSessionKey: []byte(strings.Repeat("s", 40))})
	path := "/v1/organizations/00000000-0000-4000-8000-000000000010/live-events"
	anonymous := httptest.NewRecorder()
	handler.ServeHTTP(anonymous, httptest.NewRequest("GET", path, nil))
	if anonymous.Code != 401 || stub.actor != "" {
		t.Fatalf("anonymous owner list %d actor=%q", anonymous.Code, stub.actor)
	}
	identity := "11111111-1111-4111-8111-111111111111"
	request := httptest.NewRequest("GET", path, nil)
	request.AddCookie(issueLiveCookie(t, identity))
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != 200 || stub.actor != identity || !strings.Contains(response.Body.String(), "Only owner draft") {
		t.Fatalf("owner list %d actor=%q body=%s", response.Code, stub.actor, response.Body.String())
	}
	foreign := httptest.NewRequest("GET", "/v1/organizations/00000000-0000-4000-8000-000000000020/live-events", nil)
	foreign.AddCookie(issueLiveCookie(t, identity))
	denied := httptest.NewRecorder()
	handler.ServeHTTP(denied, foreign)
	if denied.Code != 403 {
		t.Fatalf("foreign tenant list %d body=%s", denied.Code, denied.Body.String())
	}
}

func (s *liveEventStub) ReadLiveEventAttendance(_ context.Context, actor, org, event string) (liveevents.AttendanceSummary, error) {
	s.actor = actor
	if org != "00000000-0000-4000-8000-000000000010" {
		return liveevents.AttendanceSummary{}, liveevents.ErrForbidden
	}
	return liveevents.AttendanceSummary{EventID: event, Registered: 2, RegistrationHistoryCount: 3, JoinedParticipants: 1, ProviderJoinFacts: 1, MediaReadyObservations: 1, VerifiedEvidence: true}, nil
}

func TestLiveAttendanceAggregateOwnerBoundary(t *testing.T) {
	stub := &liveEventStub{}
	handler := New(Options{LiveEventsEnabled: true, LiveEvents: stub, ClientSessionKey: []byte(strings.Repeat("s", 40))})
	identity := "11111111-1111-4111-8111-111111111111"
	path := "/v1/organizations/00000000-0000-4000-8000-000000000010/live-events/test/attendance"
	req := httptest.NewRequest("GET", path, nil)
	req.AddCookie(issueLiveCookie(t, identity))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "\"joined_participants\":1") || !strings.Contains(rec.Body.String(), "\"registration_history_count\":3") || stub.actor != identity {
		t.Fatalf("attendance scope status=%d actor=%s body=%s", rec.Code, stub.actor, rec.Body.String())
	}
	unauthorized := httptest.NewRecorder()
	handler.ServeHTTP(unauthorized, httptest.NewRequest("GET", path, nil))
	if unauthorized.Code != 401 {
		t.Fatalf("anonymous attendance status=%d body=%s", unauthorized.Code, unauthorized.Body.String())
	}
	foreign := httptest.NewRequest("GET", "/v1/organizations/00000000-0000-4000-8000-000000000020/live-events/test/attendance", nil)
	foreign.AddCookie(issueLiveCookie(t, identity))
	denied := httptest.NewRecorder()
	handler.ServeHTTP(denied, foreign)
	if denied.Code != 403 {
		t.Fatalf("foreign attendance status=%d body=%s", denied.Code, denied.Body.String())
	}
}

func TestLiveProviderRejectsAdditionalSignedJsonWithoutApplying(t *testing.T) {
	public, private, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	stub := &liveEventStub{}
	keys := providerWebhookKeyMap{"live-provider/key-1": public}
	handler := New(Options{LiveEventsEnabled: true, LiveEvents: stub, ProviderWebhookKeys: keys})
	event := signProviderWebhook(t, connector.WebhookEnvelope{
		ConnectorInstanceID: "live-provider",
		ExternalEventID:     "live-event-1",
		StreamID:            "live-events/event-1",
		Sequence:            1,
		KeyID:               "key-1",
		OccurredAt:          time.Now().UTC(),
		Payload:             json.RawMessage(`{"event_id":"event-1"}`),
	}, private)
	encoded, err := json.Marshal(event)
	if err != nil {
		t.Fatal(err)
	}
	for _, suffix := range []string{string(encoded), " trailing"} {
		resp := httptest.NewRecorder()
		handler.ServeHTTP(resp, httptest.NewRequest("POST", "/v1/live-provider-webhooks",
			strings.NewReader(string(encoded)+" "+suffix)))
		if resp.Code != http.StatusUnauthorized ||
			!strings.Contains(resp.Body.String(), "LIVE_PROVIDER_EVIDENCE_UNVERIFIED") ||
			stub.webhookApplied != 0 {
			t.Fatalf("live provider accepted extra document: HTTP=%d applied=%d body=%s", resp.Code, stub.webhookApplied, resp.Body.String())
		}
	}
	valid := httptest.NewRecorder()
	handler.ServeHTTP(valid, httptest.NewRequest("POST", "/v1/live-provider-webhooks", strings.NewReader(string(encoded))))
	if valid.Code != http.StatusOK || stub.webhookApplied != 1 {
		t.Fatalf("valid live provider event failed: HTTP=%d applied=%d body=%s", valid.Code, stub.webhookApplied, valid.Body.String())
	}
}

type publicCatalogStub struct {
	liveEventStub
	after string
	calls int
}

func (s *publicCatalogStub) ListLiveEventsPage(_ context.Context, after string, limit int) (liveevents.CatalogPage, error) {
	s.calls++
	s.after = after
	if limit != 100 {
		return liveevents.CatalogPage{}, liveevents.ErrInvalid
	}
	if after == "11111111-1111-4111-8111-111111111111" {
		return liveevents.CatalogPage{}, liveevents.ErrConflict
	}
	return liveevents.CatalogPage{Events: []liveevents.Event{{ID: "22222222-2222-4222-8222-222222222222"}}}, nil
}
func TestPublicCatalogContinuationUsesCanonicalOwner(t *testing.T) {
	stub := &publicCatalogStub{}
	h := New(Options{LiveEventsEnabled: true, LiveEvents: stub})
	for _, tt := range []struct {
		q      string
		status int
		calls  int
	}{
		{"", 200, 1}, {"?after=22222222-2222-4222-8222-222222222222", 200, 2},
		{"?after=11111111-1111-4111-8111-111111111111", 409, 3},
		{"?after=garbage", 400, 3}, {"?after=", 400, 3}, {"?after=22222222-2222-4222-8222-222222222222&after=22222222-2222-4222-8222-222222222222", 400, 3}, {"?offset=100", 400, 3},
	} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", "/v1/live-events"+tt.q, nil))
		if w.Code != tt.status || stub.calls != tt.calls || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("query %q: status=%d calls=%d body=%s", tt.q, w.Code, stub.calls, w.Body.String())
		}
	}
}
