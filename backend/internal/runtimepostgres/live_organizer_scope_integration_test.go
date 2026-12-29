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
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/httpapi"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/liveevents"
)

func TestLiveOrganizerAuthorityJourneyPostgres(t *testing.T) {
	dsn := os.Getenv("APGIC_LIVE_ORGANIZER_TEST_DATABASE_URL")
	if dsn == "" {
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
	org, e := store.CreateOrganization(owner, "Organizer synthetic A")
	if e != nil {
		t.Fatal(e)
	}
	second, e := store.CreateOrganization(owner, "Organizer synthetic B")
	if e != nil {
		t.Fatal(e)
	}
	foreign, e := store.CreateOrganization(other, "Organizer synthetic C")
	if e != nil {
		t.Fatal(e)
	}
	sql(`INSERT INTO identities(id) VALUES($1::uuid)`, attendee)
	sql(`INSERT INTO organization_memberships(organization_id,identity_id,status) VALUES($1::uuid,$2::uuid,'ACTIVE')`, org.ID, attendee)
	now := time.Now().UTC()
	draftBody := func(title string) liveevents.DraftInput {
		return liveevents.DraftInput{Title: title, Format: liveevents.Group, StartsAt: now.Add(10 * time.Minute), EndsAt: now.Add(time.Hour), Capacity: 10, Currency: "RUB"}
	}
	create := func(actor, orgID, title string) liveevents.Event {
		v, e := store.CreateLiveEvent(ctx, actor, orgID, id(), draftBody(title), now)
		if e != nil {
			t.Fatal(e)
		}
		return v
	}
	event := create(owner, org.ID, "Private organizer event A")
	draft := create(owner, org.ID, "Private organizer draft")
	secondEvent := create(owner, second.ID, "Private organizer event B")
	foreignEvent := create(other, foreign.ID, "Private organizer event C")
	provider := id()
	sql(`INSERT INTO connector_instances(id,capability_class,provider_kind,status,config_ref) VALUES($1::uuid,'COMMUNICATION_PROVIDER','CI_SFU','ACTIVE',$2)`, provider, "ci/"+provider)
	room := liveevents.MediaRoom{EventID: event.ID, OrganizationID: org.ID, ProviderInstanceID: provider, ConferenceID: "ci-room-" + id(), IntegrationID: "ci-int-" + id(), ProviderReadyAt: now}
	if _, err = store.BindLiveMedia(ctx, owner, event.ID, room); err != nil {
		t.Fatal(err)
	}
	if _, err = store.ChangeLiveEvent(ctx, owner, event.ID, liveevents.Published, now); err != nil {
		t.Fatal(err)
	}
	if _, err = store.RegisterLiveEvent(ctx, attendee, event.ID, now); err != nil {
		t.Fatal(err)
	}
	emptyRoom := liveevents.MediaRoom{EventID: secondEvent.ID, OrganizationID: second.ID, ProviderInstanceID: provider, ConferenceID: "ci-room-" + id(), IntegrationID: "ci-int-" + id(), ProviderReadyAt: now}
	if _, err = store.BindLiveMedia(ctx, owner, secondEvent.ID, emptyRoom); err != nil {
		t.Fatal(err)
	}
	if _, err = store.ChangeLiveEvent(ctx, owner, secondEvent.ID, liveevents.Published, now); err != nil {
		t.Fatal(err)
	}

	key := []byte(strings.Repeat("x", 40))
	sign := func(identity string) *http.Cookie {
		payload := "v2." + base64.RawURLEncoding.EncodeToString([]byte(fmt.Sprintf("%s|%s|%d", identity, id(), time.Now().Add(time.Hour).Unix())))
		mac := hmac.New(sha256.New, key)
		mac.Write([]byte(payload))
		return &http.Cookie{Name: "__Host-apgic_session", Value: payload + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))}
	}
	media := &liveEventJourneyMedia{}
	api := httpapi.New(httpapi.Options{LiveEventsEnabled: true, LiveEvents: store, LiveMedia: media, Organizations: store, ClientPersonal: store, ClientSessionKey: key})
	listPath := func(orgID string) string { return "/v1/organizations/" + orgID + "/live-events/owner-v1" }
	eventPath := func(eventID, action string) string { return "/v1/live-events/" + eventID + "/" + action + "/owner-v1" }
	attendancePath := func(orgID, eventID string) string {
		return "/v1/organizations/" + orgID + "/live-events/" + eventID + "/attendance/owner-v1"
	}
	call := func(method, path, actor, expected, orgID string, body []byte, idem string, want int) string {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(string(body)))
		r.AddCookie(sign(actor))
		if expected != "" {
			r.Header.Set("X-Live-Identity", expected)
		}
		if orgID != "" {
			r.Header.Set("X-Live-Organization", orgID)
		}
		r.Header.Set("Content-Type", "application/json")
		if idem != "" {
			r.Header.Set("Idempotency-Key", idem)
		}
		w := httptest.NewRecorder()
		api.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s: %d != %d %.500s", method, path, w.Code, want, w.Body.String())
		}
		return w.Body.String()
	}
	page := call("GET", listPath(org.ID), owner, "", org.ID, nil, "", 200)
	if !strings.Contains(page, owner) || !strings.Contains(page, draft.ID) || strings.Contains(page, secondEvent.ID) || strings.Contains(page, attendee) {
		t.Fatal("owner page scope mismatch")
	}
	call("GET", listPath(org.ID), other, "", org.ID, nil, "", 403)
	call("GET", listPath(org.ID), attendee, "", org.ID, nil, "", 403)
	call("GET", listPath(org.ID), other, owner, org.ID, nil, "", 403)
	if r := call("GET", eventPath(event.ID, "participants"), owner, owner, org.ID, nil, "", 200); !strings.Contains(r, attendee) {
		t.Fatal("canonical roster absent")
	}
	if result := call("GET", eventPath(secondEvent.ID, "participants"), owner, owner, second.ID, nil, "", 200); !strings.Contains(result, `"identities":[]`) {
		t.Fatal("empty confirmed roster must be an array")
	}
	call("GET", eventPath(event.ID, "participants"), owner, "", org.ID, nil, "", 403)
	call("GET", eventPath(event.ID, "participants"), owner, owner, second.ID, nil, "", 403)
	call("GET", attendancePath(org.ID, event.ID), owner, owner, org.ID, nil, "", 200)
	call("GET", attendancePath(org.ID, event.ID), other, owner, org.ID, nil, "", 403)
	if grant := call("POST", eventPath(event.ID, "join"), owner, owner, org.ID, nil, "", 200); !strings.Contains(grant, `"role":"host"`) {
		t.Fatal("host grant not confirmed")
	}
	baselineJoins := media.joins.Load()
	call("POST", eventPath(event.ID, "join"), attendee, attendee, org.ID, nil, "", 403)
	call("POST", eventPath(event.ID, "join"), owner, owner, second.ID, nil, "", 403)
	if media.joins.Load() != baselineJoins {
		t.Fatal("wrong owner scope reached synthetic provider")
	}
	body, _ := json.Marshal(draftBody("Idempotent organizer draft"))
	mutationKey := id()
	call("POST", listPath(org.ID), owner, "", org.ID, body, mutationKey, 403)
	call("POST", listPath(org.ID), other, owner, org.ID, body, mutationKey, 403)
	a := call("POST", listPath(org.ID), owner, owner, org.ID, body, mutationKey, 201)
	b := call("POST", listPath(org.ID), owner, owner, org.ID, body, mutationKey, 201)
	var first, replayed liveevents.Event
	if json.Unmarshal([]byte(a), &first) != nil || json.Unmarshal([]byte(b), &replayed) != nil || first.ID != replayed.ID {
		t.Fatal("draft replay was not exact")
	}
	// Optional real browser runs only against this synthetic local API, no media calls outside it.
	if os.Getenv("APGIC_RUN_LIVE_ORGANIZER_BROWSER") == "1" {
		server := httptest.NewServer(api)
		defer server.Close()
		signed := func(identity string) string { c := sign(identity); return c.Name + "=" + c.Value }
		fixture, _ := json.Marshal(map[string]string{"owner": signed(owner), "other": signed(other), "ownerID": owner, "otherID": other, "org": org.ID, "secondOrg": second.ID, "foreignOrg": foreign.ID, "event": event.ID, "secondEvent": secondEvent.ID, "foreignEvent": foreignEvent.ID, "attendee": attendee})
		harness, e := filepath.Abs("../../../apps/web/e2e/live-organizer-scope-real.mjs")
		if e != nil {
			t.Fatal(e)
		}
		runCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
		cmd := exec.CommandContext(runCtx, "node", harness)
		cmd.Env = append(os.Environ(), "APGIC_LIVE_ORGANIZER_ORIGIN="+server.URL, "APGIC_LIVE_ORGANIZER_FIXTURE="+string(fixture))
		output, e := cmd.CombinedOutput()
		if e != nil {
			t.Fatalf("real organizer journey %v %s", e, output)
		}
		t.Logf("%s", output)
	}
	// Synthetic policy transition: existing owner, membership and cookie remain,
	// but the canonical account restriction immediately denies every path.
	sql(`INSERT INTO platform_account_restrictions(identity_id,restricted_by) VALUES($1::uuid,$2::uuid)`, owner, other)
	call("GET", listPath(org.ID), owner, owner, org.ID, nil, "", 403)
	call("GET", "/v1/organizations/"+org.ID+"/live-events", owner, "", "", nil, "", 403)
	call("GET", attendancePath(org.ID, event.ID), owner, owner, org.ID, nil, "", 403)
	call("GET", eventPath(event.ID, "participants"), owner, owner, org.ID, nil, "", 403)
	call("POST", eventPath(event.ID, "prepare-media"), owner, owner, org.ID, nil, "", 403)
	call("POST", eventPath(event.ID, "join"), owner, owner, org.ID, nil, "", 404)
	call("POST", eventPath(event.ID, "attendance/sync"), owner, owner, org.ID, nil, "", 403)
	call("POST", eventPath(event.ID, "moderate"), owner, owner, org.ID, []byte(`{"identity_id":"`+attendee+`","action":"mute"}`), "", 403)
	call("POST", listPath(org.ID), owner, owner, org.ID, body, mutationKey, 403)
	call("POST", eventPath(draft.ID, "cancel"), owner, owner, org.ID, nil, "", 404)
	if _, err = store.ChangeLiveEvent(ctx, owner, draft.ID, liveevents.Cancelled, now); err != liveevents.ErrForbidden {
		t.Fatalf("restricted canonical mutation: %v", err)
	}
	// Other signed owner remains independent, and unrelated public metadata remains public.
	call("GET", listPath(foreign.ID), other, other, foreign.ID, nil, "", 200)
	if r := call("GET", "/v1/live-events/"+event.ID, other, "", "", nil, "", 200); strings.Contains(r, attendee) || strings.Contains(r, owner) {
		t.Fatal("public event leaked private identities")
	}
	// Reconfirmed synthetic deletion does not leave dormant organizer powers.
	deletion := id()
	sql(`INSERT INTO delete_account_requests(id,identity_id,source_surface,state,created_at,updated_at) VALUES($1::uuid,$2::uuid,'WEB','REQUESTED',now(),now())`, deletion, other)
	sql(`UPDATE delete_account_requests SET state='IDENTITY_RECONFIRMED',reconfirmed_at=now(),reconfirmation_method='VERIFIED_TOTP',reconfirmation_session_ref='session:ci-verified-factor-evidence',updated_at=now()+interval '1 second' WHERE id=$1::uuid`, deletion)
	call("GET", listPath(foreign.ID), other, other, foreign.ID, nil, "", 403)
	call("GET", attendancePath(foreign.ID, foreignEvent.ID), other, other, foreign.ID, nil, "", 403)
	if _, err = store.LiveMediaSetupEvent(ctx, other, foreignEvent.ID); err != liveevents.ErrForbidden {
		t.Fatalf("deletion scope retained media setup: %v", err)
	}
	if _, err = store.ChangeLiveEvent(ctx, other, foreignEvent.ID, liveevents.Cancelled, now); err != liveevents.ErrForbidden {
		t.Fatalf("deletion scope retained lifecycle mutation: %v", err)
	}

}
