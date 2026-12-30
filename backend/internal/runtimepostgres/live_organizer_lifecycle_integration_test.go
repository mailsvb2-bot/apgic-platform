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
	"sync/atomic"
	"testing"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/httpapi"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/liveevents"
)

// Uses only the in-process synthetic media adapter. The test verifies local
// event business state, not actual media session start, delivery or closure.
type organizerLifecycleMedia struct {
	liveEventJourneyMedia
	changes atomic.Int32
}

func (m *organizerLifecycleMedia) Change(_ context.Context, room liveevents.MediaRoom, target liveevents.State) error {
	if room.EventID == "" || room.ConferenceID == "" {
		return liveevents.ErrUnavailable
	}
	if target != liveevents.Published && target != liveevents.Live && target != liveevents.Completed && target != liveevents.Cancelled {
		return liveevents.ErrInvalid
	}
	m.changes.Add(1)
	return nil
}
func TestLiveOrganizerLifecycleLostAckPostgres(t *testing.T) {
	dsn := os.Getenv("APGIC_LIVE_ORGANIZER_LIFECYCLE_TEST_DATABASE_URL")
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
	owner, other, attendee := id(), id(), id()
	org, e := store.CreateOrganization(owner, "Synthetic lifecycle owner")
	if e != nil {
		t.Fatal(e)
	}
	foreign, e := store.CreateOrganization(other, "Synthetic other lifecycle owner")
	if e != nil {
		t.Fatal(e)
	}
	sql("INSERT INTO identities(id) VALUES($1::uuid)", attendee)
	now := time.Now().UTC()
	provider := id()
	sql("INSERT INTO connector_instances(id,capability_class,provider_kind,status,config_ref) VALUES($1::uuid,'COMMUNICATION_PROVIDER','CI_SFU','ACTIVE',$2)", provider, "ci/"+provider)
	create := func(title string, state liveevents.State, actor, orgID string) string {
		starts := now.Add(2 * time.Minute)
		if state == liveevents.Live {
			starts = now.Add(-time.Minute)
		}
		// Seed canonical drafts in their valid creation window; then advance owner.
		v, e := store.CreateLiveEvent(ctx, actor, orgID, id(), liveevents.DraftInput{Title: title, Format: liveevents.Group, StartsAt: starts, EndsAt: starts.Add(time.Hour), Capacity: 10, Currency: "RUB"}, now.Add(-10*time.Minute))
		if e != nil {
			t.Fatal(e)
		}
		if _, e = store.BindLiveMedia(ctx, actor, v.ID, liveevents.MediaRoom{EventID: v.ID, OrganizationID: orgID, ProviderInstanceID: provider, ConferenceID: "ci-room-" + id(), IntegrationID: "ci-int-" + id(), ProviderReadyAt: now.Add(-2 * time.Minute)}); e != nil {
			t.Fatal(e)
		}
		if state != liveevents.Draft {
			if _, e = store.ChangeLiveEvent(ctx, actor, v.ID, liveevents.Published, now.Add(-2*time.Minute)); e != nil {
				t.Fatal(e)
			}
		}
		if state == liveevents.Live {
			if _, e = store.ChangeLiveEvent(ctx, actor, v.ID, liveevents.Live, now); e != nil {
				t.Fatal(e)
			}
		}
		return v.ID
	}
	fixture := map[string]string{"org": org.ID, "otherOrg": foreign.ID, "ownerID": owner, "attendeeID": attendee}
	for _, width := range []string{"390", "1440"} {
		fixture["publish"+width] = create("Synthetic publish "+width, liveevents.Draft, owner, org.ID)
		fixture["start"+width] = create("Synthetic start "+width, liveevents.Published, owner, org.ID)
		fixture["complete"+width] = create("Synthetic complete "+width, liveevents.Live, owner, org.ID)
	}
	fixture["foreign"] = create("Synthetic foreign lifecycle", liveevents.Draft, other, foreign.ID)
	key := []byte(strings.Repeat("x", 40))
	sign := func(identity string) *http.Cookie {
		payload := "v2." + base64.RawURLEncoding.EncodeToString([]byte(fmt.Sprintf("%s|%s|%d", identity, id(), time.Now().Add(time.Hour).Unix())))
		mac := hmac.New(sha256.New, key)
		mac.Write([]byte(payload))
		return &http.Cookie{Name: "__Host-apgic_session", Value: payload + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))}
	}
	for name, actor := range map[string]string{"owner": owner, "other": other, "attendee": attendee} {
		c := sign(actor)
		fixture[name] = c.Name + "=" + c.Value
	}
	media := &organizerLifecycleMedia{}
	api := httpapi.New(httpapi.Options{LiveEventsEnabled: true, LiveEvents: store, LiveMedia: media, Organizations: store, ClientPersonal: store, ClientSessionKey: key, Now: func() time.Time { return now }})
	call := func(method, path, actor, expected, orgID string, want int) string {
		t.Helper()
		r := httptest.NewRequest(method, path, nil)
		r.AddCookie(sign(actor))
		if expected != "" {
			r.Header.Set("X-Live-Identity", expected)
		}
		if orgID != "" {
			r.Header.Set("X-Live-Organization", orgID)
		}
		w := httptest.NewRecorder()
		api.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s: %d != %d %.500s", method, path, w.Code, want, w.Body.String())
		}
		return w.Body.String()
	}
	exact := func(orgID, event string) string {
		return "/v1/organizations/" + orgID + "/live-events/owner-v1?limit=50&selected=" + event
	}
	call("GET", exact(org.ID, fixture["publish390"]), other, owner, org.ID, 403)
	call("GET", exact(org.ID, fixture["foreign"]), owner, owner, org.ID, 404)
	if os.Getenv("APGIC_RUN_LIVE_ORGANIZER_LIFECYCLE_BROWSER") != "1" {
		return
	}
	server := httptest.NewServer(api)
	defer server.Close()
	data, _ := json.Marshal(fixture)
	harness, e := filepath.Abs("../../../apps/web/e2e/live-organizer-lifecycle-real.mjs")
	if e != nil {
		t.Fatal(e)
	}
	runCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(runCtx, "node", harness)
	cmd.Env = append(os.Environ(), "APGIC_ORGANIZER_LIFECYCLE_ORIGIN="+server.URL, "APGIC_ORGANIZER_LIFECYCLE_FIXTURE="+string(data))
	output, e := cmd.CombinedOutput()
	if e != nil {
		t.Fatalf("real lifecycle journey %v %s", e, output)
	}
	t.Logf("%s", output)
	if media.changes.Load() != 8 {
		t.Fatalf("expected 8 explicit synthetic lifecycle changes, got %d", media.changes.Load())
	}
	for _, width := range []string{"390", "1440"} {
		for name, target := range map[string]liveevents.State{"publish": liveevents.Cancelled, "start": liveevents.Live, "complete": liveevents.Completed} {
			event, e := store.LiveEvent(ctx, fixture[name+width], owner)
			if e != nil || event.State != target {
				t.Fatalf("canonical %s %s: %v %v", name, width, event.State, e)
			}
		}
		for name, types := range map[string][]string{"publish": {"live_event.published", "live_event.cancelled"}, "start": {"live_event.live"}, "complete": {"live_event.completed"}} {
			for _, kind := range types {
				var count int
				if e := store.db.QueryRowContext(ctx, "SELECT count(*) FROM outbox_events WHERE aggregate_ref=$1 AND event_type=$2", "live_event/"+fixture[name+width], kind).Scan(&count); e != nil || count != 1 {
					t.Fatalf("expected one canonical %s event for %s: %d %v", kind, name+width, count, e)
				}
			}
		}
		reg := call("GET", "/v1/live-events/"+fixture["publish"+width]+"/registration", attendee, attendee, "", 200)
		if !strings.Contains(reg, "\"event_state\":\"CANCELLED\"") {
			t.Fatal("cancelled event absent from attendee registration")
		}
	}
}
