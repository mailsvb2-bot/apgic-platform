package runtimepostgres

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/booking"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/commerce"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/communication"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/connector"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/demand"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/httpapi"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/instant"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/legal"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/payments"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/persistentid"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/specialist"
)

// dutyFixtureTimezone leaves the positive test scenario at least two hours
// before local midnight, without changing production Duty schedule rules.
func dutyFixtureTimezone(now time.Time) string {
	if now.UTC().Hour() >= 22 {
		return "Asia/Tokyo"
	}
	return "UTC"
}

// A signed synthetic provider is confined to this process. No real bank
// request occurs. The live marketplace, checkout, capture, entitlement,
// Duty handoff, original paid booking reconnect, and signed HTTP owners are real PostgreSQL.
func TestInstantSignedCanonicalBookingSurvivesOfferExpiry(t *testing.T) {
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

	policy := specialist.SchedulePolicy{Timezone: "UTC", WorkingDays: 127, StartMinute: 0, EndMinute: 1440, MaxMeetings: 100}
	if err = store.SaveSchedulePolicy(ctx, specialistIdentityID, policy); err != nil {
		t.Fatal(err)
	}
	// The daily schedule owner must reject the entire 70-minute Duty
	// horizon when it crosses local midnight, including the failing CI instant.
	boundary := time.Date(2026, 12, 31, 23, 13, 0, 0, time.UTC)
	assertDutyWindow := func(at time.Time, want bool) {
		t.Helper()
		var allowed bool
		if e := store.db.QueryRowContext(ctx, `SELECT apgic_duty_schedule_allows($1::uuid,$2)`, specialistIdentityID, at).Scan(&allowed); e != nil || allowed != want {
			t.Fatalf("Duty window at %s in %s: allowed=%v want=%v err=%v", at, policy.Timezone, allowed, want, e)
		}
	}
	assertDutyWindow(boundary.Add(-2*time.Hour), true)
	assertDutyWindow(boundary, false)
	policy.Timezone = "Asia/Tokyo"
	if err = store.SaveSchedulePolicy(ctx, specialistIdentityID, policy); err != nil {
		t.Fatal(err)
	}
	assertDutyWindow(boundary, true)
	// Use a single clock reference for the positive signed handoff.
	nowForSlot := time.Now().UTC()
	policy.Timezone = dutyFixtureTimezone(nowForSlot)
	if err = store.SaveSchedulePolicy(ctx, specialistIdentityID, policy); err != nil {
		t.Fatal(err)
	}
	// The canonical slot publisher needs strictly more than 15 minutes
	// advance notice; R3 readiness opens 15 minutes before the appointment.
	// Use a real short wait (bounded) between the two legitimate operations.
	start := nowForSlot.Add(15*time.Minute + 10*time.Second).Truncate(time.Second)
	end := start.Add(5 * time.Minute)
	source, err := store.AddBookableSlot(specialistIdentityID, offer.ID, start, end)
	if err != nil {
		t.Fatal(err)
	}
	rawSlot, err := catalogSlotUUID(source.ID)
	if err != nil {
		t.Fatal(err)
	}
	service, err := demand.NewLiveServiceWithStoresAndSpecialists(nil, store, store, store)
	if err != nil {
		t.Fatal(err)
	}
	key := []byte("isolated-instant-signed-session-key-00000001")
	// The existing R3 policy/owner is independent of Duty offer lifetime.
	providerID := os.Getenv("APGIC_R6_TEST_REFERENCE_PROVIDER_ID")
	if providerID == "" {
		providerID = id()
	}
	policyVersion := "ci-duty-r3-" + id()
	exec(`INSERT INTO connector_instances(id,capability_class,provider_kind,status,config_ref)
 VALUES($1,'COMMUNICATION_PROVIDER','CI_REFERENCE_ROOM','ACTIVE',$2)`, providerID, "secret://isolated-ci/"+providerID)
	exec(`INSERT INTO communication_access_policy_versions(version,join_early_seconds,join_late_seconds,max_credential_ttl_seconds,created_at)
 VALUES($1,900,60,300,now())`, policyVersion)
	var issuer communication.RoomIssuer
	if endpoint := os.Getenv("APGIC_R6_TEST_REFERENCE_URL"); endpoint != "" {
		origin := os.Getenv("APGIC_R6_TEST_REFERENCE_ORIGIN")
		parsed, parseErr := url.Parse(endpoint)
		localOrigin, originErr := url.Parse(origin)
		if parseErr != nil || originErr != nil || parsed.Scheme != "https" || parsed.Hostname() != "127.0.0.1" || localOrigin.Scheme != "https" || localOrigin.Host != parsed.Host {
			t.Fatal("only isolated loopback TLS reference issuer is permitted")
		}
		issuer, err = communication.NewHTTPRoomIssuer(endpoint, os.Getenv("APGIC_R6_TEST_REFERENCE_TOKEN"), origin)
		if err != nil {
			t.Fatal(err)
		}
	}
	api := httpapi.New(httpapi.Options{
		Demand: service, Specialists: store, Instant: store, InstantEnabled: true, ClientSessionKey: key,
		ConsultationJourney: store, ConsultationJoin: httpapi.ConsultationJoinOptions{
			Store: store, Issuer: issuer, ProviderInstanceID: providerID, PolicyVersion: policyVersion,
		},
	})
	sign := func(identity string) *http.Cookie {
		payload := "v2." + base64.RawURLEncoding.EncodeToString([]byte(fmt.Sprintf("%s|%s|%d", identity, id(), time.Now().Add(time.Hour).Unix())))
		mac := hmac.New(sha256.New, key)
		mac.Write([]byte(payload))
		return &http.Cookie{Name: "__Host-apgic_session", Value: payload + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))}
	}
	call := func(method, path, body string, owner *http.Cookie, want int) []byte {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		if strings.HasPrefix(path, "/v1/consultations/") {
			r.Header.Set("X-APGIC-Request", "consultation-v1")
		}
		if owner != nil {
			r.AddCookie(owner)
		}
		w := httptest.NewRecorder()
		api.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s => %d (want %d): %s", method, path, w.Code, want, w.Body.String())
		}
		return w.Body.Bytes()
	}
	newClient := func() (demand.Intent, *http.Cookie) {
		t.Helper()
		w := httptest.NewRecorder()
		api.ServeHTTP(w, httptest.NewRequest("POST", "/v1/help-intents", strings.NewReader(`{"free_text":"мне тревожно"}`)))
		var intent demand.Intent
		if w.Code != 201 || json.Unmarshal(w.Body.Bytes(), &intent) != nil {
			t.Fatalf("new intent %d %s", w.Code, w.Body.String())
		}
		for _, cookie := range w.Result().Cookies() {
			if cookie.Name == "__Host-apgic_session" {
				call("POST", "/v1/help-intents/"+intent.ID+"/confirm", `{"topics":["anxiety"],"goals":[],"context":{"format":"ONLINE","language":"ru","jurisdiction":"RU","age_group":"ADULT"}}`, cookie, 200)
				return intent, cookie
			}
		}
		t.Fatal("missing session")
		return intent, nil
	}
	intent, cookie := newClient()
	_, foreignCookie := newClient()
	specialistCookie := sign(specialistIdentityID)
	call("PUT", "/v1/instant/presence", fmt.Sprintf(`{"offer_id":%q,"available":true}`, offer.ID), specialistCookie, 200)
	var requestKey map[string]string
	if err = json.Unmarshal(call("GET", "/v1/instant/request-key", "", cookie, 200), &requestKey); err != nil {
		t.Fatal(err)
	}
	var dispatch instant.Dispatch
	body := fmt.Sprintf(`{"help_intent_id":%q,"request_key":%q}`, intent.ID, requestKey["request_key"])
	if err = json.Unmarshal(call("POST", "/v1/instant/dispatches", body, cookie, 201), &dispatch); err != nil || dispatch.State != "OFFERED" {
		t.Fatalf("dispatch %+v %v", dispatch, err)
	}
	base := "/v1/instant/dispatches/" + dispatch.ID
	call("GET", base, "", foreignCookie, 404)
	call("POST", base+"/answer", `{"accept":true}`, specialistCookie, 200)
	var proof instant.Fulfillment
	for i := 0; i < 2; i++ {
		var f instant.Fulfillment
		if err = json.Unmarshal(call("POST", base+"/handoff", fmt.Sprintf(`{"slot_id":%q}`, rawSlot), cookie, 200), &f); err != nil || f.BookingID == "" || f.BookingState != "HELD" || f.PaymentVerified || f.RoomReady {
			t.Fatalf("handoff %+v %v", f, err)
		}
		if i == 0 {
			proof = f
		} else if f.BookingID != proof.BookingID {
			t.Fatal("duplicate booking")
		}
	}
	call("POST", base+"/handoff", fmt.Sprintf(`{"slot_id":%q}`, id()), cookie, 409)
	call("POST", base+"/cancel", `{}`, cookie, 409)
	var status demand.BookingStatus
	if err = json.Unmarshal(call("GET", "/v1/bookings/"+proof.BookingID, "", cookie, 200), &status); err != nil || status.StartsAt == nil || !status.StartsAt.Equal(source.StartsAt) {
		t.Fatalf("booking %+v %v", status, err)
	}
	var hold demand.Hold
	if err = json.Unmarshal(call("GET", "/v1/slot-holds/"+status.HoldID, "", cookie, 200), &hold); err != nil || hold.BookingID != proof.BookingID {
		t.Fatalf("hold %+v %v", hold, err)
	}
	call("GET", "/v1/bookings/"+proof.BookingID, "", foreignCookie, 404)
	// R6 acceptance/hold is never enough to confirm readiness or admit media.
	call("POST", "/v1/consultations/"+proof.BookingID+"/ready", "{}", cookie, 409)
	provider, config := id(), id()
	terminal := "ci-duty-" + id()
	credential := "secret-version/" + terminal + "/1"
	org := "organization/" + organization.ID
	beneficiary := "identity/" + specialistIdentityID
	exec(`INSERT INTO connector_instances(id,capability_class,provider_kind,status,config_ref) VALUES($1,'PAYMENT_PROVIDER','TBANK','ACTIVE',$2)`, provider, "secret://isolated-ci/"+terminal)
	exec(`INSERT INTO payment_provider_config_versions(id,provider_instance_id,config_version,status,priority,manifest_version,
 certification_evidence_refs,jurisdiction_codes,currencies,method_codes,rail_codes,execution_owner,credential_version_ref,effective_from)
 VALUES($1,$2,'ci-duty-v1','ACTIVE',1,'ci-manifest-v1',ARRAY['ci/certification'],ARRAY['RU'],ARRAY['RUB'],
 ARRAY['BANK_CARD'],ARRAY['APGIC_PAYMENT_PROVIDER'],'EXTERNAL_PROVIDER',$3,now()-interval '1 minute')`, config, provider, credential)
	exec(`INSERT INTO commerce_bank_seller_bindings(id,product_owner_ref,provider_config_id,terminal_key,credential_version_ref,
 approved_config_sha256,approval_evidence_ref,approved_by,approved_at) VALUES($1,$2,$3,$4,$5,repeat('a',64),'ci/approval',$6,now()-interval '1 minute')`, id(), org, config, terminal, credential, specialistIdentityID)
	exec(`INSERT INTO payment_provider_health_snapshots(id,provider_config_id,health,conversion_rate_bps,latency_p95_ms,provider_reported_fee_bps,reconciliation_pending_count,reconciliation_mismatch_count,guardrail_action,evidence_refs,observed_at) VALUES($1,$2,'HEALTHY',10000,1,0,0,0,'ALLOW_NEW_ATTEMPTS',ARRAY['ci/health'],now())`, id(), config)

	var basis liveCheckoutBasis
	readBasis := func(buyer string) error {
		return store.db.QueryRowContext(ctx, liveCheckoutSourceSQL, hold.ID, buyer).Scan(&basis.slot, &basis.offer, &basis.product, &basis.owner, &basis.direction, &basis.commercial, &basis.beneficiary, &basis.authors, &basis.config, &basis.terminal, &basis.digest, &basis.provider, &basis.currency, &basis.price, &basis.expires, &basis.starts, &basis.ends, &basis.linkedBooking)
	}
	if err = readBasis(intent.ClientIdentityID); err != nil || basis.linkedBooking != proof.BookingID || basis.price != offer.PriceMinor {
		t.Fatalf("canonical source %+v %v", basis, err)
	}
	if err = readBasis(id()); err == nil {
		t.Fatal("foreign buyer obtained checkout source")
	}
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

	exec(`UPDATE instant_dispatches SET expires_at=offered_at+interval '1 millisecond' WHERE id=$1`, dispatch.ID)
	var recovered instant.Dispatch
	if err = json.Unmarshal(call("GET", "/v1/instant/active", "", cookie, 200), &recovered); err != nil || recovered.ID != dispatch.ID || recovered.State != "EXPIRED" || recovered.RoomReady {
		t.Fatalf("expired reconnect %+v %v", recovered, err)
	}
	var final instant.Fulfillment
	if err = json.Unmarshal(call("GET", base+"/fulfillment", "", cookie, 200), &final); err != nil || final.BookingID != booked.ID || final.BookingState != "CONFIRMED" || !final.PaymentVerified || final.RoomReady {
		t.Fatalf("paid booking readback %+v %v", final, err)
	}
	var signedOrder demand.OrderStatus
	if err = json.Unmarshal(call("GET", "/v1/bookings/"+booked.ID+"/order", "", cookie, 200), &signedOrder); err != nil || signedOrder.OrderID != orderID || signedOrder.PaymentState != "CAPTURED" || signedOrder.AmountMinor != offer.PriceMinor {
		t.Fatalf("order %+v %v", signedOrder, err)
	}
	call("GET", base+"/fulfillment", "", foreignCookie, 404)
	consultationPath := "/v1/consultations/" + booked.ID
	call("GET", consultationPath+"/ready", "", foreignCookie, 404)
	if wait := time.Until(source.StartsAt.Add(-15 * time.Minute)); wait > 0 {
		if wait > 12*time.Second {
			t.Fatal("unexpected readiness wait")
		}
		time.Sleep(wait + 100*time.Millisecond)
	}
	var clientReady, specialistReady connector.ReadySnapshot
	if err = json.Unmarshal(call("POST", consultationPath+"/ready", "{}", cookie, 200), &clientReady); err != nil || clientReady.BookingID != booked.ID || clientReady.Role != "CLIENT" || clientReady.ClientReadyAt == nil || clientReady.SpecialistReadyAt != nil {
		t.Fatalf("client readiness: %+v %v", clientReady, err)
	}
	prepare, err := store.PrepareCommunicationJoin(ctx, booked.ID, intent.ClientIdentityID, providerID, policyVersion, "ci-duty-client-before-both", time.Now().UTC())
	if err != nil || prepare == nil || prepare.Decision.Decision != communication.Deny || prepare.Decision.ReasonCode != "COMM_PARTICIPANTS_NOT_READY" {
		t.Fatalf("one-sided readiness admitted communication: %+v %v", prepare, err)
	}
	if err = json.Unmarshal(call("POST", consultationPath+"/ready", "{}", specialistCookie, 200), &specialistReady); err != nil || specialistReady.BookingID != booked.ID || specialistReady.Role != "SPECIALIST" || specialistReady.ClientReadyAt == nil || specialistReady.SpecialistReadyAt == nil {
		t.Fatalf("specialist readiness: %+v %v", specialistReady, err)
	}
	for role, identity := range map[communication.ParticipantRole]string{communication.RoleClient: intent.ClientIdentityID, communication.RoleSpecialist: specialistIdentityID} {
		prepared, e := store.PrepareCommunicationJoin(ctx, booked.ID, identity, providerID, policyVersion, "ci-duty-"+string(role), time.Now().UTC())
		if e != nil || prepared == nil || prepared.Role != role || prepared.Decision.Decision != communication.Allow || prepared.EntitlementVersionID == "" || prepared.Decision.CredentialRequest == nil || prepared.Decision.CredentialRequest.BookingID != booked.ID {
			t.Fatalf("original paid %s booking not admitted: %+v %v", role, prepared, e)
		}
	}
	if issuer == nil {
		// The ordinary CI path checks the canonical decision but must not claim
		// credential issuance where the reference adapter is not running.
		t.Log("R3 signed readiness/paid entitlement admission checked; local reference issuer not configured")
	} else {
		join := func(owner *http.Cookie, key string, want int) string {
			t.Helper()
			r := httptest.NewRequest("POST", consultationPath+"/join", strings.NewReader("{}"))
			r.AddCookie(owner)
			r.Header.Set("X-APGIC-Request", "consultation-v1")
			r.Header.Set("Idempotency-Key", key)
			w := httptest.NewRecorder()
			api.ServeHTTP(w, r)
			if w.Code != want {
				t.Fatalf("signed room grant HTTP %d (want %d)", w.Code, want)
			}
			if want != 200 {
				return ""
			}
			var result struct {
				BookingID  string    `json:"booking_id"`
				ProviderID string    `json:"provider_instance_id"`
				JoinURI    string    `json:"join_uri"`
				Scope      string    `json:"credential_scope"`
				ExpiresAt  time.Time `json:"credential_expires_at"`
			}
			if e := json.Unmarshal(w.Body.Bytes(), &result); e != nil || result.BookingID != booked.ID || result.ProviderID != providerID || result.Scope != "ROOM_JOIN" || !result.ExpiresAt.After(time.Now()) {
				t.Fatal("wrong room grant binding")
			}
			return result.JoinURI
		}
		join(foreignCookie, "ci-duty-foreign-denied", 404)
		clientURI := join(cookie, "ci-duty-client-reference-01", 200)
		if replay := join(cookie, "ci-duty-client-reference-01", 200); replay != clientURI {
			t.Fatal("same join key minted another grant")
		}
		specialistURI := join(specialistCookie, "ci-duty-specialist-reference-01", 200)
		if clientURI == specialistURI {
			t.Fatal("client and specialist shared bearer grant")
		}
		secret := os.Getenv("APGIC_R6_TEST_REFERENCE_LIVEKIT_SECRET")
		if len(secret) < 32 {
			t.Fatal("isolated reference JWT verification secret missing")
		}
		for uri, expected := range map[string]string{clientURI: "CLIENT:" + intent.ClientIdentityID, specialistURI: "SPECIALIST:" + specialistIdentityID} {
			verifyDutyReferenceJWT(t, uri, booked.ID, expected, secret)
		}
		var grants int
		if err = store.db.QueryRowContext(ctx, `SELECT count(*) FROM communication_join_authorizations WHERE booking_id=$1 AND decision='ALLOW'`, booked.ID).Scan(&grants); err != nil || grants != 2 {
			t.Fatalf("unexpected durable grant count %d %v", grants, err)
		}
		t.Log("actual reference adapter issued distinct signed client/specialist grants; idempotent retry, exact room/role and foreign denial; no SFU media claim")
	}
	var links, captures int
	if err = store.db.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM instant_booking_links WHERE dispatch_id=$1),(SELECT count(*) FROM payment_effects WHERE attempt_id=$2 AND effect_kind='CAPTURED')`, dispatch.ID, attempt).Scan(&links, &captures); err != nil || links != 1 || captures != 1 || calls != 1 {
		t.Fatalf("duplicate booking/capture %d %d %d %v", links, captures, calls, err)
	}
}

func verifyDutyReferenceJWT(t *testing.T, joinURI, bookingID, expectedSubject, secret string) {
	t.Helper()
	uri, err := url.Parse(joinURI)
	if err != nil || uri.Scheme != "https" || uri.Hostname() != "127.0.0.1" || uri.Path != "/room/"+bookingID || uri.RawQuery != "" {
		t.Fatal("invalid origin or room path")
	}
	fragment, err := url.ParseQuery(uri.Fragment)
	if err != nil {
		t.Fatal("invalid fragment")
	}
	parts := strings.Split(fragment.Get("token"), ".")
	if len(parts) != 3 {
		t.Fatal("invalid reference JWT")
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(parts[0] + "." + parts[1]))
	if err != nil || !hmac.Equal(sig, mac.Sum(nil)) {
		t.Fatal("reference JWT signature mismatch")
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	var claims struct {
		Subject string `json:"sub"`
		Expires int64  `json:"exp"`
		Video   struct {
			Room         string `json:"room"`
			RoomJoin     bool   `json:"roomJoin"`
			CanPublish   bool   `json:"canPublish"`
			CanSubscribe bool   `json:"canSubscribe"`
		} `json:"video"`
	}
	if err != nil || json.Unmarshal(raw, &claims) != nil || claims.Subject != expectedSubject || claims.Expires <= time.Now().Unix() || claims.Expires > time.Now().Add(5*time.Minute).Unix() || claims.Video.Room != "apgic-"+bookingID || !claims.Video.RoomJoin || !claims.Video.CanPublish || !claims.Video.CanSubscribe {
		t.Fatal("reference JWT role/room/lifetime mismatch")
	}
}
