package runtimepostgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/booking"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/commerce"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/demand"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/httpapi"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/legal"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/payments"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/persistentid"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/specialist"
)

type waitlistBankTransport func(*http.Request) (*http.Response, error)

func (f waitlistBankTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// A signed synthetic provider is confined to this process. No real bank
// request occurs. The live marketplace, checkout, capture, entitlement,
// booking transfer, notification and signed HTTP owners are real PostgreSQL.
func TestLivePaidConsultationWaitlistTransfer(t *testing.T) {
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
	id := func() string {
		v, e := persistentid.New()
		if e != nil {
			t.Fatal(e)
		}
		return v
	}
	exec := func(q string, args ...any) {
		t.Helper()
		if _, e := store.db.ExecContext(ctx, q, args...); e != nil {
			t.Fatal(e)
		}
	}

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
	start := time.Now().UTC().Add(48 * time.Hour).Truncate(time.Minute)
	source, err := store.AddBookableSlot(specialistIdentityID, offer.ID, start, start.Add(50*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	target, err := store.AddBookableSlot(specialistIdentityID, offer.ID, start.Add(-2*time.Hour), start.Add(-70*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	service, err := demand.NewLiveServiceWithStoresAndSpecialists(nil, store, store, store)
	if err != nil {
		t.Fatal(err)
	}
	key := []byte("isolated-waitlist-client-session-key-000001")
	api := httpapi.New(httpapi.Options{Demand: service, ClientSessionKey: key})
	newClient := func() (demand.Intent, *http.Cookie) {
		w := httptest.NewRecorder()
		api.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/v1/help-intents", strings.NewReader(`{"free_text":"мне тревожно"}`)))
		var intent demand.Intent
		if w.Code != 201 || json.Unmarshal(w.Body.Bytes(), &intent) != nil {
			t.Fatalf("new intent %.200s (%d)", w.Body.String(), w.Code)
		}
		for _, cookie := range w.Result().Cookies() {
			if cookie.Name == "__Host-apgic_session" {
				return intent, cookie
			}
		}
		t.Fatal("missing signed session")
		return intent, nil
	}
	intent, cookie := newClient()
	_, foreignCookie := newClient()
	if _, err = service.ConfirmIntent(intent.ID, []string{"anxiety"}, nil, nil); err != nil {
		t.Fatal(err)
	}
	hold, err := service.AcquireHold(intent.ID, source.ID, intent.ClientIdentityID)
	if err != nil {
		t.Fatal(err)
	}
	provider, config := id(), id()
	terminal := "ci-reschedule-" + id()
	credential := "secret-version/" + terminal + "/1"
	org := "organization/" + organization.ID
	beneficiary := "identity/" + specialistIdentityID
	exec(`INSERT INTO connector_instances(id,capability_class,provider_kind,status,config_ref) VALUES($1,'PAYMENT_PROVIDER','TBANK','ACTIVE',$2)`, provider, "secret://isolated-ci/"+terminal)
	exec(`INSERT INTO payment_provider_config_versions(id,provider_instance_id,config_version,status,priority,manifest_version,
 certification_evidence_refs,jurisdiction_codes,currencies,method_codes,rail_codes,execution_owner,credential_version_ref,effective_from)
 VALUES($1,$2,'ci-waitlist-v1','ACTIVE',1,'ci-manifest-v1',ARRAY['ci/certification'],ARRAY['RU'],ARRAY['RUB'],
 ARRAY['BANK_CARD'],ARRAY['APGIC_PAYMENT_PROVIDER'],'EXTERNAL_PROVIDER',$3,now()-interval '1 minute')`, config, provider, credential)
	exec(`INSERT INTO commerce_bank_seller_bindings(id,product_owner_ref,provider_config_id,terminal_key,credential_version_ref,
 approved_config_sha256,approval_evidence_ref,approved_by,approved_at) VALUES($1,$2,$3,$4,$5,repeat('a',64),'ci/approval',$6,now()-interval '1 minute')`, id(), org, config, terminal, credential, specialistIdentityID)
	exec(`INSERT INTO payment_provider_health_snapshots(id,provider_config_id,health,conversion_rate_bps,latency_p95_ms,provider_reported_fee_bps,reconciliation_pending_count,reconciliation_mismatch_count,guardrail_action,evidence_refs,observed_at) VALUES($1,$2,'HEALTHY',10000,1,0,0,0,'ALLOW_NEW_ATTEMPTS',ARRAY['ci/health'],now())`, id(), config)
	now := time.Now().UTC()
	booked, err := booking.New(hold.BookingID, source.ID, hold.ID, intent.ClientIdentityID, hold.ExpiresAt, source.StartsAt, source.EndsAt, now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = booked.Transition(booking.StatePendingPayment, now); err != nil {
		t.Fatal(err)
	}
	orderID := id()
	legalSnapshot := legal.TransactionSnapshot{SellerOrServiceProviderID: beneficiary, CommercialOwnerID: org, PaymentRecipientID: beneficiary, PlatformRole: "AGENT", FiscalResponsibilityID: beneficiary, RefundResponsibilityID: beneficiary, PayoutBeneficiaryID: beneficiary, PolicyVersion: "ci-legal-v1"}
	order, err := commerce.NewOrderSnapshot(commerce.OrderSnapshot{ID: orderID, BookingID: booked.ID, OfferRef: "offer/" + offer.ID,
		PriceSourceRef: "specialist/bookable-offer/" + offer.ID, AmountMinor: offer.PriceMinor, Currency: "RUB", PricingPolicyVersion: "ci-price-v1",
		CommissionPolicyVersion: "ci-commission-v1", LegalSnapshotRef: legalSnapshot.PolicyVersion, ProductID: product.ID,
		OrganizationDirectionID: organization.Directions[0].ID, ProductOwnerRef: org, AuthorRefs: []string{beneficiary}, SellerRef: beneficiary,
		CommercialOwnerRef: org, PaymentRecipientRef: beneficiary, PlatformRole: legalSnapshot.PlatformRole, FiscalResponsibilityRef: beneficiary,
		RefundResponsibilityRef: beneficiary, PayoutBeneficiaryRef: beneficiary, CapturedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	instruction := &demand.CheckoutInstruction{ID: id(), HoldID: hold.ID, BookingID: booked.ID, BookingState: booking.StatePendingPayment,
		OrderID: orderID, ProviderID: "TBANK", MethodCode: "BANK_CARD", RailCode: "APGIC_PAYMENT_PROVIDER", AmountMinor: offer.PriceMinor,
		Currency: "RUB", ExecutionOwner: payments.ExternalExecutionOwner, PaymentRecipientID: beneficiary, PlatformRole: legalSnapshot.PlatformRole, ReasonCode: payments.ReasonRouteSelected}
	for _, wrong := range []commerce.OrderSnapshot{
		func() commerce.OrderSnapshot { v := order; v.AmountMinor++; return v }(),
		func() commerce.OrderSnapshot { v := order; v.OfferRef = "offer/" + id(); return v }(),
		func() commerce.OrderSnapshot {
			v := order
			v.PriceSourceRef = "specialist/bookable-offer/" + id()
			return v
		}(),
	} {
		proposal := *instruction
		proposal.AmountMinor = wrong.AmountMinor
		if status, e := store.CreateCheckout(demand.CheckoutPersistence{Booking: booked, Instruction: &proposal, LegalSnapshot: legalSnapshot,
			Order: wrong, ProviderConfigID: config, RoutingPolicyVersion: "ci-route-v1", DecidedAt: now}); e == nil || status == "BOOK_CREATED" {
			t.Fatalf("forged live offer created an order: %s %v", status, e)
		}
	}
	reason, err := store.CreateCheckout(demand.CheckoutPersistence{Booking: booked, Instruction: instruction, LegalSnapshot: legalSnapshot,
		Order: order, ProviderConfigID: config, RoutingPolicyVersion: "ci-route-v1", DecidedAt: now})
	if err != nil || reason != "BOOK_CREATED" {
		t.Fatalf("canonical checkout: %s %v", reason, err)
	}
	attempt, err := persistentid.FromRef("payment-attempt", orderID)
	if err != nil {
		t.Fatal(err)
	}
	if err = store.claimBankInit(intent.ClientIdentityID, orderID, attempt, terminal, true); err != nil {
		t.Fatal(err)
	}
	if err = store.bindBankInit(intent.ClientIdentityID, orderID, attempt, terminal, "123456", true); err != nil {
		t.Fatal(err)
	}
	// The only HTTP transport is a synthetic status response, verifying the
	// actual canonical signed request and matching the durable external ID.
	const secret = "isolated-test-only-password"
	fields := map[string]any{"TerminalKey": terminal, "OrderId": orderID, "PaymentId": 123456, "Amount": offer.PriceMinor, "Status": "CONFIRMED", "Success": true, "ErrorCode": "0"}
	token, err := payments.TBankToken(fields, secret)
	if err != nil {
		t.Fatal(err)
	}
	fields["Token"] = token
	signed, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	bank, err := payments.NewTBankAcquiring(terminal, secret, &http.Client{Transport: waitlistBankTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.Method != "POST" || r.URL.String() != "https://securepay.tinkoff.ru/v2/GetState" {
			t.Fatalf("unexpected provider call %s", r.URL)
		}
		var body map[string]any
		if json.NewDecoder(r.Body).Decode(&body) != nil || payments.VerifyTBankNotificationToken(body, secret) != nil || body["PaymentId"] != "123456" || body["TerminalKey"] != terminal {
			t.Fatal("provider readback did not authenticate exact payment")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(signed)))}, nil
	})})
	if err != nil {
		t.Fatal(err)
	}
	capture, err := store.AcademyCommitBankCapture(ctx, orderID, signed, bank)
	if err != nil || !capture.Applied || calls != 1 {
		t.Fatalf("signed synthetic capture: %+v calls=%d err=%v", capture, calls, err)
	}
	call := func(method, path, body string, owner *http.Cookie) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.AddCookie(owner)
		w := httptest.NewRecorder()
		api.ServeHTTP(w, r)
		return w
	}
	orderPath := "/v1/bookings/" + booked.ID + "/order"
	decodeOrder := func() *demand.OrderStatus {
		w := call("GET", orderPath, "", cookie)
		var out demand.OrderStatus
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &out) != nil {
			t.Fatalf("read order %d %.200s", w.Code, w.Body.String())
		}
		return &out
	}
	original := decodeOrder()
	if original.BookingState != "CONFIRMED" || original.PaymentState != "CAPTURED" || original.OrderID != orderID {
		t.Fatalf("order before transfer: %+v", original)
	}
	w := call("POST", "/v1/client/waitlist", fmt.Sprintf(`{"mode":"EARLIER","booking_id":%q}`, booked.ID), cookie)
	var wait demand.WaitRequest
	if w.Code != 201 || json.Unmarshal(w.Body.Bytes(), &wait) != nil {
		t.Fatalf("create waitlist %d %.300s", w.Code, w.Body.String())
	}
	w = call("GET", "/v1/client/waitlist", "", cookie)
	var listed struct {
		Entries []demand.WaitView `json:"entries"`
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &listed) != nil || len(listed.Entries) != 1 || len(listed.Entries[0].Candidates) != 1 || listed.Entries[0].Candidates[0].Slot.ID != target.ID {
		t.Fatalf("real earlier availability missing: %d %.500s", w.Code, w.Body.String())
	}
	later, e := store.AddBookableSlot(specialistIdentityID, offer.ID, start.Add(2*time.Hour), start.Add(170*time.Minute))
	if e != nil {
		t.Fatal(e)
	}
	path := "/v1/client/waitlist/" + wait.ID + "/reschedule"
	body := fmt.Sprintf(`{"slot_id":%q}`, target.ID)
	if w = call("POST", path, fmt.Sprintf(`{"slot_id":%q}`, later.ID), cookie); w.Code == 200 {
		t.Fatal("later consultation accepted as earlier transfer")
	}

	if w = call("POST", path, body, foreignCookie); w.Code == 200 {
		t.Fatal("foreign client transferred booking")
	}
	for i := 0; i < 2; i++ {
		w = call("POST", path, body, cookie)
		var moved demand.BookingStatus
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &moved) != nil || moved.BookingID != booked.ID || moved.State != booking.StateConfirmed || moved.StartsAt == nil || !moved.StartsAt.Equal(target.StartsAt) {
			t.Fatalf("transfer replay=%d %d %.400s", i, w.Code, w.Body.String())
		}
	}
	if w = call("GET", orderPath, "", foreignCookie); w.Code != 404 {
		t.Fatalf("foreign order exposed %d", w.Code)
	}
	if final := decodeOrder(); *final != *original {
		t.Fatalf("order changed across transfer: before %+v after %+v", original, final)
	}
	var revisions, notices, grants, effects int
	if err = store.db.QueryRowContext(ctx, `SELECT
 (SELECT count(*) FROM booking_reschedules WHERE booking_id=$1),
 (SELECT count(*) FROM notification_intents WHERE booking_id=$1 AND purpose IN ('BOOKING_RESCHEDULED','BOOKING_RESCHEDULED_SPECIALIST')),
 (SELECT count(*) FROM booking_access_entitlement_versions WHERE booking_id=$1),
 (SELECT count(*) FROM payment_effects WHERE attempt_id=$2 AND effect_kind='CAPTURED')`, booked.ID, attempt).Scan(&revisions, &notices, &grants, &effects); err != nil || revisions != 1 || notices != 2 || grants != 4 || effects != 1 {
		t.Fatalf("transfer durable evidence r=%d n=%d g=%d e=%d err=%v", revisions, notices, grants, effects, err)
	}
	if calls != 1 {
		t.Fatal("reschedule called external bank again")
	}
}
