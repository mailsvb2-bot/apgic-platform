package runtimepostgres

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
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
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/httpapi"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/persistentid"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/specialist"
)

func TestSpecialistOfferRecoveryPostgres(t *testing.T) {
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
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	specialistIdentityID, err := persistentid.New()
	if err != nil {
		t.Fatal(err)
	}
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

	cookie := sign(specialistIdentityID)
	foreign, _ := persistentid.New()
	api := httpapi.New(httpapi.Options{Specialists: store, ClientPersonal: store, OrganizationAuth: store, Organizations: store, ProductOwnership: store, Products: store, ClientSessionKey: key})
	call := func(who *http.Cookie, expected, verb, path, body, requestID string, want int) []byte {
		t.Helper()
		r := httptest.NewRequest(verb, "https://localhost"+path, strings.NewReader(body))
		r.AddCookie(who)
		r.Header.Set("X-Specialist-Schedule-Identity", expected)
		r.Header.Set("Idempotency-Key", requestID)
		w := httptest.NewRecorder()
		api.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s => %d want %d %s", verb, path, w.Code, want, w.Body.String())
		}
		return w.Body.Bytes()
	}
	path := "/v1/specialist/offers"
	// First commit succeeds yet legacy retry conflicts; recover by exact command only.
	body := fmt.Sprintf(`{"product_id":"%s","topic_id":"anxiety","price_minor":190000}`, product.ID)
	var legacy specialist.BookableOffer
	if json.Unmarshal(call(cookie, specialistIdentityID, "POST", path, body, "", 201), &legacy) != nil || legacy.ID == "" {
		t.Fatal("missing legacy offer")
	}
	call(cookie, specialistIdentityID, "POST", path, body, "", 400)
	call(cookie, specialistIdentityID, "POST", path+"/"+legacy.ID+"/pause", "", "", 200)
	requestID, _ := persistentid.New()
	call(cookie, specialistIdentityID, "POST", path+"/confirmed-owner", body, requestID, 201)
	var first specialist.BookableOffer
	var receipt struct {
		IdentityID string                   `json:"identity_id"`
		Offer      specialist.BookableOffer `json:"offer"`
	}
	if json.Unmarshal(call(cookie, specialistIdentityID, "GET", path+"/confirmed-owner?request_id="+requestID, "", "", 200), &receipt) != nil || receipt.IdentityID != specialistIdentityID || receipt.Offer.State != "ACTIVE" || receipt.Offer.PriceMinor != 190000 {
		t.Fatalf("bad receipt %+v", receipt)
	}
	first = receipt.Offer
	call(cookie, specialistIdentityID, "POST", path+"/confirmed-owner", body, requestID, 201)
	call(cookie, specialistIdentityID, "POST", path+"/confirmed-owner", strings.Replace(body, "190000", "200000", 1), requestID, 409)
	call(sign(foreign), specialistIdentityID, "GET", path+"/confirmed-owner?request_id="+requestID, "", "", 403)
	call(cookie, specialistIdentityID, "POST", path+"/"+first.ID+"/pause/confirmed-owner", "{}", "", 200)
	call(cookie, specialistIdentityID, "GET", path+"/"+first.ID+"/confirmed-owner", "", "", 200)
	call(cookie, specialistIdentityID, "POST", path+"/confirmed-owner", body, requestID, 201)
	var n int
	if e = db.QueryRow("SELECT count(*) FROM specialist_bookable_offers WHERE specialist_identity_id=$1::uuid", specialistIdentityID).Scan(&n); e != nil || n != 2 {
		t.Fatalf("duplicate offer %d %v", n, e)
	}
	if os.Getenv("APGIC_RUN_SPECIALIST_OFFER_BROWSER") == "1" {
		policy := specialist.SchedulePolicy{Timezone: "Europe/Moscow", WorkingDays: 127, StartMinute: 540, EndMinute: 1080, MaxMeetings: 6}
		if e = store.SaveSchedulePolicy(context.Background(), specialistIdentityID, policy); e != nil {
			t.Fatal(e)
		}
		server := httptest.NewServer(api)
		defer server.Close()
		zone, e := time.LoadLocation("Europe/Moscow")
		if e != nil {
			t.Fatal(e)
		}
		tomorrow := time.Now().In(zone).AddDate(0, 0, 1)
		day := time.Date(tomorrow.Year(), tomorrow.Month(), tomorrow.Day(), 10, 0, 0, 0, zone)
		payload, _ := json.Marshal(map[string]string{"owner": cookie.Name + "=" + cookie.Value, "ownerID": specialistIdentityID, "foreign": sign(foreign).String(), "product": product.ID, "profile": profile.ID, "phoneStart": day.Format("2006-01-02T15:04"), "desktopStart": day.Add(2 * time.Hour).Format("2006-01-02T15:04")})
		harness, e := filepath.Abs("../../../apps/web/e2e/specialist-offer-recovery-real.mjs")
		if e != nil {
			t.Fatal(e)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		cmd := exec.CommandContext(ctx, "node", harness)
		cmd.Env = append(os.Environ(), "APGIC_SPECIALIST_OFFER_ORIGIN="+server.URL, "APGIC_SPECIALIST_OFFER_FIXTURE="+string(payload))
		out, e := cmd.CombinedOutput()
		if e != nil {
			t.Fatalf("real specialist offer browser %v %s", e, out)
		}
		t.Logf("%s", out)
		if e = db.QueryRow("SELECT count(*) FROM specialist_bookable_offers WHERE specialist_identity_id=$1::uuid", specialistIdentityID).Scan(&n); e != nil || n != 4 {
			t.Fatalf("browser duplicate offer %d %v", n, e)
		}
		if e = db.QueryRow("SELECT count(*) FROM booking_slots WHERE specialist_identity_id=$1::uuid", specialistIdentityID).Scan(&n); e != nil || n != 2 {
			t.Fatalf("browser duplicate slots %d %v", n, e)
		}
	}

}
