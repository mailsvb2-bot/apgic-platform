package httpapi

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/liveevents/ucr"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/persistentid"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/runtimepostgres"
)

// Real APGIC signed HTTP requests, PostgreSQL access and UCR adapter. Only
// the provider HTTP boundary is synthetic; it does not prove a live call.
func TestConsultationJoinUCRAdapterPostgresTwoRoles(t *testing.T) {
	dsn := os.Getenv("APGIC_CONSULTATION_JOIN_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("isolated consultation access database not configured")
	}
	ctx := context.Background()
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store, err := runtimepostgres.Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	id := func() string {
		v, e := persistentid.New()
		if e != nil {
			t.Fatal(e)
		}
		return v
	}
	exec := func(query string, args ...any) {
		t.Helper()
		if _, e := db.ExecContext(ctx, query, args...); e != nil {
			t.Fatal(e)
		}
	}
	client, specialist, foreign, slot, hold, booking, provider := id(), id(), id(), id(), id(), id(), id()
	tenant, policy := "r3-ucr-test-"+id(), "r3-ucr-policy-"+id()
	stamp := time.Now().UTC().Truncate(time.Millisecond)
	exec("INSERT INTO identities(id) VALUES($1),($2),($3)", client, specialist, foreign)
	exec("INSERT INTO booking_slots(id,specialist_identity_id,tenant_scope,starts_at,ends_at,exclusive) VALUES($1,$2,$3,$4,$5,true)",
		slot, specialist, tenant, stamp.Add(10*time.Minute), stamp.Add(40*time.Minute))
	exec("SELECT * FROM apgic_acquire_slot_hold($1,$2,$3,$4,$5)", hold, slot, client, stamp.Add(5*time.Minute), stamp)
	exec("SELECT * FROM apgic_create_booking_from_hold($1,$2,$3)", booking, hold, stamp.Add(time.Millisecond))
	exec("UPDATE bookings SET state='CONFIRMED',updated_at=$2 WHERE id=$1", booking, stamp.Add(2*time.Millisecond))
	exec("INSERT INTO connector_instances(id,capability_class,provider_kind,status,config_ref) VALUES($1,'COMMUNICATION_PROVIDER','CI_ROOM_JOIN','ACTIVE',$2)",
		provider, "secret://isolated-ci-ucr/"+provider)
	exec("INSERT INTO communication_access_policy_versions(version,join_early_seconds,join_late_seconds,max_credential_ttl_seconds,created_at) VALUES($1,900,60,300,$2)", policy, stamp)
	for _, row := range [][2]string{{client, "CLIENT"}, {specialist, "SPECIALIST"}} {
		exec(`INSERT INTO booking_access_entitlement_versions(id,booking_id,identity_id,role,state,basis_ref,policy_version,effective_from,expires_at,created_at)
			VALUES($1,$2,$3,$4,'ACTIVE','ci-entitlement',$5,$6,$7,$6)`, id(), booking, row[0], row[1], policy, stamp, stamp.Add(time.Hour))
		if _, e := store.ConfirmConsultationReady(ctx, booking, row[0], time.Now().UTC()); e != nil {
			t.Fatal(e)
		}
	}
	encoded := func(value string) string { return base64.StdEncoding.EncodeToString([]byte(value)) }
	expectedRoom := encoded("apgic-r3:" + booking)
	expectedUserRole := map[string]string{encoded(client): "attendee", encoded(specialist): "owner"}
	str := func(m map[string]any, key string) string { v, _ := m[key].(string); return v }
	child := func(m map[string]any, key string) map[string]any { v, _ := m[key].(map[string]any); return v }
	var mu sync.Mutex
	var canonical map[string]any
	var creationKey string
	roles := map[string]string{}
	grantUsers := map[string]string{}
	grants := map[string]map[string]any{}
	providerCalls := 0
	activationCount := 0
	driftFinalSchedule, runtimeSeen := false, false
	// Requests are synchronous in this test. Each response reflects durable
	// provider state for precisely the addressed room and intended identity.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		providerCalls++
		reject := func(msg string) { t.Error(msg); w.WriteHeader(http.StatusBadRequest) }
		if r.Header.Get("Authorization") != "Bearer isolated-test-machine" {
			reject("provider authorization mismatch")
			return
		}
		var body map[string]any
		if r.Method == http.MethodPost {
			if json.NewDecoder(r.Body).Decode(&body) != nil || str(child(body, "scope"), "tenant_id") != tenant {
				reject("provider scope mismatch")
				return
			}
		}
		var result map[string]any
		switch r.URL.Path {
		case "/v1/capabilities":
			result = map[string]any{"capabilities": map[string]any{"browser_realtime_gateway": true, "production_webrtc": true, "turn": true, "video": true, "max_participants": 2}}
		case "/v1/conferences":
			runtimeSeen = false
			if str(body, "external_conference_id_b64") != expectedRoom {
				reject("incorrect booking namespace")
				return
			}
			if canonical == nil {
				creationKey = str(body, "idempotency_key")
				canonical = map[string]any{"scope": body["scope"], "integration_id": body["integration_id"], "conference_id": "isolated-room",
					"external_conference_id_b64": expectedRoom, "mode": "meeting", "schedule": body["schedule"], "metadata": body["metadata"], "lifecycle": "scheduled", "entry_open": false}
			} else if str(body, "idempotency_key") != creationKey {
				reject("duplicate provider room")
				return
			}
			result = map[string]any{"conference": canonical}
		case "/v1/conferences/resolve":
			if str(body, "external_conference_id_b64") != expectedRoom || canonical == nil {
				reject("unexpected room resolution")
				return
			}
			if driftFinalSchedule && runtimeSeen {
				copy := map[string]any{}
				for k, v := range canonical {
					copy[k] = v
				}
				schedule := map[string]any{}
				for k, v := range child(canonical, "schedule") {
					schedule[k] = v
				}
				schedule["join_after_seconds"] = 120
				copy["schedule"] = schedule
				result = map[string]any{"conference": copy}
			} else {
				result = map[string]any{"conference": canonical}
			}
		case "/v1/participants":
			user, role := str(body, "external_user_id_b64"), str(body, "role")
			if str(body, "conference_id") != "isolated-room" || expectedUserRole[user] != role || role == "" {
				reject("foreign enrollment or role")
				return
			}
			roles[user] = role
			result = map[string]any{"participant": map[string]any{"external_user_id_b64": user, "role": role, "active": true,
				"publish_audio_allowed": true, "publish_video_allowed": true, "camera_allowed": true, "audio_muted": false}}
		case "/v1/participant-devices":
			result = map[string]any{"device": map[string]any{"external_user_id_b64": body["external_user_id_b64"], "active": true}}
		case "/v1/conferences/runtime":
			runtimeSeen = true
			result = map[string]any{"runtime": map[string]any{"group_ready": true, "call_ready": true, "admitted_participant_count": len(roles)}}
		case "/v1/conferences/lifecycle":
			target := str(body, "target")
			if target == "live" {
				// The external provider can only see a committed canonical grant.
				var committed int
				e := db.QueryRowContext(ctx, `SELECT count(*) FROM communication_join_authorizations
					WHERE booking_id=$1 AND identity_id=$2 AND role='SPECIALIST' AND decision='ALLOW'
					AND provider_instance_id=$3 AND provider_room_ref='isolated-room'`, booking, specialist, provider).Scan(&committed)
				if e != nil || committed != 1 || canonical["lifecycle"] != "waiting" {
					reject("specialist activation before durable exact grant")
					return
				}
				activationCount++
			} else if target != "waiting" || canonical["lifecycle"] != "scheduled" {
				reject("unexpected room transition")
				return
			}
			canonical["lifecycle"] = target
			result = map[string]any{"conference": canonical}
		case "/v1/conferences/entry":
			canonical["entry_open"] = true
			result = map[string]any{"conference": canonical}
		case "/v1/join-grants":
			key, user := str(body, "idempotency_key"), str(body, "external_user_id_b64")
			if str(body, "conference_id") != "isolated-room" || str(body, "use_policy") != "single_use" ||
				body["ttl_seconds"] != float64(30) || roles[user] == "" || key == "" {
				reject("unscoped room grant")
				return
			}
			if grantUsers[key] != "" && grantUsers[key] != user {
				reject("cross-identity replay")
				return
			}
			if grants[key] == nil {
				grantUsers[key] = user
				grants[key] = map[string]any{"session_id": fmt.Sprintf("isolated-grant-%d", len(grants)+1),
					"join_url": "https://join.example/join#ucr_join=synthetic-" + user, "expires_at_unix_ms": time.Now().UTC().Add(29 * time.Second).UnixMilli()}
			}
			result = map[string]any{"grant": grants[key]}
		default:
			reject("unexpected provider operation")
			return
		}
		_ = json.NewEncoder(w).Encode(result)
	}))
	defer server.Close()
	transport, err := ucr.NewClient(server.URL, "isolated-test-machine", "isolated-integration", provider, "https://join.example", server.Client(), time.Now)
	if err != nil {
		t.Fatal(err)
	}
	issuer, err := transport.ConsultationIssuer(provider)
	if err != nil {
		t.Fatal(err)
	}
	secret := []byte("isolated-consultation-ucr-signed-session-test-00001")
	manager, err := newClientSessionManager(secret, time.Now)
	if err != nil {
		t.Fatal(err)
	}
	api := New(Options{ClientSessionKey: secret, ConsultationJoin: ConsultationJoinOptions{Store: store, Issuer: issuer, ProviderInstanceID: provider, PolicyVersion: policy}})
	request := func(identity, key string) *httptest.ResponseRecorder {
		t.Helper()
		cookie, e := manager.issue(identity)
		if e != nil {
			t.Fatal(e)
		}
		r := httptest.NewRequest(http.MethodPost, "/v1/consultations/"+booking+"/join", nil)
		r.AddCookie(cookie)
		r.Header.Set("X-APGIC-Request", "consultation-v1")
		r.Header.Set("Idempotency-Key", key)
		w := httptest.NewRecorder()
		api.ServeHTTP(w, r)
		return w
	}
	callCount := func() int { mu.Lock(); defer mu.Unlock(); return providerCalls }
	before := callCount()
	hidden := request(foreign, "foreign-"+id())
	if hidden.Code != http.StatusNotFound || callCount() != before || strings.Contains(hidden.Body.String(), "ucr_join") {
		t.Fatalf("foreign identity reached provider: %d", hidden.Code)
	}
	// A provider state change between the initial resolve and final readback
	// must not issue a bearer or persist a successful canonical grant.
	mu.Lock()
	driftFinalSchedule = true
	mu.Unlock()
	drifted := request(client, "drift-"+id())
	mu.Lock()
	issued := len(grants)
	driftFinalSchedule = false
	mu.Unlock()
	var allowed int
	if e := db.QueryRowContext(ctx, "SELECT count(*) FROM communication_join_authorizations WHERE booking_id=$1 AND decision='ALLOW'", booking).Scan(&allowed); e != nil || allowed != 0 || issued != 0 || drifted.Code == http.StatusOK || strings.Contains(drifted.Body.String(), "ucr_join") {
		t.Fatalf("final schedule drift escaped canonical gate: status=%d issued=%d allowed=%d err=%v", drifted.Code, issued, allowed, e)
	}
	for _, identity := range []string{client, specialist} {
		key := "join-" + id()
		var first string
		for n := 0; n < 2; n++ {
			w := request(identity, key)
			var body map[string]any
			if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &body) != nil || w.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("authorized join (replay=%d) failed status=%d body=%s", n, w.Code, w.Body.String())
			}
			uri := str(body, "join_uri")
			if uri != "https://join.example/join#ucr_join=synthetic-"+encoded(identity) || n == 1 && first != uri {
				t.Fatal("wrong role grant or replay changed URL")
			}
			first = uri
			mu.Lock()
			expectedState := "waiting"
			if identity == specialist {
				expectedState = "live"
			}
			if canonical["lifecycle"] != expectedState {
				t.Errorf("unexpected provider admission after %s: %v", expectedUserRole[encoded(identity)], canonical["lifecycle"])
			}
			mu.Unlock()
		}
	}
	mu.Lock()
	complete := len(grants) == 2 && len(roles) == 2 && canonical != nil && activationCount == 1
	mu.Unlock()
	if !complete {
		t.Fatal("two-party room or grant deduplication not proved")
	}
	var total, parties, refs, sessions int
	if e := db.QueryRowContext(ctx, `SELECT count(*),count(DISTINCT identity_id),count(DISTINCT provider_credential_ref)
		FROM communication_join_authorizations WHERE booking_id=$1 AND decision='ALLOW'
		AND provider_instance_id=$2 AND provider_credential_ref LIKE 'isolated-grant-%' AND provider_room_ref='isolated-room'`, booking, provider).
		Scan(&total, &parties, &refs); e != nil || total != 2 || parties != 2 || refs != 2 {
		t.Fatalf("durable room grants %d parties %d refs %d: %v", total, parties, refs, e)
	}
	// The append-only grant itself enforces provider room consistency and
	// cannot reassign one provider session to multiple authorizations.
	for _, attempted := range [][3]string{{"foreign-room", "another-session", "communication provider room binding conflicts"}, {"isolated-room", "isolated-grant-1", "communication_join_provider_session_ref_uidx"}} {
		_, e := db.ExecContext(ctx, `INSERT INTO communication_join_authorizations(
			id,booking_id,identity_id,role,provider_instance_id,policy_version,entitlement_version_id,decision,reason_code,
			credential_scope,provider_credential_ref,credential_expires_at,idempotency_key,decided_at,provider_room_ref)
			SELECT $1,booking_id,identity_id,role,provider_instance_id,policy_version,entitlement_version_id,decision,reason_code,
			credential_scope,$2,credential_expires_at,$3,decided_at,$4 FROM communication_join_authorizations
			WHERE booking_id=$5 AND identity_id=$6 LIMIT 1`, id(), attempted[1], "duplicate-"+id(), attempted[0], booking, client)
		if e == nil || !strings.Contains(e.Error(), attempted[2]) {
			t.Fatalf("conflicting provider room or session not rejected by exact guard: %s %v", attempted[0], e)
		}
	}
	if e := db.QueryRowContext(ctx, "SELECT count(*) FROM communication_join_authorizations WHERE booking_id=$1", booking).Scan(&total); e != nil || total != 2 {
		t.Fatalf("conflicting grant modified canonical evidence: %d %v", total, e)
	}

	if e := db.QueryRowContext(ctx, "SELECT count(*) FROM consultation_sessions WHERE booking_id=$1", booking).Scan(&sessions); e != nil || sessions != 0 {
		t.Fatalf("provider grant falsely created consultation lifecycle: %d %v", sessions, e)
	}
}
