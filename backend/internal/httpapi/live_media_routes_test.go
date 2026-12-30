package httpapi

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/liveevents"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/liveevents/ucr"
)

type r9MediaDBStub struct {
	LiveEventStore
	event     liveevents.Event
	room      liveevents.MediaRoom
	actor     string
	bound     bool
	banned    bool
	saved     bool
	savedFact liveevents.MediaParticipantFact
}

func (s *r9MediaDBStub) LiveMediaSetupEvent(_ context.Context, actor, eventID string) (liveevents.Event, error) {
	if actor != s.actor || eventID != s.event.ID {
		return liveevents.Event{}, liveevents.ErrForbidden
	}
	return s.event, nil
}
func (s *r9MediaDBStub) LiveEvent(_ context.Context, eventID, actor string) (liveevents.Event, error) {
	if eventID != s.event.ID {
		return liveevents.Event{}, liveevents.ErrNotFound
	}
	return s.event, nil
}
func (s *r9MediaDBStub) BindLiveMedia(_ context.Context, actor, eventID string, room liveevents.MediaRoom) (liveevents.MediaRoom, error) {
	if actor != s.actor || eventID != s.event.ID {
		return liveevents.MediaRoom{}, liveevents.ErrForbidden
	}
	s.room = room
	s.bound = true
	return room, nil
}
func (s *r9MediaDBStub) LiveMediaForOwner(_ context.Context, actor, eventID string) (liveevents.MediaRoom, error) {
	if actor != s.actor || eventID != s.event.ID {
		return liveevents.MediaRoom{}, liveevents.ErrForbidden
	}
	if !s.bound {
		return liveevents.MediaRoom{}, liveevents.ErrUnavailable
	}
	return s.room, nil
}
func (s *r9MediaDBStub) LiveMediaForJoin(_ context.Context, actor, eventID string, now time.Time) (liveevents.MediaRoom, string, error) {
	if eventID != s.event.ID || !s.bound || s.banned {
		return liveevents.MediaRoom{}, "", liveevents.ErrForbidden
	}
	if actor == s.actor {
		return s.room, "host", nil
	}
	if actor != "11111111-1111-4111-8111-111111111111" {
		return liveevents.MediaRoom{}, "", liveevents.ErrForbidden
	}
	return s.room, "attendee", nil
}
func (s *r9MediaDBStub) LiveMediaRegistered(_ context.Context, actor, eventID string) ([]string, error) {
	if actor != s.actor || eventID != s.event.ID {
		return nil, liveevents.ErrForbidden
	}
	return []string{"11111111-1111-4111-8111-111111111111"}, nil
}
func (s *r9MediaDBStub) BanLiveParticipant(_ context.Context, actor, eventID, identity string, now time.Time) error {
	if actor != s.actor || eventID != s.event.ID || identity != "11111111-1111-4111-8111-111111111111" {
		return liveevents.ErrForbidden
	}
	s.banned = true
	return nil
}
func (s *r9MediaDBStub) SaveLiveAttendance(_ context.Context, room liveevents.MediaRoom, identity string, fact liveevents.MediaParticipantFact, at time.Time) error {
	if !fact.Joined {
		return liveevents.ErrInvalid
	}
	s.saved = true
	s.savedFact = fact
	return nil
}
func (s *r9MediaDBStub) ChangeLiveEvent(_ context.Context, actor, eventID string, target liveevents.State, now time.Time) (liveevents.Event, error) {
	if actor != s.actor {
		return liveevents.Event{}, liveevents.ErrForbidden
	}
	s.event.State = target
	s.room.State = target
	return s.event, nil
}

type r9MediaProviderStub struct {
	joinHook        func()
	enrolled        int
	prepared        int
	joins           int
	transitions     int
	moderated       int
	attendanceCalls int
}

func (m *r9MediaProviderStub) Prepare(_ context.Context, event liveevents.Event) (liveevents.MediaRoom, error) {
	m.prepared++
	return liveevents.MediaRoom{EventID: event.ID, OrganizationID: event.OrganizationID, ProviderInstanceID: "connector",
		ConferenceID: "UCR-real-room-from-provider", IntegrationID: "ucr-integration",
		ProviderReadyAt: time.Now().UTC(), StartsAt: event.StartsAt, EndsAt: event.EndsAt, Capacity: event.Capacity,
		Format: event.Format, State: event.State}, nil
}
func (m *r9MediaProviderStub) Change(_ context.Context, room liveevents.MediaRoom, to liveevents.State) error {
	m.transitions++
	return nil
}
func (m *r9MediaProviderStub) Enroll(_ context.Context, room liveevents.MediaRoom, identity, role string) error {
	if identity == "" || role != "attendee" {
		return liveevents.ErrForbidden
	}
	m.enrolled++
	return nil
}
func (m *r9MediaProviderStub) Join(_ context.Context, room liveevents.MediaRoom, identity, role string) (liveevents.MediaGrant, error) {
	m.joins++
	if m.joinHook != nil {
		m.joinHook()
	}
	return liveevents.MediaGrant{JoinURL: "https://join.example/room#ucr_join=provider-token", ExpiresAt: time.Now().Add(time.Minute)}, nil
}
func (m *r9MediaProviderStub) Moderate(_ context.Context, room liveevents.MediaRoom, identity, action string) error {
	m.moderated++
	return nil
}
func (m *r9MediaProviderStub) Attendance(_ context.Context, room liveevents.MediaRoom, identity string) (liveevents.MediaParticipantFact, error) {
	m.attendanceCalls++
	return liveevents.MediaParticipantFact{
		Joined: true, MediaReady: true, JoinCount: 1, MediaReadyCount: 1, ConnectedSeconds: 55,
		FirstJoinedAt: time.Now().Add(-time.Minute), FirstMediaReadyAt: time.Now().Add(-time.Second),
	}, nil
}
func TestR9MediaJourneyBoundaryAndNoUnauthorizedJoin(t *testing.T) {
	owner := "22222222-2222-4222-8222-222222222222"
	participant := "11111111-1111-4111-8111-111111111111"
	eventID := "33333333-3333-4333-8333-333333333333"
	db := &r9MediaDBStub{actor: owner, event: liveevents.Event{
		ID: eventID, OrganizationID: "44444444-4444-4444-8444-444444444444", State: liveevents.Draft,
		StartsAt: time.Now().Add(time.Hour), EndsAt: time.Now().Add(2 * time.Hour), Capacity: 6, Format: liveevents.Group}}
	media := &r9MediaProviderStub{}
	h := New(Options{LiveEventsEnabled: true, LiveEvents: db, LiveMedia: media,
		ClientSessionKey: []byte(strings.Repeat("s", 40))})
	post := func(actor, path, body string) (int, string) {
		req := httptest.NewRequest("POST", path, strings.NewReader(body))
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		if actor != "" {
			req.AddCookie(issueLiveCookie(t, actor))
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		return w.Code, w.Body.String()
	}
	path := "/v1/live-events/" + eventID
	if code, _ := post("", path+"/prepare-media", ""); code != 401 || media.prepared != 0 {
		t.Fatal("anonymous created media")
	}
	if code, _ := post(participant, path+"/prepare-media", ""); code != 403 || media.prepared != 0 {
		t.Fatal("foreign user created media")
	}
	if code, b := post(owner, path+"/prepare-media", ""); code != 200 || !db.bound {
		t.Fatalf("prepare: %d %s", code, b)
	}
	if code, b := post(owner, path+"/publish", ""); code != 200 || media.transitions != 1 {
		t.Fatalf("publish: %d %s", code, b)
	}
	if code, b := post("", path+"/join", ""); code != 401 || media.joins != 0 {
		t.Fatalf("anonymous joined: %d %s", code, b)
	}
	if code, b := post("55555555-5555-4555-8555-555555555555", path+"/join", ""); code != 403 || media.joins != 0 {
		t.Fatalf("foreigner joined: %d %s", code, b)
	}
	if code, b := post(participant, path+"/join", ""); code != 200 || !strings.Contains(b, "ucr_join=") || media.joins != 1 || media.enrolled != 0 {
		t.Fatalf("joined: %d %s", code, b)
	}
	if code, b := post(owner, path+"/join", ""); code != 200 || media.joins != 2 || media.enrolled != 1 {
		t.Fatalf("host/registered attendee not reconciled to same UCR call: %d %s", code, b)
	}
	if code, b := post(owner, path+"/attendance/sync", ""); code != 200 || !db.saved || media.attendanceCalls != 1 {
		t.Fatalf("attendance: %d %s", code, b)
	}
	if code, b := post(participant, path+"/moderate", `{"identity_id":"11111111-1111-4111-8111-111111111111","action":"remove"}`); code != 403 || media.moderated != 0 {
		t.Fatalf("user moderated: %d %s", code, b)
	}
	if code, b := post(owner, path+"/moderate", `{"identity_id":"11111111-1111-4111-8111-111111111111","action":"remove"}`); code != 200 || !db.banned || media.moderated != 1 {
		t.Fatalf("owner moderation: %d %s", code, b)
	}
	if code, _ := post(participant, path+"/join", ""); code != 403 || media.joins != 2 {
		t.Fatal("removed user rejoined")
	}
}
func TestR9MediaRoutesNeverClaimJoinWithoutProvider(t *testing.T) {
	owner := "22222222-2222-4222-8222-222222222222"
	eventID := "33333333-3333-4333-8333-333333333333"
	db := &r9MediaDBStub{actor: owner}
	h := New(Options{LiveEventsEnabled: true, LiveEvents: db, ClientSessionKey: []byte(strings.Repeat("s", 40))})
	req := httptest.NewRequest("POST", "/v1/live-events/"+eventID+"/join", nil)
	req.AddCookie(issueLiveCookie(t, owner))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable || strings.Contains(rec.Body.String(), "join_url") {
		t.Fatalf("provider missing: %d %s", rec.Code, rec.Body.String())
	}
}

func TestR9JoinGrantNeverReturnedAfterConcurrentRevocation(t *testing.T) {
	owner := "22222222-2222-4222-8222-222222222222"
	attendee := "11111111-1111-4111-8111-111111111111"
	eventID := "33333333-3333-4333-8333-333333333333"
	db := &r9MediaDBStub{
		actor: owner, bound: true,
		event: liveevents.Event{ID: eventID, State: liveevents.Published,
			StartsAt: time.Now().Add(time.Minute), EndsAt: time.Now().Add(2 * time.Hour)},
		room: liveevents.MediaRoom{EventID: eventID, ConferenceID: "ucr-room",
			ProviderInstanceID: "provider", IntegrationID: "ucr-integration"},
	}
	provider := &r9MediaProviderStub{joinHook: func() { db.banned = true }}
	server := New(Options{LiveEventsEnabled: true, LiveEvents: db, LiveMedia: provider,
		ClientSessionKey: []byte(strings.Repeat("s", 40))})
	req := httptest.NewRequest(http.MethodPost, "/v1/live-events/"+eventID+"/join", nil)
	req.AddCookie(issueLiveCookie(t, attendee))
	rec := httptest.NewRecorder()
	server.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden || strings.Contains(rec.Body.String(), "join_url") ||
		provider.joins != 1 {
		t.Fatalf("concurrent ban leaked UCR grant status=%d provider=%d body=%s",
			rec.Code, provider.joins, rec.Body.String())
	}
}

func TestPaidLiveDraftDoesNotInvokeRemoteMedia(t *testing.T) {
	actor := "11111111-1111-4111-8111-111111111111"
	now := time.Now().UTC()
	stub := &r9MediaDBStub{actor: actor, event: liveevents.Event{ID: "paid", State: liveevents.Draft, PriceMinor: 100, StartsAt: now.Add(time.Hour), EndsAt: now.Add(2 * time.Hour)}}
	media := &r9MediaProviderStub{}
	handler := New(Options{LiveEventsEnabled: true, LiveEvents: stub, LiveMedia: media, ClientSessionKey: []byte(strings.Repeat("s", 40))})
	for _, path := range []string{"/v1/live-events/paid/prepare-media", "/v1/live-events/paid/publish"} {
		req := httptest.NewRequest("POST", path, nil)
		req.AddCookie(issueLiveCookie(t, actor))
		resp := httptest.NewRecorder()
		handler.ServeHTTP(resp, req)
		if resp.Code != 503 || !strings.Contains(resp.Body.String(), "LIVE_PAYMENT_NOT_CONFIGURED") {
			t.Fatalf("paid remote boundary %s %d %s", path, resp.Code, resp.Body.String())
		}
	}
	if media.prepared != 0 || media.transitions != 0 || stub.bound || stub.event.State != liveevents.Draft {
		t.Fatal("blocked paid draft triggered remote media or changed state")
	}
}

func TestR9OwnerAttendanceSyncUsesExactUCRParticipantEvidence(t *testing.T) {
	owner := "22222222-2222-4222-8222-222222222222"
	participant := "11111111-1111-4111-8111-111111111111"
	eventID := "33333333-3333-4333-8333-333333333333"
	now := time.Now().UTC()
	room := liveevents.MediaRoom{EventID: eventID, OrganizationID: "44444444-4444-8444-8444-444444444444", ProviderInstanceID: "connector",
		ConferenceID: "ucr-room-accepted", IntegrationID: "ucr-integration", State: liveevents.Live}
	db := &r9MediaDBStub{actor: owner, event: liveevents.Event{ID: eventID, OrganizationID: room.OrganizationID, State: liveevents.Live}, room: room, bound: true}
	var calls atomic.Int32
	var exact atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Method != "POST" || r.URL.Path != "/v1/attendance" {
			t.Errorf("unexpected provider call %s", r.URL.Path)
			w.WriteHeader(404)
			return
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body["conference_id"] != room.ConferenceID || body["external_user_id_b64"] != base64.StdEncoding.EncodeToString([]byte(participant)) {
			t.Errorf("wrong scope/participant binding")
			w.WriteHeader(400)
			return
		}
		id := "other-identity"
		if exact.Load() {
			id = participant
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"attendance": map[string]any{
			"external_user_id_b64": base64.StdEncoding.EncodeToString([]byte(id)),
			"join_count":           1, "reconnect_count": 1, "media_ready_count": 2, "total_connected_seconds": 10,
			"current_connected_seconds": 10, "first_join_at_unix_ms": now.Add(-15 * time.Second).UnixMilli(),
			"first_media_ready_at_unix_ms": now.Add(-14 * time.Second).UnixMilli(), "last_leave_at_unix_ms": nil, "connected": true,
		}})
	}))
	defer server.Close()
	media, err := ucr.NewClient(server.URL, "synthetic-machine", "ucr-integration", "connector", "https://join.example", server.Client(), func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	handler := New(Options{LiveEventsEnabled: true, LiveEvents: db, LiveMedia: media, ClientSessionKey: []byte(strings.Repeat("s", 40))})
	post := func(actor string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/v1/live-events/"+eventID+"/attendance/sync", nil)
		if actor != "" {
			req.AddCookie(issueLiveCookie(t, actor))
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		return w
	}
	if w := post(participant); w.Code != 403 || calls.Load() != 0 || db.saved {
		t.Fatal("non-owner could sync attendance")
	}
	if w := post(owner); w.Code < 400 || db.saved || calls.Load() != 1 {
		t.Fatalf("foreign provider response was accepted: %d %s", w.Code, w.Body.String())
	}
	exact.Store(true)
	if w := post(owner); w.Code != 200 || !db.saved || calls.Load() != 2 || db.savedFact.JoinCount != 1 || db.savedFact.ReconnectCount != 1 || db.savedFact.MediaReadyCount != 2 {
		t.Fatalf("valid exact transport evidence was not persisted: %d %s %+v", w.Code, w.Body.String(), db.savedFact)
	}
}
