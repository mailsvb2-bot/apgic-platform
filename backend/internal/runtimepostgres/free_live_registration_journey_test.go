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

func TestFreeLiveRegistrationIncarnationJourneyPostgres(t *testing.T) {
	dsn := os.Getenv("APGIC_FREE_LIVE_REGISTRATION_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("requires isolated migrated database")
	}
	if os.Getenv("APGIC_RUN_FREE_LIVE_REGISTRATION_NATIVE_ONLY") == "1" {
		parsed, e := url.Parse(dsn)
		if e != nil || parsed.Hostname() != "127.0.0.1" || !strings.Contains(parsed.Path, "test") {
			t.Skip("requires isolated loopback test database")
		}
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
	execSQL := func(q string, args ...any) {
		t.Helper()
		if _, e := store.db.ExecContext(ctx, q, args...); e != nil {
			t.Fatal(e)
		}
	}
	organizer, first, foreign := id(), id(), id()
	org, err := store.CreateOrganization(organizer, "Free registration fixture")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	event, err := store.CreateLiveEvent(ctx, organizer, org.ID, id(), liveevents.DraftInput{
		Title: "Free participant lifecycle", Format: liveevents.Group, StartsAt: now.Add(time.Hour), EndsAt: now.Add(2 * time.Hour), Capacity: 10, Currency: "RUB",
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	provider := id()
	execSQL(`INSERT INTO connector_instances(id,capability_class,provider_kind,status,config_ref) VALUES($1::uuid,'COMMUNICATION_PROVIDER','CI_SFU','ACTIVE',$2)`, provider, "ci/"+provider)
	if _, err = store.BindLiveMedia(ctx, organizer, event.ID, liveevents.MediaRoom{EventID: event.ID, OrganizationID: org.ID, ProviderInstanceID: provider, ConferenceID: "ci-room-" + id(), IntegrationID: "ci-int-" + id(), ProviderReadyAt: now}); err != nil {
		t.Fatal(err)
	}
	if _, err = store.ChangeLiveEvent(ctx, organizer, event.ID, liveevents.Published, now); err != nil {
		t.Fatal(err)
	}
	execSQL(`INSERT INTO identities(id) VALUES($1::uuid),($2::uuid) ON CONFLICT DO NOTHING`, first, foreign)
	key := []byte(strings.Repeat("x", 40))
	sign := func(identity string) *http.Cookie {
		payload := "v2." + base64.RawURLEncoding.EncodeToString([]byte(fmt.Sprintf("%s|%s|%d", identity, id(), time.Now().Add(time.Hour).Unix())))
		mac := hmac.New(sha256.New, key)
		mac.Write([]byte(payload))
		return &http.Cookie{Name: "__Host-apgic_session", Value: payload + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))}
	}
	api := httpapi.New(httpapi.Options{LiveEventsEnabled: true, LiveEvents: store, ClientPersonal: store, ClientSessionKey: key})
	path := "/v1/live-events/" + event.ID
	call := func(method, suffix, actor, expected, episode string, stamp time.Time, code int) liveevents.Registration {
		t.Helper()
		r := httptest.NewRequest(method, path+suffix, nil)
		if actor != "" {
			r.AddCookie(sign(actor))
		}
		if expected != "" {
			r.Header.Set("X-Live-Identity", expected)
		}
		if episode != "" {
			r.Header.Set("X-Live-Registration", episode)
		}
		if !stamp.IsZero() {
			r.Header.Set("X-Live-Registered-At", stamp.Format(time.RFC3339Nano))
		}
		w := httptest.NewRecorder()
		api.ServeHTTP(w, r)
		if w.Code != code {
			t.Fatalf("%s %s: %d != %d %.500s", method, suffix, w.Code, code, w.Body.String())
		}
		var result liveevents.Registration
		if code == 200 || code == 201 {
			if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
				t.Fatal(err)
			}
		}
		return result
	}
	empty := time.Time{}
	call("GET", "/registration", first, first, "", empty, 404)
	call("POST", "/registrations/conditional-v1", first, "", "", empty, 400)
	call("POST", "/unregister/conditional-v1", first, "", "", empty, 400)
	call("POST", "/registrations/conditional-v1", foreign, first, "ABSENT", empty, 403)
	a := call("POST", "/registrations/conditional-v1", first, first, "ABSENT", empty, 201)
	read := call("GET", "/registration", first, first, "", empty, 200)
	if a.ID == "" || read.ID != a.ID || !read.RegisteredAt.Equal(a.RegisteredAt) || read.State != "REGISTERED" {
		t.Fatalf("first exact episode: %+v %+v", a, read)
	}
	call("POST", "/registrations/conditional-v1", first, first, "ABSENT", empty, 409)
	call("POST", "/unregister/conditional-v1", first, first, a.ID, a.RegisteredAt.Add(-time.Microsecond), 409)
	canceled := call("POST", "/unregister/conditional-v1", first, first, a.ID, a.RegisteredAt, 200)
	if canceled.State != "CANCELLED" || !canceled.RegisteredAt.Equal(a.RegisteredAt) {
		t.Fatal("cancellation did not bind first episode")
	}
	time.Sleep(2 * time.Millisecond)
	b := call("POST", "/registrations/conditional-v1", first, first, canceled.ID, canceled.RegisteredAt, 201)
	if b.ID != a.ID || !b.RegisteredAt.After(a.RegisteredAt) {
		t.Fatal("registration did not establish a new canonical episode")
	}
	call("POST", "/unregister/conditional-v1", first, first, a.ID, a.RegisteredAt, 409)
	call("POST", "/registrations/conditional-v1", first, first, a.ID, a.RegisteredAt, 409)
	call("POST", "/unregister/conditional-v1", foreign, first, b.ID, b.RegisteredAt, 403)
	read = call("GET", "/registration", first, first, "", empty, 200)
	if read.State != "REGISTERED" || !read.RegisteredAt.Equal(b.RegisteredAt) {
		t.Fatal("stale device changed current episode")
	}
	var notices int
	if err = store.db.QueryRowContext(ctx, `SELECT count(*) FROM notification_intents WHERE live_event_registration_id=$1::uuid AND purpose='LIVE_EVENT_REGISTERED'`, a.ID).Scan(&notices); err != nil || notices != 2 {
		t.Fatalf("duplicate/missing registration notices %d %v", notices, err)
	}
	call("POST", "/unregister/conditional-v1", first, first, b.ID, b.RegisteredAt, 200)
	call("GET", "/registration", foreign, foreign, "", empty, 404)
	// Legacy exact path remains compatible during mixed-client rollout.
	legacy := call("POST", "/registrations", first, "", "", empty, 201)
	call("POST", "/unregister/conditional-v1", first, first, legacy.ID, legacy.RegisteredAt, 200)
	if os.Getenv("APGIC_RUN_FREE_LIVE_REGISTRATION_BROWSER") == "1" || os.Getenv("APGIC_RUN_FREE_LIVE_REGISTRATION_NATIVE_ONLY") == "1" {
		server := httptest.NewServer(api)
		defer server.Close()
		script, e := filepath.Abs("../../../apps/web/e2e/free-live-registration-real.mjs")
		if e != nil {
			t.Fatal(e)
		}
		fixture, _ := json.Marshal(map[string]string{"event": event.ID, "identity": first, "cookie": sign(first).Name + "=" + sign(first).Value, "foreign_identity": foreign, "foreign_cookie": sign(foreign).Name + "=" + sign(foreign).Value})
		cmd := exec.Command("node", "--experimental-strip-types", script)
		cmd.Env = append(os.Environ(), "APGIC_FREE_LIVE_REGISTRATION_ORIGIN="+server.URL, "APGIC_FREE_LIVE_REGISTRATION_FIXTURE="+string(fixture))
		output, e := cmd.CombinedOutput()
		if e != nil {
			t.Fatalf("actual browser/native registration: %v\n%s", e, output)
		}
		t.Logf("%s", output)
	}
}
