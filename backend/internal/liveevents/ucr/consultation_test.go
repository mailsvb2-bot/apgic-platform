package ucr

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/communication"
)

func TestConsultationIssuerOneRoomTwoSeparateGrantsAndExactReplay(t *testing.T) {
	now := time.Date(2026, 12, 30, 0, 0, 0, 0, time.UTC)
	roomContext := communication.BookingRoomContext{TenantScope: "tenant-a", ClientIdentityID: "client-a", SpecialistIdentityID: "specialist-a",
		StartsAt: now.Add(time.Minute), EndsAt: now.Add(time.Hour), OpensAt: now.Add(-time.Minute), ClosesAt: now.Add(time.Hour + time.Minute)}
	var mu sync.Mutex
	var canonical map[string]any
	var canonicalBody map[string]any
	grantKeys := map[string]string{}
	grantUsers := map[string]string{}
	roles := map[string]string{}
	counts := map[string]int{}
	altered := false
	extraParticipant := false
	var grantExpiry any = now.Add(30 * time.Second).UnixMilli()
	var malformedAdmissionCount any
	var finalDrift string
	var missingInitialEntry bool
	var malformedMute string
	runtimeSeen := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		counts[r.URL.Path]++
		if r.Header.Get("Authorization") != "Bearer test-machine" {
			w.WriteHeader(401)
			return
		}
		var body map[string]any
		if r.Method == "POST" {
			if json.NewDecoder(r.Body).Decode(&body) != nil {
				w.WriteHeader(400)
				return
			}
		}
		if body != nil && str(child(body, "scope"), "tenant_id") != "tenant-a" {
			t.Error("foreign scope")
			w.WriteHeader(403)
			return
		}
		var result map[string]any
		switch r.URL.Path {
		case "/v1/capabilities":
			result = map[string]any{"capabilities": map[string]any{"browser_realtime_gateway": true, "production_webrtc": true, "turn": true, "video": true, "max_participants": 2}}
		case "/v1/conferences":
			runtimeSeen = false
			if canonical == nil {
				canonicalBody = body
				canonical = map[string]any{"scope": body["scope"], "integration_id": body["integration_id"], "conference_id": "room-r3", "external_conference_id_b64": body["external_conference_id_b64"],
					"mode": "meeting", "schedule": body["schedule"], "metadata": body["metadata"], "lifecycle": "scheduled", "entry_open": false}
			} else if str(body, "idempotency_key") != str(canonicalBody, "idempotency_key") {
				t.Error("booking created duplicate room")
				w.WriteHeader(409)
				return
			}
			result = map[string]any{"conference": canonical}
		case "/v1/conferences/resolve":
			if altered {
				copy := map[string]any{}
				for k, v := range canonical {
					copy[k] = v
				}
				copy["metadata"] = []map[string]string{{"key": "apgic_r3_booking_binding", "value_b64": "foreign"}}
				result = map[string]any{"conference": copy}
			} else if (runtimeSeen && finalDrift != "") || (!runtimeSeen && missingInitialEntry) {
				copy := map[string]any{}
				for k, v := range canonical {
					copy[k] = v
				}
				switch {
				case !runtimeSeen:
					delete(copy, "entry_open")
				case finalDrift == "mode":
					copy["mode"] = "webinar"
				case finalDrift == "schedule":
					schedule := map[string]any{}
					for k, v := range child(canonical, "schedule") {
						schedule[k] = v
					}
					schedule["planned_end_unix_ms"] = roomContext.EndsAt.Add(time.Hour).UnixMilli()
					copy["schedule"] = schedule
				case finalDrift == "join-window":
					schedule := map[string]any{}
					for k, v := range child(canonical, "schedule") {
						schedule[k] = v
					}
					schedule["join_after_seconds"] = 120
					copy["schedule"] = schedule
				}
				result = map[string]any{"conference": copy}
			} else {
				result = map[string]any{"conference": canonical}
			}
		case "/v1/participants":
			user := str(body, "external_user_id_b64")
			roles[user] = str(body, "role")
			record := map[string]any{"external_user_id_b64": user, "role": body["role"], "active": true, "publish_audio_allowed": true, "publish_video_allowed": true, "camera_allowed": true, "audio_muted": false}
			if malformedMute == "missing" {
				delete(record, "audio_muted")
			}
			if malformedMute == "string" {
				record["audio_muted"] = "false"
			}
			result = map[string]any{"participant": record}
		case "/v1/participant-devices":
			result = map[string]any{"device": map[string]any{"external_user_id_b64": body["external_user_id_b64"], "active": true}}
		case "/v1/conferences/runtime":
			runtimeSeen = true
			var n any = 2
			if extraParticipant {
				n = 3
			}
			if malformedAdmissionCount != nil {
				n = malformedAdmissionCount
			}
			result = map[string]any{"runtime": map[string]any{"group_ready": true, "call_ready": true, "admitted_participant_count": n}}
		case "/v1/conferences/lifecycle":
			target := str(body, "target")
			if (target == "waiting" && canonical["lifecycle"] != "scheduled") || (target == "live" && canonical["lifecycle"] != "waiting") || (target != "waiting" && target != "live") {
				w.WriteHeader(http.StatusConflict)
				return
			}
			canonical["lifecycle"] = target
			result = map[string]any{"conference": canonical}
		case "/v1/conferences/entry":
			canonical["entry_open"] = true
			result = map[string]any{"conference": canonical}
		case "/v1/join-grants":
			if str(body, "conference_id") != "room-r3" || str(body, "use_policy") != "single_use" || body["ttl_seconds"] != float64(30) {
				t.Error("unscoped join grant")
				w.WriteHeader(403)
				return
			}
			key, user := str(body, "idempotency_key"), str(body, "external_user_id_b64")
			if ref, exists := grantKeys[key]; !exists {
				grantKeys[key] = "session-" + key
				grantUsers[key] = user
			} else if grantUsers[key] != user || ref == "" {
				t.Error("cross participant grant")
				w.WriteHeader(409)
				return
			}
			// Safe provider-owned opaque references; tokens never read back into APG records.
			result = map[string]any{"grant": map[string]any{"session_id": grantKeys[key], "join_url": "https://join.example/join#ucr_join=fixture-" + user, "expires_at_unix_ms": grantExpiry}}
		default:
			t.Errorf("unexpected provider path %s", r.URL.Path)
			w.WriteHeader(404)
			return
		}
		_ = json.NewEncoder(w).Encode(result)
	}))
	defer server.Close()
	client, err := NewClient(server.URL, "test-machine", "integration-a", "provider-a", "https://join.example", server.Client(), func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	issuer, err := client.ConsultationIssuer("provider-a")
	if err != nil {
		t.Fatal(err)
	}
	request := communication.CredentialRequest{ProviderInstanceID: "provider-a", BookingID: "booking-a", IdentityID: "client-a", Role: communication.RoleClient, Scope: "ROOM_JOIN", IdempotencyKey: "client-key", ExpiresAt: now.Add(2 * time.Minute), RoomContext: roomContext}
	first, err := issuer.IssueRoomJoin(context.Background(), request)
	if err != nil {
		t.Fatal(err)
	}
	again, err := issuer.IssueRoomJoin(context.Background(), request)
	if err != nil || first != again {
		t.Fatalf("idempotent grant mismatch: %v", err)
	}
	second := request
	second.IdentityID = "specialist-a"
	second.Role = communication.RoleSpecialist
	second.IdempotencyKey = "specialist-key"
	specialist, err := issuer.IssueRoomJoin(context.Background(), second)
	if err != nil || first.ProviderCredentialRef == specialist.ProviderCredentialRef {
		t.Fatalf("two-party distinct grant failed: %v", err)
	}
	if canonical["lifecycle"] != "waiting" || counts["/v1/conferences/lifecycle"] != 1 || first.ProviderRoomRef != "room-r3" || specialist.ProviderRoomRef != "room-r3" {
		t.Fatal("grant issuance itself opened the waiting room or lost room identity")
	}
	activator := issuer.(communication.RoomAdmissionActivator)
	if err := activator.ActivateRoomAdmission(context.Background(), request, first); !errors.Is(err, communication.ErrRoomGrantInvalid) || counts["/v1/conferences/lifecycle"] != 1 {
		t.Fatal("client attempted to open specialist room")
	}
	bad := specialist
	bad.ProviderRoomRef = "other-room"
	if err := activator.ActivateRoomAdmission(context.Background(), second, bad); !errors.Is(err, communication.ErrRoomGrantConflict) || counts["/v1/conferences/lifecycle"] != 1 {
		t.Fatal("foreign room activation accepted")
	}
	for n := 0; n < 2; n++ {
		if err := activator.ActivateRoomAdmission(context.Background(), second, specialist); err != nil {
			t.Fatal(err)
		}
	}
	if canonical["lifecycle"] != "live" || counts["/v1/conferences/lifecycle"] != 2 {
		t.Fatal("specialist did not admit exactly once")
	}
	if len(grantKeys) != 2 || len(roles) != 2 || roles[base64.StdEncoding.EncodeToString([]byte("specialist-a"))] != "owner" || roles[base64.StdEncoding.EncodeToString([]byte("client-a"))] != "attendee" {
		t.Fatal("incorrect room participants")
	}
	before := counts["/v1/conferences"]
	foreign := request
	foreign.IdentityID = "stranger"
	if _, err = issuer.IssueRoomJoin(context.Background(), foreign); !errors.Is(err, communication.ErrRoomGrantInvalid) || counts["/v1/conferences"] != before {
		t.Fatalf("foreign identity reached room: %v", err)
	}
	for _, drift := range []string{"mode", "schedule", "join-window"} {
		finalDrift = drift
		before := counts["/v1/join-grants"]
		if grant, err := issuer.IssueRoomJoin(context.Background(), request); !errors.Is(err, communication.ErrRoomGrantConflict) || grant.JoinURI != "" || counts["/v1/join-grants"] != before {
			t.Errorf("final provider room %s drift accepted, grant request delta %d, error %v", drift, counts["/v1/join-grants"]-before, err)
		}
	}
	finalDrift = ""
	missingInitialEntry = true
	beforeParticipants := counts["/v1/participants"]
	if _, err := issuer.IssueRoomJoin(context.Background(), request); !errors.Is(err, communication.ErrRoomGrantConflict) || counts["/v1/participants"] != beforeParticipants {
		t.Errorf("unknown initial entry policy reached enrollment: %v", err)
	}
	missingInitialEntry = false
	for _, muted := range []string{"missing", "string"} {
		malformedMute = muted
		before := counts["/v1/join-grants"]
		beforeDevice := counts["/v1/participant-devices"]
		if _, err := issuer.IssueRoomJoin(context.Background(), request); !errors.Is(err, communication.ErrRoomIssuerUnavailable) || counts["/v1/join-grants"] != before || counts["/v1/participant-devices"] != beforeDevice {
			t.Errorf("unverified audio mute %s accepted: %v", muted, err)
		}
	}
	malformedMute = ""
	// Mutated binding or unexpected third admitted participant must fail before grant.
	altered = true
	if _, err = issuer.IssueRoomJoin(context.Background(), request); !errors.Is(err, communication.ErrRoomGrantConflict) {
		t.Fatalf("room metadata drift accepted: %v", err)
	}
	altered = false
	extraParticipant = true
	before = counts["/v1/join-grants"]
	if _, err = issuer.IssueRoomJoin(context.Background(), request); !errors.Is(err, communication.ErrRoomIssuerUnavailable) || counts["/v1/join-grants"] != before {
		t.Fatalf("third participant accepted: %v", err)
	}
	extraParticipant = false
	malformedAdmissionCount = json.Number("2.0000000000000001")
	if _, err = issuer.IssueRoomJoin(context.Background(), request); !errors.Is(err, communication.ErrRoomIssuerUnavailable) || counts["/v1/join-grants"] != before {
		t.Fatal("non-integral admission evidence was accepted")
	}
	malformedAdmissionCount = nil
	grantExpiry = json.Number(strconv.FormatInt(now.Add(30*time.Second).UnixMilli(), 10) + ".00001")
	if grant, err := issuer.IssueRoomJoin(context.Background(), request); !errors.Is(err, communication.ErrRoomGrantInvalid) || grant.JoinURI != "" {
		t.Fatal("fractional expiry was accepted")
	}
	unrepresentable := request
	unrepresentable.RoomContext.StartsAt = roomContext.StartsAt.Add(time.Microsecond)
	unrepresentable.RoomContext.EndsAt = roomContext.EndsAt.Add(time.Microsecond)
	unrepresentable.RoomContext.OpensAt = roomContext.OpensAt.Add(time.Microsecond)
	unrepresentable.RoomContext.ClosesAt = roomContext.ClosesAt.Add(time.Microsecond)
	before = counts["/v1/conferences"]
	if grant, err := issuer.IssueRoomJoin(context.Background(), unrepresentable); !errors.Is(err, communication.ErrRoomGrantInvalid) || grant.JoinURI != "" || counts["/v1/conferences"] != before {
		t.Fatal("sub-millisecond booking binding reached provider")
	}
}
