package runtimepostgres

import (
	"context"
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

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/commerce"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/httpapi"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/instant"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/specialist"
)

// Existing Duty owner, real signed PostgreSQL. No booking, payment, room or
// provider action is needed to exercise a specialist's availability.
func TestInstantSignedPresenceNormalBrowser(t *testing.T) {
	dsn := os.Getenv("APGIC_SPECIALIST_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("isolated specialist PostgreSQL integration URL is not configured")
	}
	dsnURL, err := url.Parse(dsn)
	if err != nil || dsnURL.Hostname() != "127.0.0.1" || !strings.Contains(dsnURL.Path, "_test") && !strings.Contains(dsnURL.Path, "_ci") {
		t.Fatal("requires isolated loopback test database")
	}
	ctx := context.Background()
	store, err := Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	// The normal canonical onboarding route issues the synthetic owner
	// session; no alternative authority is introduced.
	key := []byte("isolated-duty-presence-signed-session-key-001")
	api := httpapi.New(httpapi.Options{Specialists: store, Instant: store, InstantEnabled: true, ClientSessionKey: key})
	begin := httptest.NewRequest("POST", "https://apgic.ru/v1/specialist/profile/session", nil)
	begin.Header.Set("Origin", "https://apgic.ru")
	w := httptest.NewRecorder()
	api.ServeHTTP(w, begin)
	var signed struct {
		IdentityID string `json:"identity_id"`
		Ready      bool   `json:"session_ready"`
	}
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &signed) != nil || !signed.Ready || signed.IdentityID == "" || len(w.Result().Cookies()) != 1 {
		t.Fatal("normal signed onboarding session unavailable")
	}
	specialistIdentityID := signed.IdentityID
	owner := specialistIdentityID
	c := w.Result().Cookies()[0]
	ownerCookie := c.Name + "=" + c.Value
	_, err = store.UpsertProfile(specialistIdentityID, "Тестовый проверенный специалист", "PSYCHOLOGIST")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.DeclareCapability(specialistIdentityID, "anxiety"); err != nil {
		t.Fatal(err)
	}
	profile, err := store.SubmitEvidence(specialistIdentityID, "anxiety", "DIPLOMA", "test-reviewed-document:live")
	if err != nil {
		t.Fatal(err)
	}
	if len(profile.Evidence) == 0 {
		t.Fatal("missing real evidence row")
	}
	if err := store.ReviewEvidence(profile.Evidence[0].ID, true, "reviewer:postgres-live-test"); err != nil {
		t.Fatal(err)
	}
	if err := store.ReviewProfile(specialistIdentityID, true, "reviewer:postgres-live-test"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.SavePublicDetails(context.Background(), specialistIdentityID, specialist.PublicDetails{Languages: []string{"ru", "en"}}); err != nil {
		t.Fatal(err)
	}
	if err := store.ReviewProfile(specialistIdentityID, true, "reviewer:postgres-live-test"); err != nil {
		t.Fatal(err)
	}
	published, err := store.Publish(specialistIdentityID, "anxiety")
	if err != nil || !published.Allowed {
		t.Fatalf("publish reviewed specialist: %#v, %v", published, err)
	}
	organization, err := store.CreateOrganization(specialistIdentityID, "Duty signed test organization")
	if err != nil {
		t.Fatal(err)
	}
	organization, err = store.CreateOrganizationDirection(specialistIdentityID, organization.ID, "Consultations", "CONSULTATION")
	if err != nil || len(organization.Directions) == 0 {
		t.Fatalf("create actual consultation direction: %#v, %v", organization, err)
	}
	product, err := store.CreateOrganizationProduct(specialistIdentityID, organization.ID, commerce.OrganizationProductDraft{
		Name:                  "Individual consultation",
		DirectionID:           organization.Directions[0].ID,
		CommercialOwnerRef:    "organization/" + organization.ID,
		AuthorRefs:            []string{"identity/" + specialistIdentityID},
		RevenueBeneficiaryRef: "identity/" + specialistIdentityID,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.PublishOrganizationProduct(specialistIdentityID, organization.ID, product.ID, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	offer, err := store.CreateBookableOffer(specialistIdentityID, product.ID, "anxiety", 190000)
	if err != nil {
		t.Fatal(err)
	}

	if err = store.SaveSchedulePolicy(ctx, specialistIdentityID, specialist.SchedulePolicy{Timezone: dutyFixtureTimezone(time.Now()), WorkingDays: 127, StartMinute: 0, EndMinute: 1440, MaxMeetings: 100}); err != nil {
		t.Fatal(err)
	}

	call := func(method, path, body, cookie string, want int) instant.Presence {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Cookie", cookie)
		w := httptest.NewRecorder()
		api.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s => %d (want %d): %s", method, path, w.Code, want, w.Body.String())
		}
		var p instant.Presence
		if want == http.StatusOK && json.Unmarshal(w.Body.Bytes(), &p) != nil {
			t.Fatal("invalid presence response")
		}
		return p
	}
	path := "/v1/instant/presence"
	before := call("GET", path, "", ownerCookie, 200)
	enabled := call("PUT", path, fmt.Sprintf(`{"offer_id":%q,"available":true}`, offer.ID), ownerCookie, 200)
	disabled := call("PUT", path, `{"offer_id":"","available":false}`, ownerCookie, 200)
	if before.State != "OFFLINE" || enabled.State != "AVAILABLE_NOW" || disabled.State != "OFFLINE" || disabled.Version != enabled.Version+1 || enabled.SpecialistIdentityID != owner || enabled.OfferID != offer.ID {
		t.Fatalf("presence readback %+v %+v %+v", before, enabled, disabled)
	}
	if got := call("GET", path, "", ownerCookie, 200); got.State != disabled.State || got.Version != disabled.Version || got.SpecialistIdentityID != owner {
		t.Fatal("normal owner canonical readback differs")
	}
	t.Log("SIGNED_DUTY_PRESENCE_NORMAL_READBACK_OK")
	if os.Getenv("APGIC_RUN_DUTY_PRESENCE_BROWSER") == "1" {
		server := httptest.NewServer(api)
		defer server.Close()
		payload, e := json.Marshal(map[string]string{"owner": owner, "cookie": ownerCookie, "offer": offer.ID})
		if e != nil {
			t.Fatal(e)
		}
		harness, e := filepath.Abs("../../../apps/web/e2e/instant-presence-real.mjs")
		if e != nil {
			t.Fatal(e)
		}
		runCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
		cmd := exec.CommandContext(runCtx, "node", harness)
		cmd.Env = append(os.Environ(), "APGIC_DUTY_PRESENCE_ORIGIN="+server.URL, "APGIC_DUTY_PRESENCE_FIXTURE="+string(payload))
		output, e := cmd.CombinedOutput()
		if e != nil {
			t.Fatalf("actual duty presence browser %v %s", e, output)
		}
		t.Logf("%s", output)
		final := call("GET", path, "", ownerCookie, 200)
		if final.State != "OFFLINE" || final.SpecialistIdentityID != owner {
			t.Fatalf("final owner presence %+v", final)
		}
	}
}
