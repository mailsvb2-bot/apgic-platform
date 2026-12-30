package ucr

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/liveevents"
)

func mockEvent(now time.Time) liveevents.Event {
	return liveevents.Event{ID: "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa", OrganizationID: "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb",
		Title: "Занятие в группе", StartsAt: now.Add(time.Hour), EndsAt: now.Add(2 * time.Hour),
		Capacity: 12, Format: liveevents.Group, State: liveevents.Draft, OrganizerIdentityID: "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaab"}
}
func TestUCRRealCapabilityGateAndNoFakeMediaGrant(t *testing.T) {
	now := time.Date(2026, 10, 12, 11, 0, 0, 0, time.UTC)
	hits := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/capabilities" {
			w.Header().Set("Content-Type", "application/json")
			w.Write([]byte(`{"capabilities":{"max_participants":300,"browser_realtime_gateway":true,"production_webrtc":false,"turn":true,"video":true,"horizontal_sfu":true}}`))
			return
		}
		hits++
		w.WriteHeader(500)
	}))
	defer server.Close()
	c, err := NewClient(server.URL, "opaque-machine-token", "integration-id", "provider-id", "https://join.example", server.Client(), func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.Prepare(context.Background(), mockEvent(now))
	if err != liveevents.ErrUnavailable || hits != 0 {
		t.Fatalf("false provider readiness allowed mutation: err=%v hits=%d", err, hits)
	}
}
func TestUCRServerOwnedConferenceJoinAndModeration(t *testing.T) {
	now := time.Date(2026, 10, 12, 11, 0, 0, 0, time.UTC)
	var mu sync.Mutex
	requests := map[string]int{}
	var grantKeys []string
	var conferenceRefs []string
	var externalUsers []string
	ownerReady := false
	attendeeReady := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		requests[r.URL.Path]++
		mu.Unlock()
		if r.Header.Get("Authorization") != "Bearer machine-token" {
			w.WriteHeader(401)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/v1/capabilities" {
			w.Write([]byte(`{"capabilities":{"max_participants":300,"browser_realtime_gateway":true,"production_webrtc":true,"turn":true,"video":true,"webinar":true,"horizontal_sfu":true}}`))
			return
		}
		var request map[string]any
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			w.WriteHeader(400)
			return
		}
		switch r.URL.Path {
		case "/v1/conferences":
			if request["external_conference_id_b64"] == "" {
				w.WriteHeader(400)
				return
			}
			json.NewEncoder(w).Encode(map[string]any{"conference": map[string]any{"conference_id": "ucr-room-101", "lifecycle": "scheduled", "scope": request["scope"], "integration_id": request["integration_id"], "external_conference_id_b64": request["external_conference_id_b64"], "mode": request["mode"], "schedule": request["schedule"]}})
		case "/v1/conferences/runtime":
			mu.Lock()
			ready := ownerReady && attendeeReady
			mu.Unlock()
			json.NewEncoder(w).Encode(map[string]any{"runtime": map[string]any{
				"group_ready": true, "call_ready": ready, "admitted_participant_count": 0}})

		case "/v1/conferences/lifecycle":
			v, _ := request["target"].(string)
			json.NewEncoder(w).Encode(map[string]any{"conference": map[string]any{"lifecycle": v}})
		case "/v1/conferences/entry":
			w.Write([]byte(`{"conference":{"entry_open":true}}`))
		case "/v1/participants":
			role, _ := request["role"].(string)
			if role != "attendee" && role != "owner" {
				w.WriteHeader(403)
				return
			}
			mu.Lock()
			if role == "owner" {
				ownerReady = true
			} else {
				attendeeReady = true
			}
			mu.Unlock()
			json.NewEncoder(w).Encode(map[string]any{"participant": map[string]any{"active": true, "role": role, "external_user_id_b64": request["external_user_id_b64"]}})

		case "/v1/participant-devices":
			json.NewEncoder(w).Encode(map[string]any{"device": map[string]any{"active": true, "external_user_id_b64": request["external_user_id_b64"]}})
		case "/v1/join-grants":
			mu.Lock()
			grantKeys = append(grantKeys, request["idempotency_key"].(string))
			conferenceRefs = append(conferenceRefs, request["conference_id"].(string))
			externalUsers = append(externalUsers, request["external_user_id_b64"].(string))
			mu.Unlock()
			json.NewEncoder(w).Encode(map[string]any{"grant": map[string]any{
				"session_id":         "synthetic-session-" + strings.TrimRight(request["external_user_id_b64"].(string), "="),
				"join_url":           "https://join.example/room#ucr_join=provider-signed-grant",
				"expires_at_unix_ms": now.Add(90 * time.Second).UnixMilli()}})
		case "/v1/participants/update":
			w.Write([]byte(`{"participant":{"audio_muted":true}}`))
		case "/v1/attendance":
			json.NewEncoder(w).Encode(map[string]any{"attendance": map[string]any{
				"external_user_id_b64": request["external_user_id_b64"],
				"join_count":           2, "reconnect_count": 0, "media_ready_count": 1,
				"first_media_ready_at_unix_ms": now.Add(-30 * time.Second).UnixMilli(),
				"total_connected_seconds":      850, "current_connected_seconds": 0,
				"first_join_at_unix_ms": now.Add(-15 * time.Minute).UnixMilli(),
				"last_leave_at_unix_ms": now.UnixMilli(), "connected": false}})
		default:
			w.WriteHeader(404)
		}
	}))
	defer server.Close()
	c, err := NewClient(server.URL, "machine-token", "integration-id", "provider-id", "https://join.example", server.Client(), func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	room, err := c.Prepare(context.Background(), mockEvent(now))
	if err != nil || room.ConferenceID != "ucr-room-101" {
		t.Fatalf("prepare: %+v %v", room, err)
	}
	if err = c.Change(context.Background(), room, liveevents.Published); err != nil {
		t.Fatal(err)
	}
	token, err := c.Join(context.Background(), room, "cccccccc-cccc-4ccc-8ccc-cccccccccccc", "attendee")
	if err != nil || !strings.Contains(token.JoinURL, "#ucr_join=") {
		t.Fatalf("join: %+v %v", token, err)
	}
	second, err := c.Join(context.Background(), room, "dddddddd-dddd-4ddd-8ddd-dddddddddddd", "attendee")
	if err != nil || second.JoinURL == "" {
		t.Fatalf("second attendee was denied a grant from the same UCR room: %v", err)
	}
	if err = c.Moderate(context.Background(), room, "cccccccc-cccc-4ccc-8ccc-cccccccccccc", "mute"); err != nil {
		t.Fatal(err)
	}
	attendance, err := c.Attendance(context.Background(), room, "cccccccc-cccc-4ccc-8ccc-cccccccccccc")
	if err != nil || attendance.JoinCount != 2 || !attendance.MediaReady || attendance.MediaReadyCount != 1 || attendance.ConnectedSeconds != 850 {
		t.Fatalf("attendance: %+v %v", attendance, err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(grantKeys) != 2 || grantKeys[0] == grantKeys[1] ||
		len(conferenceRefs) != 2 || conferenceRefs[0] != room.ConferenceID ||
		conferenceRefs[1] != room.ConferenceID ||
		len(externalUsers) != 2 || externalUsers[0] == externalUsers[1] {
		t.Fatal("two-person UCR grant contract did not preserve one room and distinct participants")
	}
	for _, path := range []string{"/v1/conferences", "/v1/conferences/runtime", "/v1/conferences/lifecycle", "/v1/conferences/entry", "/v1/participants", "/v1/participant-devices", "/v1/join-grants", "/v1/participants/update", "/v1/attendance"} {
		if requests[path] == 0 {
			t.Errorf("UCR boundary missing request %s", path)
		}
	}
}
func TestUCRRejectsUntrustedGrantOrigin(t *testing.T) {
	now := time.Now().UTC()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		var request map[string]any
		if r.Method == "POST" {
			_ = json.NewDecoder(r.Body).Decode(&request)
		}
		switch r.URL.Path {
		case "/v1/capabilities":
			w.Write([]byte(`{"capabilities":{"max_participants":100,"browser_realtime_gateway":true,"production_webrtc":true,"turn":true,"video":true}}`))
		case "/v1/participants":
			json.NewEncoder(w).Encode(map[string]any{"participant": map[string]any{"active": true, "role": "attendee", "external_user_id_b64": request["external_user_id_b64"]}})
		case "/v1/participant-devices":
			json.NewEncoder(w).Encode(map[string]any{"device": map[string]any{"active": true, "external_user_id_b64": request["external_user_id_b64"]}})
		case "/v1/conferences/runtime":
			w.Write([]byte(`{"runtime":{"group_ready":true,"call_ready":true}}`))
		case "/v1/join-grants":
			json.NewEncoder(w).Encode(map[string]any{"grant": map[string]any{
				"session_id":         "synthetic-session",
				"join_url":           "https://attacker.example/room#ucr_join=fake",
				"expires_at_unix_ms": now.Add(time.Minute).UnixMilli()}})
		}
	}))
	defer server.Close()
	c, err := NewClient(server.URL, "machine-token", "integration-id", "provider-id", "https://join.example", server.Client(), func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	room := liveevents.MediaRoom{EventID: "event", OrganizationID: "org", ProviderInstanceID: "provider-id", IntegrationID: "integration-id", ConferenceID: "room", Format: liveevents.Group, Capacity: 10}
	grant, err := c.Join(context.Background(), room, "identity", "attendee")
	if err != liveevents.ErrUnavailable || grant.JoinURL != "" {
		t.Fatalf("untrusted origin accepted: %+v %v", grant, err)
	}
}

func TestUCRRoomCapacityIncludesHostAndNoConferenceIsCreatedOnShortfall(t *testing.T) {
	now := time.Date(2026, 10, 12, 11, 0, 0, 0, time.UTC)
	mutations := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/capabilities" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"capabilities":{"max_participants":12,"browser_realtime_gateway":true,"production_webrtc":true,"turn":true,"video":true,"horizontal_sfu":true}}`))
			return
		}
		mutations++
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer server.Close()
	c, err := NewClient(server.URL, "machine-test-credential", "integration-id", "provider-id", "https://join.example", server.Client(), func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.Prepare(context.Background(), mockEvent(now))
	if err != liveevents.ErrUnavailable || mutations != 0 {
		t.Fatalf("host overflow accepted: error=%v UCR_mutations=%d", err, mutations)
	}
}
func TestUCRWaitingRoomAdmissionIsNotRealMediaAttendance(t *testing.T) {
	now := time.Date(2026, 10, 12, 11, 0, 0, 0, time.UTC)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/attendance" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"attendance": map[string]any{
			"external_user_id_b64": base64.StdEncoding.EncodeToString([]byte("guest")),
			"join_count":           1, "reconnect_count": 0, "media_ready_count": 0,
			"total_connected_seconds": 10, "current_connected_seconds": 10,
			"first_join_at_unix_ms":        now.Add(-10 * time.Second).UnixMilli(),
			"first_media_ready_at_unix_ms": nil, "last_leave_at_unix_ms": nil, "connected": true,
		}})
	}))
	defer server.Close()
	c, err := NewClient(server.URL, "machine-test-credential", "integration-id", "provider-id", "https://join.example", server.Client(), func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	room := liveevents.MediaRoom{OrganizationID: "tenant", ProviderInstanceID: "provider-id", ConferenceID: "ucr-room-101", IntegrationID: "integration-id"}
	fact, err := c.Attendance(context.Background(), room, "guest")
	if err != nil {
		t.Fatal(err)
	}
	if !fact.Joined || fact.MediaReady || fact.MediaReadyCount != 0 {
		t.Fatalf("waiting-room user counted as realtime participant: %+v", fact)
	}
}
func TestUCRRejectsUnpreparedRuntimeEvenWhenAPIConferenceExists(t *testing.T) {
	now := time.Date(2026, 10, 12, 11, 0, 0, 0, time.UTC)
	preparedRuntimeCalls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		var request map[string]any
		if r.Method == "POST" {
			_ = json.NewDecoder(r.Body).Decode(&request)
		}
		switch r.URL.Path {
		case "/v1/capabilities":
			_, _ = w.Write([]byte(`{"capabilities":{"max_participants":300,"browser_realtime_gateway":true,"production_webrtc":true,"turn":true,"video":true}}`))
		case "/v1/conferences":
			_ = json.NewEncoder(w).Encode(map[string]any{"conference": map[string]any{"conference_id": "ucr-room-101", "lifecycle": "scheduled", "scope": request["scope"], "integration_id": request["integration_id"], "external_conference_id_b64": request["external_conference_id_b64"], "mode": request["mode"], "schedule": request["schedule"]}})
		case "/v1/participants":
			_ = json.NewEncoder(w).Encode(map[string]any{"participant": map[string]any{"active": true, "role": "owner", "external_user_id_b64": request["external_user_id_b64"]}})
		case "/v1/participant-devices":
			_ = json.NewEncoder(w).Encode(map[string]any{"device": map[string]any{"active": true, "external_user_id_b64": request["external_user_id_b64"]}})
		case "/v1/conferences/runtime":
			preparedRuntimeCalls++
			_, _ = w.Write([]byte(`{"runtime":{"group_ready":false,"call_ready":false}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	c, err := NewClient(server.URL, "machine-test-credential", "integration-id", "provider-id", "https://join.example", server.Client(), func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.Prepare(context.Background(), mockEvent(now))
	if err != liveevents.ErrUnavailable || preparedRuntimeCalls != 1 {
		t.Fatalf("UCR Group not prepared was certified: %v, runtime_calls=%d", err, preparedRuntimeCalls)
	}
}

func TestUCRAttendanceRejectsUnboundMalformedAndContradictoryEvidence(t *testing.T) {
	now := time.Date(2026, 12, 30, 11, 0, 0, 0, time.UTC)
	const identity = "participant-a"
	expected := base64.StdEncoding.EncodeToString([]byte(identity))
	var mu sync.Mutex
	var sent map[string]any
	var response map[string]any
	requests := 0
	setResponse := func(row map[string]any) { mu.Lock(); response = row; mu.Unlock() }
	requestCount := func() int { mu.Lock(); defer mu.Unlock(); return requests }
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		requests++
		if r.Method != "POST" || r.URL.Path != "/v1/attendance" {
			t.Errorf("wrong endpoint %s %s", r.Method, r.URL.Path)
			w.WriteHeader(404)
			return
		}
		if err := json.NewDecoder(r.Body).Decode(&sent); err != nil {
			t.Errorf("request: %v", err)
			w.WriteHeader(400)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"attendance": response})
	}))
	defer server.Close()
	c, err := NewClient(server.URL, "synthetic-machine", "integration-id", "provider-id", "https://join.example", server.Client(), func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	room := liveevents.MediaRoom{OrganizationID: "tenant", ProviderInstanceID: "provider-id", ConferenceID: "ucr-room-101", IntegrationID: "integration-id"}
	valid := func() map[string]any {
		return map[string]any{
			"external_user_id_b64": expected, "join_count": 1, "reconnect_count": 1, "media_ready_count": 2,
			"total_connected_seconds": 20, "current_connected_seconds": 20,
			"first_join_at_unix_ms":        now.Add(-30 * time.Second).UnixMilli(),
			"first_media_ready_at_unix_ms": now.Add(-29 * time.Second).UnixMilli(),
			"last_leave_at_unix_ms":        nil, "connected": true,
		}
	}
	setResponse(valid())
	fact, err := c.Attendance(context.Background(), room, identity)
	if err != nil || !fact.MediaReady || fact.ConnectedSeconds != 20 || fact.MediaReadyCount != 2 || fact.ReconnectCount != 1 {
		t.Fatalf("valid exact transport evidence: %+v %v", fact, err)
	}
	mu.Lock()
	actual := sent
	mu.Unlock()
	if actual["external_user_id_b64"] != expected || actual["conference_id"] != room.ConferenceID || actual["integration_id"] != room.IntegrationID || actual["scope"].(map[string]any)["tenant_id"] != room.OrganizationID {
		t.Fatalf("wrong provider query binding: %+v", actual)
	}
	for _, tc := range []struct {
		name, key string
		value     any
		omit      bool
	}{
		{"different identity", "external_user_id_b64", base64.StdEncoding.EncodeToString([]byte("participant-b")), false},
		{"missing identity", "external_user_id_b64", nil, true},
		{"missing count", "join_count", nil, true},
		{"fractional join", "join_count", 1.5, false},
		{"fraction rounded by float64", "join_count", json.Number("1.0000000000000000001"), false},
		{"noncanonical exponent", "join_count", json.Number("1e0"), false},
		{"numeric string", "media_ready_count", "2", false},
		{"unbounded count", "join_count", float64(2_147_483_648), false},
		{"zero join with progress", "join_count", 0, false},
		{"too many media transitions", "media_ready_count", 3, false},
		{"negative time", "first_join_at_unix_ms", -1, false},
		{"media before join", "first_media_ready_at_unix_ms", now.Add(-31 * time.Second).UnixMilli(), false},
		{"total below current", "total_connected_seconds", 19, false},
		{"missing connected", "connected", nil, true},
		{"disconnected with current", "connected", false, false},
		{"contradictory leave", "last_leave_at_unix_ms", now.Add(-31 * time.Second).UnixMilli(), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			row := valid()
			if tc.omit {
				delete(row, tc.key)
			} else {
				row[tc.key] = tc.value
			}
			setResponse(row)
			got, err := c.Attendance(context.Background(), room, identity)
			if !errors.Is(err, liveevents.ErrUnavailable) || got != (liveevents.MediaParticipantFact{}) {
				t.Fatalf("invalid evidence admitted: %+v %v", got, err)
			}
		})
	}
	// A genuinely empty provider record is different from an absent field.
	setResponse(map[string]any{"external_user_id_b64": expected, "join_count": 0, "reconnect_count": 0, "media_ready_count": 0,
		"total_connected_seconds": 0, "current_connected_seconds": 0, "first_join_at_unix_ms": nil,
		"first_media_ready_at_unix_ms": nil, "last_leave_at_unix_ms": nil, "connected": false})
	fact, err = c.Attendance(context.Background(), room, identity)
	if err != nil || fact != (liveevents.MediaParticipantFact{}) {
		t.Fatalf("empty evidence: %+v %v", fact, err)
	}
	before := requestCount()
	foreign := room
	foreign.ProviderInstanceID = "other-provider"
	if _, err = c.Attendance(context.Background(), foreign, identity); !errors.Is(err, liveevents.ErrUnavailable) || requestCount() != before {
		t.Fatal("wrong room provider called transport")
	}
}

func TestUCRGroupGrantRequiresExactProviderEvidence(t *testing.T) {
	now := time.Date(2026, 12, 30, 0, 0, 0, 0, time.UTC)
	const safeURI = "https://join.example/room#ucr_join=synthetic-local"
	baseExpiry := now.Add(90 * time.Second).UnixMilli()
	for _, tc := range []struct {
		name, uri, reference string
		expiry               any
		allowed              bool
	}{
		{"canonical", safeURI, "session-1", baseExpiry, true},
		{"fractional expiry", safeURI, "session-1", json.Number("1798588890000.00001"), false},
		{"overlong expiry", safeURI, "session-1", now.Add(121 * time.Second).UnixMilli(), false},
		{"query credential", "https://join.example/room?mode=test#ucr_join=synthetic-local", "session-1", baseExpiry, false},
		{"duplicate fragment", safeURI + "&ucr_join=other", "session-1", baseExpiry, false},
		{"missing session reference", safeURI, "", baseExpiry, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hits := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var request map[string]any
				if r.Method == "POST" {
					_ = json.NewDecoder(r.Body).Decode(&request)
				}
				switch r.URL.Path {
				case "/v1/capabilities":
					_, _ = w.Write([]byte(`{"capabilities":{"max_participants":100,"browser_realtime_gateway":true,"production_webrtc":true,"turn":true,"video":true}}`))
				case "/v1/participants":
					_ = json.NewEncoder(w).Encode(map[string]any{"participant": map[string]any{"active": true, "role": "attendee", "external_user_id_b64": request["external_user_id_b64"]}})
				case "/v1/participant-devices":
					_ = json.NewEncoder(w).Encode(map[string]any{"device": map[string]any{"active": true, "external_user_id_b64": request["external_user_id_b64"]}})
				case "/v1/conferences/runtime":
					_, _ = w.Write([]byte(`{"runtime":{"group_ready":true,"call_ready":true}}`))
				case "/v1/join-grants":
					hits++
					_ = json.NewEncoder(w).Encode(map[string]any{"grant": map[string]any{"session_id": tc.reference, "join_url": tc.uri, "expires_at_unix_ms": tc.expiry}})
				default:
					w.WriteHeader(http.StatusNotFound)
				}
			}))
			defer server.Close()
			c, err := NewClient(server.URL, "synthetic-machine", "integration-id", "provider-id", "https://join.example", server.Client(), func() time.Time { return now })
			if err != nil {
				t.Fatal(err)
			}
			room := liveevents.MediaRoom{EventID: "fixture-event", OrganizationID: "org", ProviderInstanceID: "provider-id", IntegrationID: "integration-id", ConferenceID: "room", Format: liveevents.Group, Capacity: 10}
			grant, err := c.Join(context.Background(), room, "identity", "attendee")
			if hits != 1 {
				t.Fatalf("grant endpoint was not exercised: %d", hits)
			}
			if tc.allowed {
				if err != nil || grant.JoinURL != safeURI || grant.ExpiresAt.UnixMilli() != baseExpiry {
					t.Fatalf("canonical response rejected: %v", err)
				}
			} else if err == nil || grant.JoinURL != "" {
				t.Fatalf("malformed evidence accepted")
			}
		})
	}
}

func TestUCRPreparesOnlyExactConferenceIdentity(t *testing.T) {
	now := time.Date(2026, 12, 30, 0, 0, 0, 0, time.UTC)
	for _, field := range []string{"tenant", "integration", "external", "schedule", "mode"} {
		t.Run(field, func(t *testing.T) {
			enrollments := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/v1/capabilities" {
					_, _ = w.Write([]byte(`{"capabilities":{"max_participants":100,"browser_realtime_gateway":true,"production_webrtc":true,"turn":true,"video":true}}`))
					return
				}
				var req map[string]any
				_ = json.NewDecoder(r.Body).Decode(&req)
				switch r.URL.Path {
				case "/v1/conferences":
					conf := map[string]any{"conference_id": "room", "lifecycle": "scheduled", "scope": req["scope"], "integration_id": req["integration_id"], "external_conference_id_b64": req["external_conference_id_b64"], "schedule": req["schedule"], "mode": req["mode"]}
					switch field {
					case "tenant":
						conf["scope"] = map[string]string{"tenant_id": "foreign"}
					case "integration":
						conf["integration_id"] = "foreign"
					case "external":
						conf["external_conference_id_b64"] = "foreign"
					case "schedule":
						child(conf, "schedule")["join_before_seconds"] = json.Number("900.00000000000001")
					case "mode":
						conf["mode"] = "webinar"
					}
					_ = json.NewEncoder(w).Encode(map[string]any{"conference": conf})
				case "/v1/participants":
					enrollments++
					_ = json.NewEncoder(w).Encode(map[string]any{"participant": map[string]any{"active": true, "role": "owner", "external_user_id_b64": req["external_user_id_b64"]}})
				case "/v1/participant-devices":
					_ = json.NewEncoder(w).Encode(map[string]any{"device": map[string]any{"active": true, "external_user_id_b64": req["external_user_id_b64"]}})
				case "/v1/conferences/runtime":
					_, _ = w.Write([]byte(`{"runtime":{"group_ready":true,"call_ready":false}}`))
				default:
					w.WriteHeader(404)
				}
			}))
			defer server.Close()
			c, err := NewClient(server.URL, "synthetic-machine", "integration-id", "provider-id", "https://join.example", server.Client(), func() time.Time { return now })
			if err != nil {
				t.Fatal(err)
			}
			if _, err = c.Prepare(context.Background(), mockEvent(now)); err == nil || enrollments != 0 {
				t.Fatalf("mismatched provider response accepted or enrolled")
			}
		})
	}
}

func TestUCRRejectsNonIntegralCapacityAndTrailingProviderResponse(t *testing.T) {
	now := time.Date(2026, 12, 30, 0, 0, 0, 0, time.UTC)
	for _, raw := range []string{
		`{"capabilities":{"max_participants":100.000000000000001,"browser_realtime_gateway":true,"production_webrtc":true,"turn":true,"video":true}}`,
		`{"capabilities":{"max_participants":100,"browser_realtime_gateway":true,"production_webrtc":true,"turn":true,"video":true}}{}`,
	} {
		hits := 0
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/v1/capabilities" {
				hits++
				w.WriteHeader(404)
				return
			}
			_, _ = w.Write([]byte(raw))
		}))
		c, err := NewClient(server.URL, "synthetic-machine", "integration-id", "provider-id", "https://join.example", server.Client(), func() time.Time { return now })
		if err != nil {
			server.Close()
			t.Fatal(err)
		}
		_, err = c.Prepare(context.Background(), mockEvent(now))
		server.Close()
		if err != liveevents.ErrUnavailable || hits != 0 {
			t.Fatal("malformed capabilities caused provider mutation")
		}
	}
}

func TestUCRProviderResponseRejectsConflictingDuplicateFields(t *testing.T) {
	for _, raw := range []string{
		`{"conference":{"entry_open":true,"entry_open":false}}`,
		`{"conference":{"scope":{"tenant_id":"first","tenant_id":"second"}}}`,
		`{"conference":{"schedule":{"starts_at_unix_ms":1,"starts_at_unix_ms":2}}}`,
		`{"conference":{"metadata":[{"key":"binding","key":"other"}]}}`,
		`{"grant":{"session_id":"one","session_id":"two"}}`,
		`{"grant":{"expires_at_unix_ms":1,"expires_at_unix_ms":2}}`,
		`{"conference":{},"conference":{}}`,
		`{"conference":{"entry_open":true,"entry_\u006fpen":false}}`,
	} {
		if _, err := decodeProviderResponse(strings.NewReader(raw)); err != liveevents.ErrUnavailable {
			t.Errorf("ambiguous response accepted: %s", raw)
		}
	}
	good, err := decodeProviderResponse(strings.NewReader(`{"conference":{"entry_open":true,"schedule":{"starts_at_unix_ms":9007199254740991},"metadata":[{"key":"binding","value_b64":"abc"},null]}}`))
	if err != nil || child(child(good, "conference"), "schedule")["starts_at_unix_ms"] != json.Number("9007199254740991") {
		t.Fatal("valid exact response rejected", err)
	}
}

func TestUCRRoomOperationsRequireConfiguredOwner(t *testing.T) {
	hits := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits++; w.WriteHeader(404) }))
	defer server.Close()
	c, err := NewClient(server.URL, "synthetic-machine", "integration-id", "provider-id", "https://join.example", server.Client(), time.Now)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	room := liveevents.MediaRoom{EventID: "fixture", OrganizationID: "tenant", ProviderInstanceID: "provider-id", ConferenceID: "room", IntegrationID: "integration-id", Capacity: 10, Format: liveevents.Group}
	for _, changed := range []liveevents.MediaRoom{
		{EventID: room.EventID, OrganizationID: room.OrganizationID, ProviderInstanceID: "foreign", ConferenceID: room.ConferenceID, IntegrationID: room.IntegrationID, Capacity: 10, Format: liveevents.Group},
		{EventID: room.EventID, OrganizationID: room.OrganizationID, ProviderInstanceID: room.ProviderInstanceID, ConferenceID: room.ConferenceID, IntegrationID: "foreign", Capacity: 10, Format: liveevents.Group},
	} {
		if _, err := c.Join(ctx, changed, "participant", "attendee"); err == nil {
			t.Fatal("foreign join")
		}
		if err := c.Enroll(ctx, changed, "participant", "attendee"); err == nil {
			t.Fatal("foreign enrollment")
		}
		if err := c.Change(ctx, changed, liveevents.Published); err == nil {
			t.Fatal("foreign lifecycle")
		}
		if err := c.Moderate(ctx, changed, "participant", "mute"); err == nil {
			t.Fatal("foreign moderation")
		}
		if _, err := c.Attendance(ctx, changed, "participant"); err == nil {
			t.Fatal("foreign attendance")
		}
	}
	if hits != 0 {
		t.Fatal("foreign room crossed configured owner boundary")
	}
}
