package runtimepostgres

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/commerce"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/demand"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/httpapi"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/persistentid"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/specialist"
)

// A real specialist may publish several reviewed topics. Hundreds of calendar
// slots in the first must not hide another eligible paid service from either UI.
func TestPublicOfferListPerTopicFairnessPostgres(t *testing.T) {
	dsn := os.Getenv("APGIC_SPECIALIST_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("isolated specialist PostgreSQL integration URL is not configured")
	}
	ctx := context.Background()
	store, err := Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	id, err := persistentid.New()
	if err != nil {
		t.Fatal(err)
	}
	p, err := store.UpsertProfile(id, "Тест нескольких направлений", "PSYCHOLOGIST")
	if err != nil {
		t.Fatal(err)
	}
	for _, topic := range []string{"anxiety", "sleep"} {
		if _, err = store.DeclareCapability(id, topic); err != nil {
			t.Fatal(err)
		}
		profile, e := store.SubmitEvidence(id, topic, "DIPLOMA", "document:public-topic-fairness:"+topic)
		if e != nil {
			t.Fatal(e)
		}
		for _, evidence := range profile.Evidence {
			if evidence.Reference == "document:public-topic-fairness:"+topic {
				if err = store.ReviewEvidence(evidence.ID, true, "reviewer:topic-fairness"); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	if err = store.ReviewProfile(id, true, "reviewer:topic-fairness"); err != nil {
		t.Fatal(err)
	}
	for _, topic := range []string{"anxiety", "sleep"} {
		if result, e := store.Publish(id, topic); e != nil || !result.Allowed {
			t.Fatalf("publish %s: %#v %v", topic, result, e)
		}
	}
	org, err := store.CreateOrganization(id, "Topic fairness owner")
	if err != nil {
		t.Fatal(err)
	}
	org, err = store.CreateOrganizationDirection(id, org.ID, "Consultations", "CONSULTATION")
	if err != nil {
		t.Fatal(err)
	}
	product, err := store.CreateOrganizationProduct(id, org.ID, commerce.OrganizationProductDraft{Name: "Consultation", DirectionID: org.Directions[0].ID, CommercialOwnerRef: "organization/" + org.ID, AuthorRefs: []string{"identity/" + id}, RevenueBeneficiaryRef: "identity/" + id})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.PublishOrganizationProduct(id, org.ID, product.ID, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	a, err := store.CreateBookableOffer(id, product.ID, "anxiety", 190000)
	if err != nil {
		t.Fatal(err)
	}
	b, err := store.CreateBookableOffer(id, product.ID, "sleep", 240000)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now().UTC().Truncate(24*time.Hour).AddDate(0, 0, 2).Add(12 * time.Hour)
	for i := 0; i < 101; i++ {
		at := start.AddDate(0, 0, i)
		if _, err = store.AddBookableSlot(id, a.ID, at, at.Add(30*time.Minute)); err != nil {
			t.Fatal(err)
		}
	}
	second, err := store.AddBookableSlot(id, b.ID, start.Add(2*time.Hour), start.Add(150*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	service, err := demand.NewLiveServiceWithStoresAndSpecialists(nil, store, store, store)
	if err != nil {
		t.Fatal(err)
	}
	api := httpapi.New(httpapi.Options{Demand: service, Specialists: store, ClientSessionKey: []byte("isolated-market-fairness-only-key-00001")})
	call := func(method, path, body string, cookie *http.Cookie) *httptest.ResponseRecorder {
		t.Helper()
		w := httptest.NewRecorder()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		if cookie != nil {
			r.AddCookie(cookie)
		}
		api.ServeHTTP(w, r)
		return w
	}
	getOffers := func() []specialist.PublicBookableOffer {
		t.Helper()
		w := call(http.MethodGet, "/v1/specialists/"+p.ID+"/offers", "", nil)
		var data struct {
			Offers []specialist.PublicBookableOffer `json:"offers"`
		}
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &data) != nil {
			t.Fatalf("offers %d %s", w.Code, w.Body.String())
		}
		return data.Offers
	}
	offers := getOffers()
	if len(offers) != 2 || offers[0].ID != a.ID || len(offers[0].Slots) != 4 || offers[1].ID != b.ID || offers[1].PriceMinor != 240000 || len(offers[1].Slots) != 1 || offers[1].Slots[0].SlotID != second.ID {
		t.Fatalf("other topic hidden or incorrect: %#v", offers)
	}
	w := call(http.MethodPost, "/v1/help-intents", `{"free_text":"Тревога и сон"}`, nil)
	var intent demand.Intent
	if w.Code != 201 || json.Unmarshal(w.Body.Bytes(), &intent) != nil {
		t.Fatalf("intent %d %s", w.Code, w.Body.String())
	}
	var cookie *http.Cookie
	for _, c := range w.Result().Cookies() {
		if c.Name == "__Host-apgic_session" {
			cookie = c
		}
	}
	if cookie == nil {
		t.Fatal("missing signed session")
	}
	w = call(http.MethodPost, "/v1/help-intents/"+intent.ID+"/confirm", `{"topics":["anxiety","sleep"]}`, cookie)
	if w.Code != 200 {
		t.Fatalf("confirm %d %s", w.Code, w.Body.String())
	}
	w = call(http.MethodPost, "/v1/slot-holds", fmt.Sprintf(`{"help_intent_id":%q,"slot_id":%q}`, intent.ID, second.ID), cookie)
	var hold demand.Hold
	if w.Code != 201 || json.Unmarshal(w.Body.Bytes(), &hold) != nil || hold.ClientIdentityID != intent.ClientIdentityID || hold.SlotID != second.ID {
		t.Fatalf("second topic refused or incorrect hold %d %s", w.Code, w.Body.String())
	}
	offers = getOffers()
	if len(offers) != 1 || offers[0].ID != a.ID || len(offers[0].Slots) != 4 {
		t.Fatalf("held second topic remained public: %#v", offers)
	}
	if _, err = store.Unpublish(id, "anxiety"); err != nil {
		t.Fatal(err)
	}
	if _, err = store.Unpublish(id, "sleep"); err != nil {
		t.Fatal(err)
	}
	w = call(http.MethodGet, "/v1/specialists/"+p.ID+"/offers", "", nil)
	if w.Code != 404 {
		t.Fatalf("revocation still publicly offered %d %s", w.Code, w.Body.String())
	}
}
