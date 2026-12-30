package runtimepostgres

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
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
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/demand"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/httpapi"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/persistentid"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/specialist"
)

// Only synthetic unpaid reservations; no checkout/provider calls or captures.
func TestSpecificWaitlistAcceptanceRecoveryPostgres(t *testing.T) {
	dsn := os.Getenv("APGIC_SPECIALIST_TEST_DATABASE_URL")
	u, e := url.Parse(dsn)
	if e != nil || u.Hostname() != "127.0.0.1" || !strings.Contains(u.Path, "test") {
		t.Skip("requires isolated loopback synthetic PostgreSQL")
	}
	store, err := Open(context.Background(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	specialistIdentityID, err := persistentid.New()
	if err != nil {
		t.Fatal(err)
	}
	created, err := store.UpsertProfile(specialistIdentityID, "Тестовый проверенный специалист", "PSYCHOLOGIST")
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
	organization, err := store.CreateOrganization(specialistIdentityID, "Live-priced specialist organization")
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
	if _, err := store.CreateBookableOffer(specialistIdentityID, product.ID, "anxiety", 190000); !errors.Is(err, specialist.ErrOfferNotAuthorized) {
		// Draft Product is not authorized for payable offer.
		t.Fatalf("draft product accepted for live offer: %v", err)
	}
	if _, err := store.PublishOrganizationProduct(specialistIdentityID, organization.ID, product.ID, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	offer, err := store.CreateBookableOffer(specialistIdentityID, product.ID, "anxiety", 190000)
	if err != nil {
		t.Fatal(err)
	}

	_ = created
	tomorrow := time.Now().UTC().AddDate(0, 0, 1)
	base := time.Date(tomorrow.Year(), tomorrow.Month(), tomorrow.Day(), 10, 0, 0, 0, time.UTC)
	slots := []specialist.BookableSlot{}
	for i := 0; i < 4; i++ {
		slot, e := store.AddBookableSlot(specialistIdentityID, offer.ID, base.Add(time.Duration(i)*time.Hour), base.Add(time.Duration(i)*time.Hour+40*time.Minute))
		if e != nil {
			t.Fatal(e)
		}
		slots = append(slots, slot)
	}
	service, e := demand.NewLiveServiceWithStoresAndSpecialists(nil, store, store, store)
	if e != nil {
		t.Fatal(e)
	}
	key := []byte(strings.Repeat("x", 48))
	sign := func(actor string) *http.Cookie {
		t.Helper()
		session, err := persistentid.New()
		if err != nil {
			t.Fatal(err)
		}
		payload := "v2." + base64.RawURLEncoding.EncodeToString([]byte(fmt.Sprintf("%s|%s|%d", actor, session, time.Now().Add(time.Hour).Unix())))
		mac := hmac.New(sha256.New, key)
		mac.Write([]byte(payload))
		return &http.Cookie{Name: "__Host-apgic_session", Value: payload + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))}
	}

	api := httpapi.New(httpapi.Options{Demand: service, Specialists: store, ClientPersonal: store, ClientSessionKey: key})
	type scenario struct {
		OwnerID string `json:"ownerID"`
		Cookie  string `json:"cookie"`
		Wait    string `json:"wait"`
		Slot    string `json:"slot"`
	}
	makeScenario := func(slot specialist.BookableSlot) scenario {
		t.Helper()
		actor, e := persistentid.New()
		if e != nil {
			t.Fatal(e)
		}
		intent, e := service.CreateIntentForIdentity(actor, "Synthetic consultation")
		if e != nil {
			t.Fatal(e)
		}
		if _, e = service.ConfirmIntent(intent.ID, []string{"anxiety"}, nil, nil); e != nil {
			t.Fatal(e)
		}
		wait, e := service.JoinWaitlist(context.Background(), actor, demand.WaitRequest{IntentID: intent.ID, Mode: demand.WaitSpecific, SpecialistID: created.ID, Before: slots[len(slots)-1].EndsAt.Add(time.Hour)})
		if e != nil {
			t.Fatal(e)
		}
		cookie := sign(actor)
		return scenario{OwnerID: actor, Cookie: cookie.Name + "=" + cookie.Value, Wait: wait.ID, Slot: slot.ID}
	}
	call := func(who scenario, actor, verb, path, body string, want int) []byte {
		t.Helper()
		r := httptest.NewRequest(verb, "https://localhost"+path, strings.NewReader(body))
		r.Header.Set("Cookie", who.Cookie)
		r.Header.Set("X-Waitlist-Identity", actor)
		w := httptest.NewRecorder()
		api.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s => %d want %d %s", verb, path, w.Code, want, w.Body.String())
		}
		return w.Body.Bytes()
	}
	first := makeScenario(slots[0])
	foreign := makeScenario(slots[1])
	acceptPath := "/v1/client/waitlist/" + first.Wait + "/accept"
	body := fmt.Sprintf(`{"slot_id":"%s"}`, first.Slot)
	call(foreign, first.OwnerID, "POST", acceptPath, body, 403)
	// Transport loses the successful POST body, independent signed GET proves exact existing hold.
	call(first, first.OwnerID, "POST", acceptPath, body, 201)
	var page struct {
		IdentityID string            `json:"identity_id"`
		Entries    []demand.WaitView `json:"entries"`
	}
	if json.Unmarshal(call(first, first.OwnerID, "GET", "/v1/client/waitlist", "", 200), &page) != nil || page.IdentityID != first.OwnerID || len(page.Entries) != 1 || page.Entries[0].Request.ID != first.Wait || page.Entries[0].Hold == nil || page.Entries[0].Hold.SlotID != first.Slot {
		t.Fatalf("missing exact reservation %+v", page)
	}
	var count int
	if e = store.db.QueryRow("SELECT count(*) FROM booking_holds WHERE client_identity_id=$1::uuid", first.OwnerID).Scan(&count); e != nil || count != 1 {
		t.Fatalf("duplicate hold %d %v", count, e)
	}
	if os.Getenv("APGIC_RUN_WAITLIST_ACCEPTANCE_BROWSER") == "1" || os.Getenv("APGIC_RUN_WAITLIST_ACCEPTANCE_NATIVE") == "1" {
		native := foreign
		mobile := makeScenario(slots[2])
		desktop := makeScenario(slots[3])
		server := httptest.NewServer(api)
		defer server.Close()
		payload, _ := json.Marshal(map[string]any{"native": native, "mobile": mobile, "desktop": desktop, "foreign": first})
		harness, e := filepath.Abs("../../../apps/web/e2e/waitlist-acceptance-recovery-real.mjs")
		if e != nil {
			t.Fatal(e)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		cmd := exec.CommandContext(ctx, "node", harness)
		cmd.Env = append(os.Environ(), "APGIC_WAITLIST_ACCEPTANCE_ORIGIN="+server.URL, "APGIC_WAITLIST_ACCEPTANCE_FIXTURE="+string(payload))
		out, e := cmd.CombinedOutput()
		if e != nil {
			t.Fatalf("actual waitlist lost ACK journey: %v %s", e, out)
		}
		t.Logf("%s", out)
		scenarios := []scenario{native}
		if os.Getenv("APGIC_RUN_WAITLIST_ACCEPTANCE_BROWSER") == "1" {
			scenarios = append(scenarios, mobile, desktop)
		}
		for _, s := range scenarios {
			var holds, orders int
			if e = store.db.QueryRow("SELECT (SELECT count(*) FROM booking_holds WHERE client_identity_id=$1::uuid),(SELECT count(*) FROM orders o JOIN bookings b ON b.id=o.booking_id WHERE b.client_identity_id=$1::uuid)", s.OwnerID).Scan(&holds, &orders); e != nil || holds != 1 || orders != 0 {
				t.Fatalf("duplicate hold/payment evidence %d/%d %v", holds, orders, e)
			}
		}
	}
}
