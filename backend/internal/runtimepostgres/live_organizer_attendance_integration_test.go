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
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/httpapi"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/liveevents"
)

func TestLiveOrganizerAttendanceHistoryPostgres(t *testing.T) {
	dsn := os.Getenv("APGIC_LIVE_ORGANIZER_TEST_DATABASE_URL")
	parsed, parseErr := url.Parse(dsn)
	if dsn == "" || parseErr != nil || parsed.Hostname() != "127.0.0.1" || !strings.Contains(parsed.Path, "test") {
		t.Skip("requires isolated migrated database")
	}
	ctx := context.Background()
	store, err := Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	id := func() string {
		v, e := academyID()
		if e != nil {
			t.Fatal(e)
		}
		return v
	}
	sql := func(q string, args ...any) {
		t.Helper()
		if _, e := store.db.ExecContext(ctx, q, args...); e != nil {
			t.Fatal(e)
		}
	}
	owner, other, attendee, transportIdentity := id(), id(), id(), id()
	org, e := store.CreateOrganization(owner, "Synthetic attendance owner")
	if e != nil {
		t.Fatal(e)
	}
	foreign, e := store.CreateOrganization(other, "Synthetic attendance foreign")
	if e != nil {
		t.Fatal(e)
	}
	sql("INSERT INTO identities(id) VALUES($1::uuid),($2::uuid) ON CONFLICT DO NOTHING", attendee, transportIdentity)
	now := time.Now().UTC().Truncate(time.Microsecond)
	provider := id()
	sql("INSERT INTO connector_instances(id,capability_class,provider_kind,status,config_ref) VALUES($1::uuid,'COMMUNICATION_PROVIDER','CI_SFU','ACTIVE',$2)", provider, "ci/"+provider)
	create := func(title string) (liveevents.Event, liveevents.MediaRoom) {
		t.Helper()
		event, e := store.CreateLiveEvent(ctx, owner, org.ID, id(), liveevents.DraftInput{Title: title, Format: liveevents.Group, StartsAt: now.Add(10 * time.Minute), EndsAt: now.Add(time.Hour), Capacity: 10, Currency: "RUB"}, now)
		if e != nil {
			t.Fatal(e)
		}
		room, e := store.BindLiveMedia(ctx, owner, event.ID, liveevents.MediaRoom{EventID: event.ID, OrganizationID: org.ID, ProviderInstanceID: provider, ConferenceID: "ci-room-" + id(), IntegrationID: "ci-int-" + id(), ProviderReadyAt: now})
		if e != nil {
			t.Fatal(e)
		}
		event, e = store.ChangeLiveEvent(ctx, owner, event.ID, liveevents.Published, now)
		if e != nil {
			t.Fatal(e)
		}
		return event, room
	}
	verified, room := create("Historical confirmed attendance")
	transport, _ := create("Transport evidence only")
	unknown, _ := create("No verified attendance")
	active, e := store.RegisterLiveEvent(ctx, attendee, verified.ID, now)
	if e != nil {
		t.Fatal(e)
	}
	// Synthetic authenticated media-ready evidence at the canonical SQL owner;
	// the actual external media provider is never invoked by this test.
	if e = store.SaveLiveAttendance(ctx, room, attendee, liveevents.MediaParticipantFact{Joined: true, MediaReady: true, JoinCount: 1, MediaReadyCount: 1, ConnectedSeconds: 15, FirstJoinedAt: now.Add(time.Second), FirstMediaReadyAt: now.Add(2 * time.Second)}, now.Add(17*time.Second)); e != nil {
		t.Fatal(e)
	}
	reg, e := store.RegisterLiveEvent(ctx, transportIdentity, transport.ID, now)
	if e != nil {
		t.Fatal(e)
	}
	sql("INSERT INTO live_event_attendance_facts(id,event_id,registration_id,connector_instance_id,provider_event_id,fact_type,occurred_at) VALUES($1::uuid,$2::uuid,$3::uuid,$4::uuid,$5,'JOINED',$6)", id(), transport.ID, reg.ID, provider, "ci-"+id(), now.Add(time.Second))
	key := []byte(strings.Repeat("x", 40))
	sign := func(identity string) *http.Cookie {
		payload := "v2." + base64.RawURLEncoding.EncodeToString([]byte(fmt.Sprintf("%s|%s|%d", identity, id(), time.Now().Add(time.Hour).Unix())))
		mac := hmac.New(sha256.New, key)
		mac.Write([]byte(payload))
		return &http.Cookie{Name: "__Host-apgic_session", Value: payload + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))}
	}
	api := httpapi.New(httpapi.Options{LiveEventsEnabled: true, LiveEvents: store, Organizations: store, ClientPersonal: store, ClientSessionKey: key})
	call := func(method, path, actor, expected, orgID string, headers map[string]string, want int) map[string]any {
		t.Helper()
		r := httptest.NewRequest(method, path, nil)
		if actor != "" {
			r.AddCookie(sign(actor))
		}
		if expected != "" {
			r.Header.Set("X-Live-Identity", expected)
		}
		if orgID != "" {
			r.Header.Set("X-Live-Organization", orgID)
		}
		for k, v := range headers {
			r.Header.Set(k, v)
		}
		w := httptest.NewRecorder()
		api.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s: %d != %d %.500s", method, path, w.Code, want, w.Body.String())
		}
		var result map[string]any
		if e := json.Unmarshal(w.Body.Bytes(), &result); e != nil {
			t.Fatal(e)
		}
		return result
	}
	cancellation := call("POST", "/v1/live-events/"+verified.ID+"/unregister/conditional-v1", attendee, attendee, "", map[string]string{"X-Live-Registration": active.ID, "X-Live-Registered-At": active.RegisteredAt.Format(time.RFC3339Nano)}, 200)
	if cancellation["state"] != "CANCELLED" {
		t.Fatal("pre-start cancellation not confirmed")
	}
	path := func(event string) string {
		return "/v1/organizations/" + org.ID + "/live-events/" + event + "/attendance/owner-v1"
	}
	read := func(event string) map[string]any { return call("GET", path(event), owner, owner, org.ID, nil, 200) }
	a, b, c := read(verified.ID), read(transport.ID), read(unknown.ID)
	t.Logf("ACTUAL_SIGNED_ORGANIZER_ATTENDANCE historical=%v transport=%v unknown=%v", a, b, c)
	if a["registered"] != float64(0) || a["joined_participants"] != float64(1) || a["verified_evidence"] != true || a["registration_history_count"] != float64(1) {
		t.Fatalf("historical media attendance must not use current active count as denominator: %v", a)
	}
	if b["registered"] != float64(1) || b["registration_history_count"] != float64(1) || b["joined_participants"] != float64(0) || b["provider_join_facts"] != float64(1) || b["verified_evidence"] != false {
		t.Fatalf("transport != media: %v", b)
	}
	if c["registered"] != float64(0) || c["registration_history_count"] != float64(0) || c["joined_participants"] != float64(0) || c["provider_join_facts"] != float64(0) || c["verified_evidence"] != false {
		t.Fatalf("missing evidence != absence: %v", c)
	}
	call("GET", path(verified.ID), other, other, org.ID, nil, 403)
	call("GET", path(verified.ID), owner, owner, foreign.ID, nil, 403)

	if os.Getenv("APGIC_RUN_ORGANIZER_ATTENDANCE_BROWSER") == "1" {
		server := httptest.NewServer(api)
		defer server.Close()
		signed := func(who string) string { c := sign(who); return c.Name + "=" + c.Value }
		fixture, _ := json.Marshal(map[string]string{"owner": signed(owner), "other": signed(other), "verified": verified.ID, "transport": transport.ID, "unknown": unknown.ID})
		harness, e := filepath.Abs("../../../apps/web/e2e/live-organizer-attendance-real.mjs")
		if e != nil {
			t.Fatal(e)
		}
		runCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
		cmd := exec.CommandContext(runCtx, "node", harness)
		cmd.Env = append(os.Environ(), "APGIC_ORGANIZER_ATTENDANCE_ORIGIN="+server.URL, "APGIC_ORGANIZER_ATTENDANCE_FIXTURE="+string(fixture))
		output, e := cmd.CombinedOutput()
		if e != nil {
			t.Fatalf("real attendance %v %s", e, output)
		}
		t.Logf("%s", output)
	}
	t.Log("SIGNED_ORGANIZER_ATTENDANCE_HISTORY_OK")
}
