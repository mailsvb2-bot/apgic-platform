package runtimepostgres

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/commerce"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/demand"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/httpapi"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/persistentid"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/specialist"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestExactSlotHoldPostgres(t *testing.T) {
	databaseURL := os.Getenv("APGIC_EXACT_SLOT_HOLD_TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("isolated PostgreSQL not configured")
	}
	store, err := Open(context.Background(), databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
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
	offer, err := store.CreateBookableOffer(specialistIdentityID, product.ID, "anxiety", 190000)
	if err != nil {
		t.Fatal(err)
	}
	tomorrow := time.Now().UTC().AddDate(0, 0, 1)
	start := time.Date(tomorrow.Year(), tomorrow.Month(), tomorrow.Day(), 10, 0, 0, 0, time.UTC)
	end := start.Add(50 * time.Minute)
	slot, err := store.AddBookableSlot(specialistIdentityID, offer.ID, start, end)
	if err != nil || slot.OfferID != offer.ID {
		t.Fatalf("persist real priced slot: %#v, err=%v", slot, err)
	}

	now := time.Now().UTC()
	service, err := demand.NewLiveServiceWithStoresAndSpecialists(func() time.Time { return now }, store, store, store)
	if err != nil {
		t.Fatal(err)
	}
	mustID := func() string {
		id, e := persistentid.New()
		if e != nil {
			t.Fatal(e)
		}
		return id
	}
	owner, foreign := mustID(), mustID()
	intentFor := func(actor string) string {
		i, e := service.CreateIntentForIdentity(actor, "мне тревожно")
		if e != nil {
			t.Fatal(e)
		}
		if _, e = service.ConfirmIntent(i.ID, []string{"anxiety"}, nil, nil); e != nil {
			t.Fatal(e)
		}
		return i.ID
	}
	intent, other := intentFor(owner), intentFor(foreign)
	sameOwnerOther := intentFor(owner)
	key := []byte("isolated-exact-slot-hold-session-key-00000001")
	sign := func(actor string) *http.Cookie {
		p := "v2." + base64.RawURLEncoding.EncodeToString([]byte(fmt.Sprintf("%s|%s|%d", actor, mustID(), time.Now().Add(time.Hour).Unix())))
		mac := hmac.New(sha256.New, key)
		mac.Write([]byte(p))
		return &http.Cookie{Name: "__Host-apgic_session", Value: p + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))}
	}
	api := httpapi.New(httpapi.Options{Demand: service, Specialists: store, ClientPersonal: store, ClientSessionKey: key})
	selection := demand.ExactHoldSelection{HelpIntentID: intent, SlotID: slot.ID, OfferID: offer.ID}
	if !demand.ValidExactHoldSelection(selection) {
		t.Fatalf("invalid canonical slot %v", selection)
	}
	base := "/v1/slot-holds/confirmed-request"
	call := func(method string, s demand.ExactHoldSelection, actor, identity string, extra func(*http.Request), status int) *httptest.ResponseRecorder {
		t.Helper()
		path, body := base, ""
		if method == "GET" {
			path += "?" + (url.Values{"help_intent_id": {s.HelpIntentID}, "slot_id": {s.SlotID}, "offer_id": {s.OfferID}}).Encode()
		} else {
			b, _ := json.Marshal(s)
			body = string(b)
		}
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.AddCookie(sign(actor))
		r.Header.Set("X-Booking-Identity", identity)
		r.Header.Set("Content-Type", "application/json")
		if extra != nil {
			extra(r)
		}
		w := httptest.NewRecorder()
		api.ServeHTTP(w, r)
		if w.Code != status || w.Header().Get("Cache-Control") != "private, no-store" {
			t.Fatalf("%s %s: got %d %s, expected %d", method, path, w.Code, w.Body.String(), status)
		}
		return w
	}
	count := func(expected int) {
		t.Helper()
		var n int
		if e := store.db.QueryRow("SELECT count(*) FROM booking_holds WHERE client_identity_id=$1", owner).Scan(&n); e != nil || n != expected {
			t.Fatalf("hold count %d want %d err %v", n, expected, e)
		}
	}
	call("GET", selection, owner, owner, nil, 404)
	count(0)
	wrong := selection
	wrong.OfferID = mustID()
	call("POST", wrong, owner, owner, nil, 409)
	count(0)
	call("POST", selection, owner, foreign, nil, 403)
	call("POST", selection, owner, owner, func(r *http.Request) { r.Header.Add("X-Booking-Identity", owner) }, 403)
	call("POST", selection, owner, owner, func(r *http.Request) {
		r.Header.Set("Sec-Fetch-Site", "cross-site")
		r.Header.Set("Origin", "https://foreign.invalid")
	}, 403)
	count(0)
	// Separate live service snapshots race the same signed exact selection.
	// Either process must read the one canonical active hold, never create a second.
	second, e := demand.NewLiveServiceWithStoresAndSpecialists(func() time.Time { return now }, store, store, store)
	if e != nil {
		t.Fatal(e)
	}
	contender := httpapi.New(httpapi.Options{Demand: second, Specialists: store, ClientPersonal: store, ClientSessionKey: key})
	results := make(chan *httptest.ResponseRecorder, 2)
	ready := make(chan struct{})
	for _, handler := range []http.Handler{api, contender} {
		requestBody, _ := json.Marshal(selection)
		r := httptest.NewRequest("POST", base, strings.NewReader(string(requestBody)))
		r.AddCookie(sign(owner))
		r.Header.Set("X-Booking-Identity", owner)
		r.Header.Set("Content-Type", "application/json")
		go func(h http.Handler, r *http.Request) {
			<-ready
			out := httptest.NewRecorder()
			h.ServeHTTP(out, r)
			results <- out
		}(handler, r)
	}
	close(ready)
	w, otherWrite := <-results, <-results
	if w.Code != 201 || otherWrite.Code != 201 {
		t.Fatalf("concurrent direct hold statuses %d %d, %s %s", w.Code, otherWrite.Code, w.Body.String(), otherWrite.Body.String())
	}
	var receipt demand.ExactHoldReceipt
	if e := json.Unmarshal(w.Body.Bytes(), &receipt); e != nil || receipt.ID == "" || receipt.HelpIntentID != intent || receipt.OfferID != offer.ID {
		t.Fatalf("receipt %+v err %v", receipt, e)
	}
	var concurrentReceipt demand.ExactHoldReceipt
	if e := json.Unmarshal(otherWrite.Body.Bytes(), &concurrentReceipt); e != nil || concurrentReceipt.ID != receipt.ID || concurrentReceipt.BookingID != receipt.BookingID {
		t.Fatalf("concurrent canonical receipt %+v %v", concurrentReceipt, e)
	}
	count(1)
	again, e := demand.NewLiveServiceWithStoresAndSpecialists(func() time.Time { return now }, store, store, store)
	if e != nil {
		t.Fatal(e)
	}
	api = httpapi.New(httpapi.Options{Demand: again, Specialists: store, ClientPersonal: store, ClientSessionKey: key})
	got := call("GET", selection, owner, owner, nil, 200)
	var recovered demand.ExactHoldReceipt
	if e := json.Unmarshal(got.Body.Bytes(), &recovered); e != nil || recovered.ID != receipt.ID || recovered.BookingID != receipt.BookingID {
		t.Fatalf("recovered %+v err %v", recovered, e)
	}
	call("GET", selection, foreign, foreign, nil, 404)
	wrong = selection
	wrong.HelpIntentID = other
	call("GET", wrong, owner, owner, nil, 404)
	wrong.HelpIntentID = sameOwnerOther
	call("GET", wrong, owner, owner, nil, 404)
	call("POST", wrong, owner, owner, nil, 409)
	count(1)
	now = receipt.ExpiresAt.Add(time.Second)
	call("GET", selection, owner, owner, nil, 409)
	var state string
	if e := store.db.QueryRow("SELECT state FROM booking_holds WHERE id=$1", receipt.ID).Scan(&state); e != nil || state != "ACTIVE" {
		t.Fatalf("read-only state %s err %v", state, e)
	}
	count(1)
	// Independently released hold must never be exposed as payable by recovery.
	now = time.Now().UTC()
	releasedSlot, e := store.AddBookableSlot(specialistIdentityID, offer.ID, start.Add(time.Hour), end.Add(time.Hour))
	if e != nil {
		t.Fatal(e)
	}
	releasedSelection := selection
	releasedSelection.SlotID = releasedSlot.ID
	w = call("POST", releasedSelection, owner, owner, nil, 201)
	var released demand.ExactHoldReceipt
	if e = json.Unmarshal(w.Body.Bytes(), &released); e != nil {
		t.Fatal(e)
	}
	preview, e := store.ReadClientReservationWithdrawal(context.Background(), owner, released.ID)
	if e != nil || !preview.CanWithdraw {
		t.Fatalf("withdraw preview %+v %v", preview, e)
	}
	if _, e = store.WithdrawClientReservation(context.Background(), owner, released.ID, preview.Revision); e != nil {
		t.Fatal(e)
	}
	call("GET", releasedSelection, owner, owner, nil, 409)
	count(2)
	var orders int
	if e = store.db.QueryRow("SELECT count(*) FROM orders o JOIN bookings b ON b.id=o.booking_id WHERE b.client_identity_id=$1", owner).Scan(&orders); e != nil || orders != 0 {
		t.Fatalf("reservation produced orders %d %v", orders, e)
	}
	t.Log("EXACT_SLOT_HOLD_SIGNED_PG_RECOVERY_PASS")
	if os.Getenv("APGIC_RUN_EXACT_SLOT_HOLD_BROWSER") == "1" {
		now = time.Now().UTC()
		fixture := map[string]string{"offer": offer.ID}
		for i, width := range []string{"390", "1440"} {
			startAt := start.Add(time.Duration(i+2) * time.Hour)
			available, e := store.AddBookableSlot(specialistIdentityID, offer.ID, startAt, startAt.Add(50*time.Minute))
			if e != nil {
				t.Fatal(e)
			}
			actor := mustID()
			intentFor(actor)
			c := sign(actor)
			fixture["owner"+width] = actor
			fixture["cookie"+width] = c.Name + "=" + c.Value
			fixture["slot"+width] = available.ID
		}
		next, e := demand.NewLiveServiceWithStoresAndSpecialists(nil, store, store, store)
		if e != nil {
			t.Fatal(e)
		}
		api = httpapi.New(httpapi.Options{Demand: next, Specialists: store, ClientPersonal: store, ClientSessionKey: key})
		server := httptest.NewServer(api)
		defer server.Close()
		data, _ := json.Marshal(fixture)
		harness, e := filepath.Abs("../../../apps/web/e2e/exact-slot-hold-real.mjs")
		if e != nil {
			t.Fatal(e)
		}
		ctx, stop := context.WithTimeout(context.Background(), 3*time.Minute)
		defer stop()
		command := exec.CommandContext(ctx, "node", harness)
		command.WaitDelay = 5 * time.Second
		command.Env = append(os.Environ(), "APGIC_EXACT_SLOT_HOLD_ORIGIN="+server.URL, "APGIC_EXACT_SLOT_HOLD_FIXTURE="+string(data))
		output, e := command.CombinedOutput()
		if e != nil {
			t.Fatalf("real exact hold browser %v %s", e, output)
		}
		t.Logf("%s", output)
		for _, width := range []string{"390", "1440"} {
			var n int
			if e := store.db.QueryRow("SELECT count(*) FROM booking_holds WHERE client_identity_id=$1", fixture["owner"+width]).Scan(&n); e != nil || n != 1 {
				t.Fatalf("browser duplicate hold %d %v", n, e)
			}
		}
	}
}
