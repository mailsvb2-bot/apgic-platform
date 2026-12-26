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
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/commerce"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/httpapi"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/liveevents"
)

func TestLiveEventSeatReservationAndCanonicalOrderPostgres(t *testing.T) {
	dsn := os.Getenv("APGIC_LIVE_COMMERCIAL_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("requires isolated migrated database")
	}
	t.Setenv("APGIC_LIVE_PAID_RESERVATION_ENABLED", "true")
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
	exec := func(q string, args ...any) {
		if _, e := store.db.ExecContext(ctx, q, args...); e != nil {
			t.Fatal(e)
		}
	}
	owner, first, second, third := id(), id(), id(), id()
	org, e := store.CreateOrganization(owner, "Reservation-only event owner")
	if e != nil {
		t.Fatal(e)
	}
	org, e = store.CreateOrganizationDirection(owner, org.ID, "Webinars", "WEBINAR")
	if e != nil {
		t.Fatal(e)
	}
	product, e := store.CreateOrganizationProduct(owner, org.ID, commerce.OrganizationProductDraft{Name: "Reservation fixture", DirectionID: org.Directions[0].ID, CommercialOwnerRef: "organization/" + org.ID, AuthorRefs: []string{"identity/" + owner}, RevenueBeneficiaryRef: "identity/" + owner})
	if e != nil {
		t.Fatal(e)
	}
	now := time.Now().UTC()
	if _, e = store.PublishOrganizationProduct(owner, org.ID, product.ID, now); e != nil {
		t.Fatal(e)
	}
	event, e := store.CreateLiveEvent(ctx, owner, org.ID, id(), liveevents.DraftInput{Title: "Reservation-only group", Format: liveevents.Group, StartsAt: now.Add(time.Hour), EndsAt: now.Add(2 * time.Hour), Capacity: 2, PriceMinor: 55000, Currency: "RUB", ProductID: product.ID}, now)
	if e != nil {
		t.Fatal(e)
	}
	key := []byte(strings.Repeat("x", 40))
	sign := func(identity string) *http.Cookie {
		payload := "v2." + base64.RawURLEncoding.EncodeToString([]byte(fmt.Sprintf("%s|%s|%d", identity, id(), time.Now().Add(time.Hour).Unix())))
		mac := hmac.New(sha256.New, key)
		mac.Write([]byte(payload))
		return &http.Cookie{Name: "__Host-apgic_session", Value: payload + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))}
	}
	api := httpapi.New(httpapi.Options{LiveEventsEnabled: true, LiveEvents: store, ClientSessionKey: key})
	path := "/v1/live-events/" + event.ID
	call := func(method, suffix, identity, idem string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path+suffix, nil)
		if identity != "" {
			r.AddCookie(sign(identity))
		}
		if idem != "" {
			r.Header.Set("Idempotency-Key", idem)
		}
		w := httptest.NewRecorder()
		api.ServeHTTP(w, r)
		return w
	}
	if r := call("POST", "/seat-hold", first, id()); r.Code != 404 {
		t.Fatalf("private draft reservation exposed %d %s", r.Code, r.Body.String())
	}
	if r := call("POST", "/enable-reservation-only", first, ""); r.Code != 403 {
		t.Fatalf("foreign release %d %s", r.Code, r.Body.String())
	}
	if r := call("POST", "/enable-reservation-only", owner, ""); r.Code != 200 {
		t.Fatalf("owner release %d %s", r.Code, r.Body.String())
	}
	provider := id()
	exec(`INSERT INTO connector_instances(id,capability_class,provider_kind,status,config_ref) VALUES($1::uuid,'COMMUNICATION_PROVIDER','CI_SFU','ACTIVE',$2)`, provider, "ci/"+provider)
	if _, e = store.BindLiveMedia(ctx, owner, event.ID, liveevents.MediaRoom{EventID: event.ID, OrganizationID: org.ID, ProviderInstanceID: provider, ConferenceID: "ci-room-" + id(), IntegrationID: "ci-int-" + id(), ProviderReadyAt: now}); e != nil {
		t.Fatal(e)
	}
	if _, e = store.ChangeLiveEvent(ctx, owner, event.ID, liveevents.Published, now); e != nil {
		t.Fatal(e)
	}
	if r := call("POST", "/registrations", first, ""); r.Code != 503 {
		t.Fatalf("free registration leaked %d %s", r.Code, r.Body.String())
	}
	if r := call("POST", "/seat-hold", "", ""); r.Code != 401 {
		t.Fatalf("anonymous hold %d", r.Code)
	}
	requestKey := id()
	r := call("POST", "/seat-hold", first, requestKey)
	var hold liveevents.SeatHold
	if r.Code != 201 || json.Unmarshal(r.Body.Bytes(), &hold) != nil || hold.State != "ACTIVE" || hold.PaymentAvailable || hold.PriceMinor != 55000 {
		t.Fatalf("hold %d %s", r.Code, r.Body.String())
	}
	r = call("POST", "/seat-hold", first, requestKey)
	var replay liveevents.SeatHold
	if r.Code != 201 || json.Unmarshal(r.Body.Bytes(), &replay) != nil || replay.ID != hold.ID || !replay.ExpiresAt.Equal(hold.ExpiresAt) {
		t.Fatalf("same request duplicated or extended seat %d %s", r.Code, r.Body.String())
	}
	if r = call("POST", "/seat-hold", first, id()); r.Code != 409 {
		t.Fatalf("alternate active key %d %s", r.Code, r.Body.String())
	}
	if r = call("GET", "/seat-hold", third, ""); r.Code != 200 || !strings.Contains(r.Body.String(), `"hold":null`) {
		t.Fatalf("foreign read %d %s", r.Code, r.Body.String())
	}
	var wait sync.WaitGroup
	results := make(chan error, 2)
	for _, buyer := range []string{second, third} {
		buyer := buyer
		k := id()
		wait.Add(1)
		go func() { defer wait.Done(); _, e := store.ReserveLiveEventSeat(ctx, buyer, event.ID, k); results <- e }()
	}
	wait.Wait()
	close(results)
	accepted, full := 0, 0
	for e := range results {
		if e == nil {
			accepted++
		} else if errors.Is(e, liveevents.ErrFull) {
			full++
		} else {
			t.Fatal(e)
		}
	}
	if accepted != 1 || full != 1 {
		t.Fatalf("capacity race %d/%d", accepted, full)
	}
	// Canonical Commerce order snapshot for the original hold. No charge/attempt.
	bank, config := id(), id()
	terminal := "ci-reservation-" + id()
	credential := "secret-version/" + terminal + "/1"
	commercial := "organization/" + org.ID
	beneficiary := "identity/" + owner
	exec(`INSERT INTO connector_instances(id,capability_class,provider_kind,status,config_ref) VALUES($1,'PAYMENT_PROVIDER','TBANK','ACTIVE',$2)`, bank, "ci/"+terminal)
	exec(`INSERT INTO payment_provider_config_versions(id,provider_instance_id,config_version,status,priority,manifest_version,
 certification_evidence_refs,jurisdiction_codes,currencies,method_codes,rail_codes,execution_owner,credential_version_ref,effective_from)
 VALUES($1,$2,'ci-reservation-v1','ACTIVE',1,'ci-manifest-v1',ARRAY['ci/certification'],ARRAY['RU'],ARRAY['RUB'],
 ARRAY['BANK_CARD'],ARRAY['APGIC_PAYMENT_PROVIDER'],'EXTERNAL_PROVIDER',$3,now()-interval '1 minute')`, config, bank, credential)
	exec(`INSERT INTO commerce_bank_seller_bindings(id,product_owner_ref,provider_config_id,terminal_key,credential_version_ref,
 approved_config_sha256,approval_evidence_ref,approved_by,approved_at) VALUES($1,$2,$3,$4,$5,repeat('a',64),'ci/approval',$6,now()-interval '1 minute')`, id(), commercial, config, terminal, credential, owner)
	policy := AcademyBankLegalPolicy{SellerRef: beneficiary, CommercialOwnerRef: commercial, PaymentRecipientRef: beneficiary, PlatformRole: "AGENT", FiscalResponsibilityRef: beneficiary, RefundResponsibilityRef: beneficiary, PayoutBeneficiaryRef: beneficiary, LegalPolicyVersion: "ci-legal-v1", PricingPolicyVersion: "ci-price-v1", CommissionPolicyVersion: "ci-commission-v1", ProviderConfigID: config}
	order, e := store.PrepareLiveEventOrderSnapshot(ctx, first, hold.ID, policy)
	if e != nil || order == "" {
		t.Fatalf("order %s %v", order, e)
	}
	again, e := store.PrepareLiveEventOrderSnapshot(ctx, first, hold.ID, policy)
	if e != nil || again != order {
		t.Fatalf("order replay %s %v", again, e)
	}
	if _, e = store.PrepareLiveEventOrderSnapshot(ctx, third, hold.ID, policy); e == nil {
		t.Fatal("foreign order exposed")
	}
	var bookingNull bool
	var count, amount int
	if e = store.db.QueryRowContext(ctx, `SELECT booking_id IS NULL,amount_minor,(SELECT count(*) FROM payment_attempts WHERE order_id=o.id) FROM orders o WHERE o.id=$1::uuid AND o.live_event_hold_id=$2::uuid AND o.direct_buyer_identity_id=$3::uuid`, order, hold.ID, first).Scan(&bookingNull, &amount, &count); e != nil || !bookingNull || amount != 55000 || count != 0 {
		t.Fatalf("canonical snapshot %v %d %d %v", bookingNull, amount, count, e)
	}
	if _, e = store.db.ExecContext(ctx, `INSERT INTO payment_attempts(id,order_id,routing_decision_id,idempotency_key,amount_minor,currency,state,created_at,updated_at)
 VALUES($1::uuid,$2::uuid,$3::uuid,'test-event-attempt',55000,'RUB','CREATED',now(),now())`, id(), order, id()); e == nil || !strings.Contains(e.Error(), "live event payment execution requires active canonical seat and provider route") {
		t.Fatalf("payment guard %v", e)
	}
	restarted, e := Open(ctx, dsn)
	if e != nil {
		t.Fatal(e)
	}
	defer restarted.Close()
	saved, e := restarted.MyLiveEventSeat(ctx, first, event.ID)
	if e != nil || saved == nil || saved.ID != hold.ID || !saved.ExpiresAt.Equal(hold.ExpiresAt) {
		t.Fatalf("restart %+v %v", saved, e)
	}
	if r = call("DELETE", "/seat-hold", first, ""); r.Code != 204 {
		t.Fatalf("cancellation %d", r.Code)
	}
	r = call("POST", "/seat-hold", first, requestKey)
	if r.Code != 201 || json.Unmarshal(r.Body.Bytes(), &replay) != nil || replay.ID != hold.ID || replay.State != "CANCELLED" {
		t.Fatalf("cancelled key replay resurrected %d %s", r.Code, r.Body.String())
	}
	next, e := store.ReserveLiveEventSeat(ctx, first, event.ID, id())
	if e != nil || next.ID == hold.ID {
		t.Fatalf("new reservation %+v %v", next, e)
	}
	fenced := func(actor, expectedActor, expectedHold string) int {
		r := httptest.NewRequest(http.MethodDelete, path+"/seat-hold", nil)
		r.AddCookie(sign(actor))
		r.Header.Set("X-Live-Identity", expectedActor)
		r.Header.Set("X-Live-Hold", expectedHold)
		w := httptest.NewRecorder()
		api.ServeHTTP(w, r)
		return w.Code
	}
	if status := fenced(first, third, next.ID); status != 403 {
		t.Fatalf("mismatched signed actor %d", status)
	}
	if status := fenced(third, third, next.ID); status != 404 {
		t.Fatalf("foreign hold %d", status)
	}
	if status := fenced(first, first, hold.ID); status != 204 {
		t.Fatalf("same cancelled hold replay %d", status)
	}
	if current, e := store.MyLiveEventSeat(ctx, first, event.ID); e != nil || current == nil || current.ID != next.ID || current.State != "ACTIVE" {
		t.Fatalf("stale cancel removed new hold %+v %v", current, e)
	}
	if _, e = store.ChangeLiveEvent(ctx, owner, event.ID, liveevents.Cancelled, now); e != nil {
		t.Fatal(e)
	}
	if current, e := store.MyLiveEventSeat(ctx, first, event.ID); e != nil || current == nil || current.State != "CANCELLED" {
		t.Fatalf("event cancellation did not release seat %+v %v", current, e)
	}
	// Hold must expire at the real event start rather than a full ten
	// minutes. Earlier author time is a fixture; actual DB wall-clock
	// admission and readback remain authoritative.
	otherProduct, e := store.CreateOrganizationProduct(owner, org.ID, commerce.OrganizationProductDraft{Name: "Short reservation fixture", DirectionID: org.Directions[0].ID, CommercialOwnerRef: commercial, AuthorRefs: []string{beneficiary}, RevenueBeneficiaryRef: beneficiary})
	if e != nil {
		t.Fatal(e)
	}
	if _, e = store.PublishOrganizationProduct(owner, org.ID, otherProduct.ID, time.Now().UTC()); e != nil {
		t.Fatal(e)
	}
	start := time.Now().UTC().Truncate(time.Microsecond).Add(3 * time.Second)
	short, e := store.CreateLiveEvent(ctx, owner, org.ID, id(), liveevents.DraftInput{Title: "Near-start reservation", Format: liveevents.Webinar, StartsAt: start, EndsAt: start.Add(time.Hour), Capacity: 2, PriceMinor: 55000, Currency: "RUB", ProductID: otherProduct.ID}, start.Add(-time.Hour))
	if e != nil {
		t.Fatal(e)
	}
	if _, e = store.ActivateLivePaidReservations(ctx, owner, short.ID); e != nil {
		t.Fatal(e)
	}
	if _, e = store.BindLiveMedia(ctx, owner, short.ID, liveevents.MediaRoom{EventID: short.ID, OrganizationID: org.ID, ProviderInstanceID: provider, ConferenceID: "ci-room-" + id(), IntegrationID: "ci-int-" + id(), ProviderReadyAt: time.Now().UTC()}); e != nil {
		t.Fatal(e)
	}
	if _, e = store.ChangeLiveEvent(ctx, owner, short.ID, liveevents.Published, time.Now().UTC()); e != nil {
		t.Fatal(e)
	}
	shortHold, e := store.ReserveLiveEventSeat(ctx, first, short.ID, id())
	if e != nil || shortHold.ExpiresAt.After(start) {
		t.Fatalf("event start cap %+v %v", shortHold, e)
	}
	time.Sleep(time.Until(start) + 150*time.Millisecond)
	if current, e := store.MyLiveEventSeat(ctx, first, short.ID); e != nil || current == nil || current.State != "EXPIRED" {
		t.Fatalf("wall clock expiry %+v %v", current, e)
	}
	if _, e = store.PrepareLiveEventOrderSnapshot(ctx, first, shortHold.ID, policy); e == nil {
		t.Fatal("expired reservation created order")
	}
	if _, e = store.ChangeLiveEvent(ctx, owner, short.ID, liveevents.Cancelled, time.Now().UTC()); e != nil {
		t.Fatal(e)
	}
}
