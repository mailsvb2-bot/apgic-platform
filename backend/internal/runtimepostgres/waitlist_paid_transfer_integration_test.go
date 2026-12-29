package runtimepostgres

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	execCommand "os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/academy"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/booking"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/clientpersonal"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/commerce"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/demand"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/httpapi"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/legal"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/payments"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/persistentid"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/specialist"
)

type resumeCheckoutTestStore struct {
	*Checker
	deps consultationCheckoutDeps
}

func (s *resumeCheckoutTestStore) LiveCheckoutOptions(ctx context.Context, h, b string) ([]demand.CheckoutOption, error) {
	return s.liveCheckoutOptionsWithDeps(ctx, h, b, s.deps)
}
func (s *resumeCheckoutTestStore) StartLiveCheckout(ctx context.Context, h, b, m string, a int64, c string, expected ...string) (*demand.CheckoutInstruction, error) {
	return s.startLiveCheckoutWithDeps(ctx, h, b, m, a, c, s.deps, expected...)
}

type waitlistBankTransport func(*http.Request) (*http.Response, error)

func (f waitlistBankTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// A signed synthetic provider is confined to this process. No real bank
// request occurs. The live marketplace, checkout, capture, entitlement,
// booking transfer, notification and signed HTTP owners are real PostgreSQL.
func TestLivePaidConsultationWaitlistTransfer(t *testing.T) {
	runLivePaidConsultationPurchase(t, os.Getenv("APGIC_SPECIALIST_TEST_DATABASE_URL"), false, false)
}

func TestSignedConsultationPurchaseHistoryJourney(t *testing.T) {
	runLivePaidConsultationPurchase(t, os.Getenv("APGIC_CONSULTATION_HISTORY_TEST_DATABASE_URL"), false, false, false, false, false, true)
}
func TestLiveConsultationPurchaseRefund(t *testing.T) {
	runLivePaidConsultationPurchase(t, os.Getenv("APGIC_CONSULTATION_PURCHASE_TEST_DATABASE_URL"), true, false)
}

func TestLivePaidConsultationProviderAdmission(t *testing.T) {
	runLivePaidConsultationPurchase(t, os.Getenv("APGIC_DIRECT_CAPTURE_MEDIA_TEST_DATABASE_URL"), false, false, true)
}

// This optional isolated test waits for the real live slot end. No test clock,
// historical-row injection, trigger bypass or commercial production policy is altered.
func TestVerifiedFeedbackAfterLiveSlot(t *testing.T) {
	runLivePaidConsultationPurchase(t, os.Getenv("APGIC_VERIFIED_FEEDBACK_LIVE_TEST_DATABASE_URL"), false, true)
}

// A short independent signed fixture for the actual specialist workspace
// journey. The existing exhaustive transfer matrix remains unchanged and is
// separately runnable; this fixture tests the new cross-device path directly.
func TestSpecialistWorkspaceSignedConfirmedJourney(t *testing.T) {
	runLivePaidConsultationPurchase(t, os.Getenv("APGIC_SPECIALIST_WORKSPACE_TEST_DATABASE_URL"), false, false, false, false, true)
}

func TestTechnicalFailureReportSignedJourney(t *testing.T) {
	runLivePaidConsultationPurchase(t, os.Getenv("APGIC_TECHNICAL_REPORT_TEST_DATABASE_URL"), false, false, false, true)
}
func runLivePaidConsultationPurchase(t *testing.T, dsn string, refundProof, feedbackProof bool, providerProof ...bool) {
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
	// Anchor to a whole UTC workday; a relative wall clock could place the
	// unrelated later 50-minute hold across midnight under a one-day policy.
	start := time.Now().UTC().Truncate(24*time.Hour).AddDate(0, 0, 6).Add(12 * time.Hour)
	mediaProof := len(providerProof) > 0 && providerProof[0]
	technicalProof := len(providerProof) > 1 && providerProof[1]
	workspaceProof := len(providerProof) > 2 && providerProof[2]
	purchaseHistoryProof := len(providerProof) > 3 && providerProof[3]
	duration := 50 * time.Minute
	if feedbackProof || mediaProof || technicalProof {
		start = time.Now().UTC().Truncate(time.Microsecond).Add(16 * time.Minute)
	}
	if feedbackProof {
		duration = 20 * time.Second
	}
	if technicalProof {
		duration = 30 * time.Minute
	}
	source, err := store.AddBookableSlot(specialistIdentityID, offer.ID, start, start.Add(duration))
	if err != nil {
		t.Fatal(err)
	}
	targetStart := start.Add(-2 * time.Hour)
	if mediaProof || feedbackProof || technicalProof {
		targetStart = start.Add(2 * time.Hour)
	}
	target, err := store.AddBookableSlot(specialistIdentityID, offer.ID, targetStart, targetStart.Add(50*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	service, err := demand.NewLiveServiceWithStoresAndSpecialists(nil, store, store, store)
	if err != nil {
		t.Fatal(err)
	}
	key := []byte("isolated-waitlist-client-session-key-000001")
	api := httpapi.New(httpapi.Options{Demand: service, Specialists: store, ClientPersonal: store, ClientSessionKey: key})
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
	foreignIntent, foreignCookie := newClient()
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
	call := func(method, path, body string, owner *http.Cookie) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		if owner != nil {
			r.AddCookie(owner)
		}
		w := httptest.NewRecorder()
		api.ServeHTTP(w, r)
		return w
	}

	readPersonalPurchase := func(owner *http.Cookie, handler http.Handler, verified bool, state string) {
		t.Helper()
		r := httptest.NewRequest(http.MethodGet, "/v1/client/personal", nil)
		if owner != nil {
			r.AddCookie(owner)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if owner == nil {
			if w.Code != 401 {
				t.Fatalf("unauthenticated personal %d", w.Code)
			}
			return
		}
		var v clientpersonal.View
		if w.Code != 200 || w.Header().Get("Cache-Control") != "private, no-store" || json.Unmarshal(w.Body.Bytes(), &v) != nil {
			t.Fatalf("personal purchase %d %s", w.Code, w.Body.String())
		}
		if owner == foreignCookie {
			if strings.Contains(w.Body.String(), orderID) || strings.Contains(w.Body.String(), booked.ID) {
				t.Fatal("foreign purchase exposed")
			}
			return
		}
		for _, row := range append(v.Upcoming, v.History...) {
			if row.ID != booked.ID {
				continue
			}
			if row.OrderID == nil || *row.OrderID != orderID || row.Purchase == nil || row.Purchase.AmountMinor != offer.PriceMinor ||
				row.Purchase.Currency != "RUB" || row.Purchase.PaymentVerified != verified || row.Purchase.AttemptState != state ||
				row.Purchase.RefundState != "NOT_REQUESTED" || row.Purchase.RefundVerifiedMinor != nil || row.Purchase.RequiresReconciliation {
				t.Fatalf("purchase readback %+v", row.Purchase)
			}
			return
		}
		t.Fatal("booked purchase missing")
	}
	readPersonalPurchase(nil, api, false, "")
	readPersonalPurchase(foreignCookie, api, false, "")
	readPersonalPurchase(cookie, api, false, "CREATED")
	var purchaseCreation time.Time
	if purchaseHistoryProof {
		firstPage := readConsultationPurchaseHistoryProof(t, api, cookie, intent.ClientIdentityID, "", 20, 200)
		if len(firstPage.Items) != 1 || firstPage.Items[0].OrderID != orderID || firstPage.Items[0].Purchase.PaymentVerified || firstPage.Items[0].Purchase.AttemptState != "CREATED" {
			t.Fatalf("unpaid purchase chronology %+v", firstPage)
		}
		purchaseCreation = firstPage.Items[0].OrderCreatedAt
	}
	if mediaProof {
		tx, e := store.db.BeginTx(ctx, nil)
		if e != nil {
			t.Fatal(e)
		}
		e = requireCapturedConsultationEntitlement(ctx, tx, booked.ID)
		tx.Rollback()
		if e == nil {
			t.Fatal("unpaid booking admitted")
		}
	}
	denyClientWithdrawal := func(expected string) {
		t.Helper()
		path := "/v1/client/reservations/" + hold.ID + "/withdrawal"
		read := call("GET", path, "", cookie)
		var view specialist.ReservationWithdrawal
		if read.Code != 200 || json.Unmarshal(read.Body.Bytes(), &view) != nil || view.CanWithdraw || view.Reason != "REVIEW_REQUIRED" || view.State != expected {
			t.Fatalf("ordered reservation withdrawal scope %d %s", read.Code, read.Body.String())
		}
		body := `{"revision":"` + view.Revision + `"}`
		if result := call("POST", path, body, cookie); result.Code != 409 {
			t.Fatalf("ordered reservation cancelled %d %s", result.Code, result.Body.String())
		}
		if result := call("GET", path, "", foreignCookie); result.Code != 404 {
			t.Fatalf("foreign reservation scope %d", result.Code)
		}
	}
	denyClientWithdrawal("PENDING_PAYMENT")

	calendarPath := "/v1/bookings/" + booked.ID + "/calendar.ics"
	for _, test := range []struct {
		owner  *http.Cookie
		status int
	}{
		{nil, 401}, {cookie, 409}, {foreignCookie, 404},
	} {
		resp := call("GET", calendarPath, "", test.owner)
		if resp.Code != test.status || strings.Contains(resp.Body.String(), "BEGIN:VCALENDAR") || resp.Header().Get("Cache-Control") != "private, no-store" {
			t.Fatalf("unpaid/unauthorized calendar: %d %s", resp.Code, resp.Body.String())
		}
	}
	attempt, err := persistentid.FromRef("payment-attempt", orderID)
	if err != nil {
		t.Fatal(err)
	}
	{
		// A second signed session reopens this exact original CREATED attempt.
		// Exercise the real owning route with a sealed synthetic transport; no bank call.
		cert := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("unexpected TLS network request") }))
		defer cert.Close()
		ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Certificate().Raw})
		material := academyBankSellerSecret{TerminalKey: terminal, Password: "synthetic-private-password", SellerRef: beneficiary, CommercialOwnerRef: org, PaymentRecipientRef: beneficiary, PlatformRole: "MARKETPLACE_INTERMEDIARY", FiscalResponsibilityRef: beneficiary, RefundResponsibilityRef: beneficiary, PayoutBeneficiaryRef: beneficiary, LegalPolicyVersion: "ci-legal-v1", PricingPolicyVersion: "ci-price-v1", CommissionPolicyVersion: "ci-commission-v1", RoutingPolicyVersion: "ci-route-v1", FiscalTaxation: "osn", ReceiptTax: "none", ReceiptPaymentObject: "service", ReceiptEmail: "synthetic@example.invalid", Description: "Synthetic consultation checkout"}
		var initialCalls atomic.Int32
		wrapper := &resumeCheckoutTestStore{Checker: store, deps: consultationCheckoutDeps{checkoutEnabled: true, webhookEnabled: true, loadSeller: func(c, k, d string) (academyBankSellerSecret, error) {
			if c != config || k != terminal || d != strings.Repeat("a", 64) {
				return academyBankSellerSecret{}, errors.New("binding mismatch")
			}
			return material, nil
		}, loadCA: func() ([]byte, error) { return ca, nil }, verifiedBankTransport: func(s academyBankSellerSecret, k string) (*payments.TBankAcquiring, error) {
			return payments.NewTBankAcquiring(k, s.Password, &http.Client{Transport: waitlistBankTransport(func(r *http.Request) (*http.Response, error) {
				initialCalls.Add(1)
				var body map[string]any
				if r.URL.String() != "https://securepay.tinkoff.ru/v2/Init" || json.NewDecoder(r.Body).Decode(&body) != nil || body["OrderId"] != orderID || body["Amount"] != float64(offer.PriceMinor) || payments.VerifyTBankNotificationToken(body, s.Password) != nil {
					t.Errorf("wrong immutable checkout snapshot")
				}
				return nil, errors.New("synthetic transport uncertainty after SENT")
			})})
		}}}
		resumeService, e := demand.NewLiveServiceWithStoresAndSpecialists(nil, store, wrapper, store)
		if e != nil {
			t.Fatal(e)
		}
		resumeAPI := httpapi.New(httpapi.Options{Demand: resumeService, Specialists: store, ClientPersonal: store, ClientSessionKey: key})
		resumeCall := func(method, path, body string, owner *http.Cookie) *httptest.ResponseRecorder {
			r := httptest.NewRequest(method, path, strings.NewReader(body))
			if owner != nil {
				r.AddCookie(owner)
			}
			w := httptest.NewRecorder()
			resumeAPI.ServeHTTP(w, r)
			return w
		}
		secondPayload := "v2." + base64.RawURLEncoding.EncodeToString([]byte(fmt.Sprintf("%s|%s|%d", intent.ClientIdentityID, id(), time.Now().Add(time.Hour).Unix())))
		secondMAC := hmac.New(sha256.New, key)
		_, _ = secondMAC.Write([]byte(secondPayload))
		secondDevice := &http.Cookie{Name: "__Host-apgic_session", Value: secondPayload + "." + base64.RawURLEncoding.EncodeToString(secondMAC.Sum(nil))}
		orderPath := "/v1/bookings/" + booked.ID + "/order"
		read := resumeCall("GET", orderPath, "", secondDevice)
		var initial demand.OrderStatus
		if read.Code != 200 || json.Unmarshal(read.Body.Bytes(), &initial) != nil || initial.OrderID != orderID || initial.AmountMinor != offer.PriceMinor || initial.PaymentAttemptState != "CREATED" {
			t.Fatalf("cross-device immutable order projection %d %s", read.Code, read.Body.String())
		}
		if read := resumeCall("GET", orderPath, "", foreignCookie); read.Code != 404 {
			t.Fatalf("foreign order exposed %d", read.Code)
		}
		optionsPath := "/v1/slot-holds/" + hold.ID + "/checkout-options"
		read = resumeCall("GET", optionsPath, "", secondDevice)
		var listed struct {
			Options []demand.CheckoutOption `json:"options"`
		}
		if read.Code != 200 || json.Unmarshal(read.Body.Bytes(), &listed) != nil || len(listed.Options) != 1 || !listed.Options[0].ResumeCreated || listed.Options[0].ResumeOrderID != orderID || listed.Options[0].AmountMinor != offer.PriceMinor {
			t.Fatalf("resume options %d %s", read.Code, read.Body.String())
		}
		if os.Getenv("APGIC_RUN_CONSULTATION_RESUME_BROWSER") == "1" {
			server := httptest.NewServer(resumeAPI)
			defer server.Close()
			signed := func(cookie *http.Cookie) string { return cookie.Name + "=" + cookie.Value }
			fixture, _ := json.Marshal(map[string]string{"owner": signed(secondDevice), "foreign": signed(foreignCookie), "booking": booked.ID, "order": orderID, "hold": hold.ID, "expires": hold.ExpiresAt.Format(time.RFC3339)})
			harness, e := filepath.Abs("../../../apps/web/e2e/consultation-checkout-resume-real.mjs")
			if e != nil {
				t.Fatal(e)
			}
			runCtx, stop := context.WithTimeout(ctx, 2*time.Minute)
			defer stop()
			cmd := execCommand.CommandContext(runCtx, "node", harness)
			cmd.Env = append(os.Environ(), "APGIC_CHECKOUT_RESUME_ORIGIN="+server.URL, "APGIC_CHECKOUT_RESUME_FIXTURE="+string(fixture))
			output, e := cmd.CombinedOutput()
			if e != nil {
				t.Fatalf("real signed resume browser %v %s", e, output)
			}
			t.Logf("%s", output)
		}
		resumeBody := func(orderID string, amount int64) string {
			return fmt.Sprintf(`{"hold_id":"%s","method_code":"BANK_CARD","amount_minor":%d,"currency":"RUB","expected_order_id":"%s"}`, hold.ID, amount, orderID)
		}
		for _, bad := range []struct {
			cookie *http.Cookie
			order  string
			amount int64
		}{{foreignCookie, orderID, offer.PriceMinor}, {cookie, id(), offer.PriceMinor}, {cookie, orderID, offer.PriceMinor + 1}} {
			if r := resumeCall("POST", "/v1/checkout-instructions", resumeBody(bad.order, bad.amount), bad.cookie); r.Code < 400 {
				t.Fatalf("invalid resume accepted %d", r.Code)
			}
		}
		if initialCalls.Load() != 0 {
			t.Fatal("invalid resume reached PSP")
		}
		results := make(chan int, 2)
		for _, device := range []*http.Cookie{cookie, secondDevice} {
			go func(device *http.Cookie) {
				results <- resumeCall("POST", "/v1/checkout-instructions", resumeBody(orderID, offer.PriceMinor), device).Code
			}(device)
		}
		for i := 0; i < 2; i++ {
			if status := <-results; status < 400 {
				t.Fatalf("uncertain transport reported success %d", status)
			}
		}
		if initialCalls.Load() != 1 {
			t.Fatalf("one-shot durable Init count=%d", initialCalls.Load())
		}
		read = resumeCall("GET", orderPath, "", cookie)
		if read.Code != 200 || json.Unmarshal(read.Body.Bytes(), &initial) != nil || initial.PaymentAttemptState != "SENT" || initial.OrderID != orderID {
			t.Fatalf("SENT readback %d %s", read.Code, read.Body.String())
		}
		read = resumeCall("GET", optionsPath, "", cookie)
		if read.Code != 200 || json.Unmarshal(read.Body.Bytes(), &listed) != nil || len(listed.Options) != 0 {
			t.Fatalf("repeat option exposed %d %s", read.Code, read.Body.String())
		}
		if r := resumeCall("POST", "/v1/checkout-instructions", resumeBody(orderID, offer.PriceMinor), cookie); r.Code < 400 || initialCalls.Load() != 1 {
			t.Fatal("second Init after SENT")
		}
		var countOrders, countAttempts int
		if err := store.db.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM orders WHERE booking_id=$1::uuid),(SELECT count(*) FROM payment_attempts WHERE order_id=$2::uuid)`, booked.ID, orderID).Scan(&countOrders, &countAttempts); err != nil || countOrders != 1 || countAttempts != 1 {
			t.Fatalf("immutable checkout count %d/%d %v", countOrders, countAttempts, err)
		}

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
	// The confirmation intent is atomic with capture, survives a new Checker,
	// and is read through the authenticated existing fulfillment endpoint.
	noticeReply := call("GET", "/v1/bookings/"+booked.ID+"/fulfillment", "", cookie)
	var fulfillment struct {
		Notice *demand.BookingNotice `json:"notice"`
	}
	if noticeReply.Code != 200 || json.Unmarshal(noticeReply.Body.Bytes(), &fulfillment) != nil || fulfillment.Notice == nil || fulfillment.Notice.Purpose != "BOOKING_CONFIRMED" || !fulfillment.Notice.Transactional {
		t.Fatalf("durable booking notice not exposed: %d %.500s", noticeReply.Code, noticeReply.Body.String())
	}
	if forbidden := call("GET", "/v1/bookings/"+booked.ID+"/fulfillment", "", foreignCookie); forbidden.Code != 404 {
		t.Fatalf("foreign fulfillment notice exposed: %d", forbidden.Code)
	}
	readNotices := func(handler http.Handler, actorCookie *http.Cookie, purpose string, want int) clientpersonal.BookingNotice {
		t.Helper()
		req := httptest.NewRequest("GET", "/v1/client/booking-notices", nil)
		if actorCookie != nil {
			req.AddCookie(actorCookie)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != want || rec.Header().Get("Cache-Control") != "private, no-store" {
			t.Fatalf("booking notices %d want %d %s", rec.Code, want, rec.Body.String())
		}
		if want != 200 {
			return clientpersonal.BookingNotice{}
		}
		var page clientpersonal.BookingNoticePage
		if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
			t.Fatal(err)
		}
		for _, item := range page.Items {
			if item.BookingID == booked.ID && item.Purpose == purpose {
				return item
			}
		}
		if purpose != "" {
			t.Fatalf("notice %s unavailable: %+v", purpose, page)
		}
		if len(page.Items) != 0 {
			t.Fatal("foreign notices leaked")
		}
		return clientpersonal.BookingNotice{}
	}
	confirmedNotice := readNotices(api, cookie, "BOOKING_CONFIRMED", 200)
	if confirmedNotice.ID != fulfillment.Notice.ID || confirmedNotice.RecipientRole != "CLIENT" || len(confirmedNotice.Deliveries) != 0 {
		t.Fatalf("incorrect canonical confirmation: %+v", confirmedNotice)
	}
	readNotices(api, foreignCookie, "", 200)
	readNotices(api, nil, "", 401)
	restarted, err := Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer restarted.Close()
	readPersonalPurchase(cookie, api, true, "SUCCEEDED")
	denyClientWithdrawal("CONFIRMED")
	readPersonalPurchase(foreignCookie, api, false, "")
	restartAPI := httpapi.New(httpapi.Options{ClientPersonal: restarted, ClientSessionKey: key})
	readPersonalPurchase(cookie, restartAPI, true, "SUCCEEDED")
	storedNotice, err := restarted.LiveBookingNotice(booked.ID, intent.ClientIdentityID)
	if err != nil || storedNotice == nil || storedNotice.ID != fulfillment.Notice.ID {
		t.Fatalf("restart notice differs %+v %v", storedNotice, err)
	}
	if workspaceProof {
		proveSpecialistWorkspaceJourney(t, store, service, booked.ID, specialistIdentityID, cookie, foreignCookie, key, source.StartsAt, "confirmed")
		return
	}
	if mediaProof {
		if delay := time.Until(source.StartsAt.Add(-14 * time.Minute)); delay > 0 {
			time.Sleep(delay)
		}
		proveDirectCaptureMedia(t, store, booked.ID, intent.ClientIdentityID)
		return
	}
	if technicalProof {
		proveTechnicalFailureReport(t, store, service, booked.ID, intent.ClientIdentityID, specialistIdentityID, foreignIntent.ClientIdentityID, cookie, foreignCookie, key, source.StartsAt)
		return
	}
	if feedbackProof {
		proveLiveFeedbackAfterSlot(t, store, service, booked.ID, intent.ClientIdentityID, specialistIdentityID, foreignIntent.ClientIdentityID, cookie, foreignCookie, key, source.StartsAt, source.EndsAt)
		return
	}
	if refundProof {
		// Exercise the existing undelivered-booking refund owner in an isolated
		// database. No outgoing Cancel call: the SENT state is a synthetic fixture.
		tx, e := store.db.BeginTx(ctx, nil)
		if e != nil {
			t.Fatal(e)
		}
		if e = requestUndeliveredBankRefundsTx(ctx, tx, "", booked.ID, specialistIdentityID, "deletion-specialist-undelivered-v1", "SPECIALIST_ACCOUNT_DELETION", "CONFIRMED_SPECIALIST_ACCOUNT_DELETION", "deletion"); e != nil {
			tx.Rollback()
			t.Fatal(e)
		}
		if e = tx.Commit(); e != nil {
			t.Fatal(e)
		}
		denyTx, err := store.db.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		err = requireCapturedConsultationEntitlement(ctx, denyTx, booked.ID)
		denyTx.Rollback()
		if !errors.Is(err, ErrConsultationProviderPayload) {
			t.Fatalf("refunding booking media admitted: %v", err)
		}
		readRefund := func(handler http.Handler, expected string, verified bool) {
			t.Helper()
			purchases := readConsultationPurchaseHistoryProof(t, handler, cookie, intent.ClientIdentityID, "", 20, 200)
			if len(purchases.Items) != 1 || purchases.Items[0].OrderID != orderID || purchases.Items[0].BookingID != booked.ID || purchases.Items[0].Purchase.RefundState != expected || (purchases.Items[0].Purchase.RefundVerifiedMinor != nil) != verified {
				t.Fatalf("purchase-only refund readback %+v", purchases)
			}
			if verified && (*purchases.Items[0].Purchase.RefundVerifiedMinor != offer.PriceMinor || purchases.Items[0].Purchase.RefundNotificationState != "INTENT_CREATED_TRANSPORT_BLOCKED") {
				t.Fatalf("verified purchase-only refund %+v", purchases)
			}
			r := httptest.NewRequest(http.MethodGet, "/v1/client/personal", nil)
			r.AddCookie(cookie)
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, r)
			detail := call(http.MethodGet, "/v1/bookings/"+booked.ID+"/order", "", cookie)
			var order demand.OrderStatus
			if detail.Code != 200 || json.Unmarshal(detail.Body.Bytes(), &order) != nil || order.PaymentState != "CAPTURED" || string(order.RefundState) != expected {
				t.Fatalf("shared refund order readback %d %s", detail.Code, detail.Body.String())
			}
			var view clientpersonal.View
			if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &view) != nil {
				t.Fatalf("refund history %d %s", w.Code, w.Body.String())
			}
			for _, row := range view.History {
				if row.ID == booked.ID {
					p := row.Purchase
					if row.State != "CANCELLED" || p == nil || !p.PaymentVerified || p.RefundState != expected || p.RequiresReconciliation || (p.RefundVerifiedMinor != nil) != verified || (verified && (*p.RefundVerifiedMinor != offer.PriceMinor || p.RefundNotificationState != "INTENT_CREATED_TRANSPORT_BLOCKED")) || (!verified && p.RefundNotificationState != "") {
						t.Fatalf("refund state %+v", p)
					}
					return
				}
			}
			t.Fatal("cancelled consultation missing from history")
		}
		readRefund(restartAPI, "REQUESTED", false)
		var refund string
		if e = store.db.QueryRowContext(ctx, "SELECT id::text FROM refund_requests WHERE order_id=$1::uuid", orderID).Scan(&refund); e != nil {
			t.Fatal(e)
		}
		t.Setenv("APGIC_TBANK_ACADEMY_REFUND_ENABLED", "false")
		t.Setenv("APGIC_TBANK_CONSULTATION_REFUND_ENABLED", "false")
		t.Setenv("APGIC_TBANK_LIVE_EVENT_REFUND_ENABLED", "true")
		if e = store.executeApprovedBankRefund(ctx, refund, func(context.Context, string, string, string) (bankRefundCanceller, error) {
			t.Fatal("event flag dispatched consultation refund")
			return nil, errors.New("cross-scope transport")
		}); !errors.Is(e, academy.ErrConflict) {
			t.Fatalf("event flag selected consultation refund %v", e)
		}
		t.Setenv("APGIC_TBANK_LIVE_EVENT_REFUND_ENABLED", "false")
		// A pending refund is not notification evidence.
		exec("SELECT apgic_record_live_refund_notice($1::uuid)", refund)
		var early int
		if e = store.db.QueryRowContext(ctx, "SELECT count(*) FROM notification_intents WHERE refund_request_id=$1::uuid", refund).Scan(&early); e != nil || early != 0 {
			t.Fatalf("pending refund notice %d %v", early, e)
		}
		if _, e = store.db.ExecContext(ctx, `INSERT INTO notification_intents(id,booking_id,refund_request_id,purpose,idempotency_key,transactional,data_class,channel_policy_version,created_at)
		 VALUES(gen_random_uuid(),$1::uuid,$2::uuid,'BOOKING_REFUND_CONFIRMED','forged-refund-intent',true,'TRANSACTIONAL_BOOKING','notification-v1',now())`, booked.ID, refund); e == nil || !strings.Contains(e.Error(), "refund notification requires") {
			t.Fatalf("forged refund intent: %v", e)
		}
		exec("UPDATE refund_requests SET state='SENT',provider_reference=$2,updated_at=now() WHERE id=$1::uuid", refund, "tbank/"+terminal+"/123456")
		readRefund(restartAPI, "SENT", false)
		delete(fields, "Token")
		fields["Status"] = "REFUNDED"
		token, e = payments.TBankToken(fields, secret)
		if e != nil {
			t.Fatal(e)
		}
		fields["Token"] = token
		signed, e = json.Marshal(fields)
		if e != nil {
			t.Fatal(e)
		}
		if e = store.AcademyCommitBankRefund(ctx, orderID, signed, bank); e != nil {
			t.Fatal(e)
		}
		if e = store.AcademyCommitBankRefund(ctx, orderID, signed, bank); e != nil {
			t.Fatal(e)
		}
		readRefund(restartAPI, "SUCCEEDED", true)
		if os.Getenv("APGIC_RUN_SPECIALIST_WORKSPACE_BROWSER") == "1" {
			proveSpecialistWorkspaceJourney(t, store, service, booked.ID, specialistIdentityID, cookie, foreignCookie, key, source.StartsAt, "cancelled")
		}
		var count int
		if e = store.db.QueryRowContext(ctx, "SELECT count(*) FROM refund_effects WHERE refund_request_id=$1::uuid", refund).Scan(&count); e != nil || count != 1 {
			t.Fatalf("refund replay %d %v", count, e)
		}
		// Historical replay through the same owner converges on one intent; no
		// external delivery can be admitted before a certified transport.
		exec("SELECT apgic_record_live_refund_notice($1::uuid)", refund)
		var noticeID string
		var intents, deliveries int
		if e = store.db.QueryRowContext(ctx, `SELECT count(*),min(i.id::text),(SELECT count(*) FROM notification_deliveries d JOIN notification_intents n ON n.id=d.intent_id WHERE n.refund_request_id=$1::uuid)
		 FROM notification_intents i WHERE i.refund_request_id=$1::uuid AND i.booking_id=$2::uuid AND i.purpose='BOOKING_REFUND_CONFIRMED'`, refund, booked.ID).Scan(&intents, &noticeID, &deliveries); e != nil || intents != 1 || deliveries != 0 {
			t.Fatalf("refund notice intents=%d deliveries=%d %v", intents, deliveries, e)
		}
		refundNotice := readNotices(restartAPI, cookie, "BOOKING_REFUND_CONFIRMED", 200)
		if refundNotice.ID != noticeID || refundNotice.RecipientRole != "CLIENT" || len(refundNotice.Deliveries) != 0 {
			t.Fatalf("refund notice incorrect %+v", refundNotice)
		}
		if _, e = store.db.ExecContext(ctx, "INSERT INTO notification_deliveries(intent_id) VALUES($1::uuid)", noticeID); e == nil || !strings.Contains(e.Error(), "refund notification transport is not configured") {
			t.Fatalf("uncertified refund delivery admitted %v", e)
		}
		admin := id()
		exec("INSERT INTO identities(id) VALUES($1::uuid)", admin)
		if _, e = store.PlatformAdminRecords(ctx, admin, "notifications", ""); e == nil {
			t.Fatal("ungranted admin read")
		}
		if e = store.SetPlatformAdminGrant(ctx, admin, "ci-operator", "synthetic-refund-notice", false); e != nil {
			t.Fatal(e)
		}
		raw, e := store.PlatformAdminRecords(ctx, admin, "notifications", "")
		if e != nil || !strings.Contains(string(raw), noticeID) || !strings.Contains(string(raw), "TRANSPORT_NOT_CONFIGURED") || !strings.Contains(string(raw), "refund:"+refund) {
			t.Fatalf("admin notice read %s %v", raw, e)
		}
		// A cold interactive admin snapshot must not inherit the server's
		// expensive JIT setup, nor modify the next operation's session policy.
		// Constrain this isolated pool to one connection to prove restoration
		// on the very connection that completed the authorized operation.
		store.db.SetMaxOpenConns(1)
		exec("SET jit = on")
		var backendBefore, backendAfter int
		if e = store.db.QueryRowContext(ctx, "SELECT pg_backend_pid()").Scan(&backendBefore); e != nil {
			t.Fatal(e)
		}
		operations, e := store.PlatformAdminOperations(ctx, admin, "")
		var stats struct {
			Counts map[string]int `json:"counts"`
		}
		if e != nil || json.Unmarshal(operations, &stats) != nil || stats.Counts["refund_notices_transport_blocked"] != 1 {
			t.Fatalf("admin refund notice count %s %v", operations, e)
		}
		var jitSetting string
		if e = store.db.QueryRowContext(ctx, "SELECT pg_backend_pid(),current_setting('jit')").Scan(&backendAfter, &jitSetting); e != nil || backendAfter != backendBefore || jitSetting != "on" {
			t.Fatalf("admin snapshot changed session JIT policy: before=%d after=%d jit=%s err=%v", backendBefore, backendAfter, jitSetting, e)
		}
		if e = store.SetPlatformAdminGrant(ctx, admin, "ci-operator", "synthetic-refund-notice-revoke", true); e != nil {
			t.Fatal(e)
		}
		if _, e = store.PlatformAdminRecords(ctx, admin, "notifications", ""); e == nil {
			t.Fatal("revoked admin read")
		}
		readPersonalPurchase(foreignCookie, restartAPI, false, "")
		return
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
	var calendarUID string
	readCalendar := func(owner *http.Cookie, want time.Time, revision int) string {
		t.Helper()
		w := call("GET", calendarPath, "", owner)
		body := w.Body.String()
		if w.Code != 200 || w.Header().Get("Content-Type") != "text/calendar; charset=utf-8" || w.Header().Get("Cache-Control") != "private, no-store" ||
			w.Header().Get("Content-Disposition") != "attachment; filename=apgic-appointment.ics" ||
			!strings.Contains(body, "DTSTART:"+want.UTC().Format("20060102T150405Z")+"\r\n") ||
			!strings.Contains(body, "DTEND:"+want.Add(source.EndsAt.Sub(source.StartsAt)).UTC().Format("20060102T150405Z")+"\r\n") ||
			!strings.Contains(body, fmt.Sprintf("SEQUENCE:%d\r\n", revision)) ||
			strings.Contains(body, booked.ID) || strings.Contains(body, orderID) || strings.Contains(body, specialistIdentityID) {
			t.Fatalf("calendar export mismatch %d %s", w.Code, body)
		}
		for _, line := range strings.Split(body, "\r\n") {
			if strings.HasPrefix(line, "UID:") {
				if calendarUID != "" && calendarUID != line {
					t.Fatal("changing calendar UID across a canonical schedule revision or participants")
				}
				calendarUID = line
				return body
			}
		}
		t.Fatal("calendar UID missing")
		return ""
	}
	readCalendar(cookie, source.StartsAt, 0)
	original := decodeOrder()
	if original.BookingState != "CONFIRMED" || original.PaymentState != "CAPTURED" || original.OrderID != orderID {
		t.Fatalf("order before transfer: %+v", original)
	}
	if os.Getenv("APGIC_RUN_WAITLIST_RECOVERY_BROWSER") == "1" {
		server := httptest.NewServer(api)
		defer server.Close()
		signed := func(c *http.Cookie) string { return c.Name + "=" + c.Value }
		payload, _ := json.Marshal(map[string]string{"owner": signed(cookie), "foreign": signed(foreignCookie), "ownerID": intent.ClientIdentityID, "foreignID": foreignIntent.ClientIdentityID, "booking": booked.ID, "intent": intent.ID, "specialist": profile.ID, "starts": source.StartsAt.Format(time.RFC3339Nano)})
		harness, e := filepath.Abs("../../../apps/web/e2e/waitlist-recovery-real.mjs")
		if e != nil {
			t.Fatal(e)
		}
		runCtx, stop := context.WithTimeout(ctx, 2*time.Minute)
		defer stop()
		cmd := execCommand.CommandContext(runCtx, "node", harness)
		cmd.Env = append(os.Environ(), "APGIC_WAITLIST_RECOVERY_ORIGIN="+server.URL, "APGIC_WAITLIST_RECOVERY_FIXTURE="+string(payload))
		output, e := cmd.CombinedOutput()
		if e != nil {
			t.Fatalf("real waitlist preference journey %v %s", e, output)
		}
		t.Logf("%s", output)
		if final := decodeOrder(); *final != *original {
			t.Fatal("preference mutation changed the original purchase")
		}
	}
	// A stale device cannot rearm a preference for a different booking
	// incarnation. The exact observed start is equivalent across offsets.
	waitBody := func(before time.Time) string {
		return fmt.Sprintf(`{"mode":"EARLIER","booking_id":%q,"before":%q}`, booked.ID, before.Format(time.RFC3339Nano))
	}
	if stale := call("POST", "/v1/client/waitlist", waitBody(source.StartsAt.Add(time.Minute)), cookie); stale.Code != 400 {
		t.Fatalf("stale preference accepted %d %.300s", stale.Code, stale.Body.String())
	}
	w := call("POST", "/v1/client/waitlist", waitBody(source.StartsAt.In(time.FixedZone("UTC+3", 3*60*60))), cookie)
	var wait demand.WaitRequest
	if w.Code != 201 || json.Unmarshal(w.Body.Bytes(), &wait) != nil || !wait.Before.Equal(source.StartsAt) {
		t.Fatalf("create waitlist %d %.300s", w.Code, w.Body.String())
	}
	if _, e := store.QueueWaitlistAvailability(ctx, 10); e != nil {
		t.Fatalf("canonical availability episode: %v", e)
	}
	var noticeAt time.Time
	if e := store.db.QueryRowContext(ctx, `SELECT availability_notified_at FROM client_waitlist WHERE id=$1::uuid`, wait.ID).Scan(&noticeAt); e != nil {
		t.Fatalf("canonical availability episode absent: %v", e)
	}
	if stale := call("POST", "/v1/client/waitlist", waitBody(source.StartsAt.Add(-time.Minute)), cookie); stale.Code != 400 {
		t.Fatalf("stale existing preference accepted %d %.300s", stale.Code, stale.Body.String())
	}
	var checked bool
	if e := store.db.QueryRowContext(ctx, `SELECT availability_checked_at IS NOT NULL AND before_at=$2 AND availability_notified_at=$3 FROM client_waitlist WHERE id=$1::uuid`, wait.ID, source.StartsAt, noticeAt).Scan(&checked); e != nil || !checked {
		t.Fatalf("stale request changed canonical preference: %v %v", checked, e)
	}
	legacy := call("POST", "/v1/client/waitlist", fmt.Sprintf(`{"mode":"EARLIER","booking_id":%q}`, booked.ID), cookie)
	var replay demand.WaitRequest
	if legacy.Code != 201 || json.Unmarshal(legacy.Body.Bytes(), &replay) != nil || replay.ID != wait.ID || !replay.Before.Equal(wait.Before) {
		t.Fatalf("legacy exact preference replay %d %.300s", legacy.Code, legacy.Body.String())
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
	if purchaseHistoryProof {
		secondHold, e := service.AcquireHold(intent.ID, later.ID, intent.ClientIdentityID)
		if e != nil {
			t.Fatal(e)
		}
		created := time.Now().UTC()
		secondBooking, e := booking.New(secondHold.BookingID, later.ID, secondHold.ID, intent.ClientIdentityID, secondHold.ExpiresAt, later.StartsAt, later.EndsAt, created)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = secondBooking.Transition(booking.StatePendingPayment, created); e != nil {
			t.Fatal(e)
		}
		draft := order
		draft.ID = id()
		draft.BookingID = secondBooking.ID
		draft.CapturedAt = created
		secondOrder, e := commerce.NewOrderSnapshot(draft)
		if e != nil {
			t.Fatal(e)
		}
		secondInstruction := *instruction
		secondInstruction.ID = id()
		secondInstruction.HoldID = secondHold.ID
		secondInstruction.BookingID = secondBooking.ID
		secondInstruction.OrderID = secondOrder.ID
		if reason, e := store.CreateCheckout(demand.CheckoutPersistence{Booking: secondBooking, Instruction: &secondInstruction, LegalSnapshot: legalSnapshot, Order: secondOrder, ProviderConfigID: config, RoutingPolicyVersion: "ci-route-v1", DecidedAt: created}); e != nil || reason != "BOOK_CREATED" {
			t.Fatalf("second uncharged order %s %v", reason, e)
		}
		proveConsultationPurchaseHistory(t, store, api, cookie, foreignCookie, intent.ClientIdentityID, foreignIntent.ClientIdentityID, specialistIdentityID, orderID, secondOrder.ID, booked.ID, purchaseCreation, source.StartsAt, target.StartsAt)
		return
	}
	// Same paid booking: both participants can initiate, only the other can
	// accept. The first minute shift overlaps its original duration.
	sign := func(identity string) *http.Cookie {
		payload := "v2." + base64.RawURLEncoding.EncodeToString([]byte(fmt.Sprintf("%s|%s|%d", identity, id(), time.Now().Add(time.Hour).Unix())))
		mac := hmac.New(sha256.New, key)
		mac.Write([]byte(payload))
		return &http.Cookie{Name: "__Host-apgic_session", Value: payload + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))}
	}
	specialistCookie := sign(specialistIdentityID)
	if got := readNotices(api, cookie, "BOOKING_RESCHEDULED", 200); got.RecipientRole != "CLIENT" {
		t.Fatal(got)
	}
	if got := readNotices(api, specialistCookie, "BOOKING_RESCHEDULED_SPECIALIST", 200); got.RecipientRole != "SPECIALIST" {
		t.Fatal(got)
	}
	proposalPath := "/v1/bookings/" + booked.ID + "/reschedule-requests"
	propose := func(owner *http.Cookie, op string, at time.Time, anchor ...time.Time) *httptest.ResponseRecorder {
		body := fmt.Sprintf(`{"proposed_start":%q}`, at.Format(time.RFC3339))
		if len(anchor) == 2 {
			body = fmt.Sprintf(`{"proposed_start":%q,"expected_original_start":%q,"expected_original_end":%q}`, at.Format(time.RFC3339), anchor[0].Format(time.RFC3339), anchor[1].Format(time.RFC3339))
		}
		r := httptest.NewRequest("POST", proposalPath, strings.NewReader(body))
		r.Header.Set("Idempotency-Key", op)
		r.AddCookie(owner)
		w := httptest.NewRecorder()
		api.ServeHTTP(w, r)
		return w
	}
	decide := func(owner *http.Cookie, op, decision string) *httptest.ResponseRecorder {
		return call("POST", proposalPath+"/"+op+"/decision", fmt.Sprintf(`{"decision":%q}`, decision), owner)
	}
	readTime := func() time.Time {
		var v demand.BookingStatus
		w := call("GET", "/v1/bookings/"+booked.ID, "", cookie)
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &v) != nil || v.StartsAt == nil {
			t.Fatalf("booking read %d %s", w.Code, w.Body.String())
		}
		return *v.StartsAt
	}
	// The participant view must reflect the current canonical booking, not
	// a historical accepted request or a proposed-but-unaccepted appointment.
	readParticipantSnapshot := func(owner *http.Cookie, want time.Time) specialist.RescheduleSnapshot {
		t.Helper()
		var snapshot specialist.RescheduleSnapshot
		w := call("GET", proposalPath, "", owner)
		if w.Code != 200 || w.Header().Get("Cache-Control") != "private, no-store" || json.Unmarshal(w.Body.Bytes(), &snapshot) != nil ||
			snapshot.Booking.BookingID != booked.ID || snapshot.Booking.State != "CONFIRMED" || !snapshot.Booking.StartsAt.Equal(want) ||
			!snapshot.Booking.EndsAt.Equal(want.Add(target.EndsAt.Sub(target.StartsAt))) || snapshot.Requests == nil {
			t.Fatalf("participant canonical snapshot %d %s", w.Code, w.Body.String())
		}
		return snapshot
	}
	readParticipantSnapshot(cookie, target.StartsAt)
	readParticipantSnapshot(specialistCookie, target.StartsAt)
	if readCalendar(cookie, target.StartsAt, 1) != readCalendar(specialistCookie, target.StartsAt, 1) {
		t.Fatal("participant calendar exports diverged")
	}

	// One confirmed daily consultation does not count twice during its own move.
	if err = store.SaveSchedulePolicy(ctx, specialistIdentityID, specialist.SchedulePolicy{Timezone: "UTC", WorkingDays: 127, StartMinute: 0, EndMinute: 1440, MaxMeetings: 1}); err != nil {
		t.Fatal(err)
	}
	current := target.StartsAt
	// An earlier proposal from A must not become live merely because later
	// agreed transfers bring the same booking back to slot A.
	staleOp := id()
	if w = propose(cookie, staleOp, current.Add(23*time.Minute)); w.Code != 201 {
		t.Fatalf("original pending proposal %d %s", w.Code, w.Body.String())
	}
	type shift struct {
		specialist bool
		offset     time.Duration
	}
	moves := []shift{}
	for _, specialistInitiates := range []bool{false, true} {
		for _, delta := range []time.Duration{7 * time.Minute, -11 * time.Minute, 2 * time.Hour, -2 * time.Hour, 3 * 24 * time.Hour, -3 * 24 * time.Hour, 2*24*time.Hour + time.Hour + 13*time.Minute} {
			moves = append(moves, shift{specialistInitiates, delta}, shift{specialistInitiates, -delta})
		}
	}
	for i, move := range moves {
		next := current.Add(move.offset)
		proposer, approver := cookie, specialistCookie
		if move.specialist {
			proposer, approver = approver, proposer
		}
		op := id()
		originalEnd := current.Add(target.EndsAt.Sub(target.StartsAt))
		if w = propose(proposer, id(), next, current.Add(time.Minute), originalEnd.Add(time.Minute)); w.Code != 409 {
			t.Fatalf("stale relative anchor %d %s", w.Code, w.Body.String())
		}
		if w = propose(foreignCookie, id(), next, current, originalEnd); w.Code != 404 {
			t.Fatalf("foreign relative proposal %d %s", w.Code, w.Body.String())
		}
		w = propose(proposer, op, next, current, originalEnd)
		if w.Code != 201 {
			t.Fatalf("proposal %d %d %s", i, w.Code, w.Body.String())
		}
		if !readTime().Equal(current) {
			t.Fatal("proposal changed booking ahead of agreement")
		}
		if w = propose(proposer, op, next, current, originalEnd); w.Code != 201 {
			t.Fatalf("relative replay %d %s", w.Code, w.Body.String())
		}
		if w = propose(proposer, op, next, current.Add(time.Minute), originalEnd.Add(time.Minute)); w.Code != 409 {
			t.Fatalf("replay with changed anchor %d %s", w.Code, w.Body.String())
		}

		readParticipantSnapshot(proposer, current)
		readParticipantSnapshot(approver, current)
		readCalendar(proposer, current, 1+i)
		readCalendar(approver, current, 1+i)

		if w = decide(proposer, op, "ACCEPTED"); w.Code == 200 {
			t.Fatal("proposer self-approved")
		}
		if w = call("GET", proposalPath, "", foreignCookie); w.Code != 404 {
			t.Fatalf("foreign request read %d", w.Code)
		}
		if w = decide(foreignCookie, op, "ACCEPTED"); w.Code == 200 {
			t.Fatal("foreign acceptance")
		}
		for retry := 0; retry < 2; retry++ {
			w = decide(approver, op, "ACCEPTED")
			if w.Code != 200 {
				t.Fatalf("participant transfer %d/%d %d %s", i, retry, w.Code, w.Body.String())
			}
			var accepted specialist.RescheduleRequest
			if json.Unmarshal(w.Body.Bytes(), &accepted) != nil || accepted.State != "ACCEPTED" || !accepted.ProposedStart.Equal(next) {
				t.Fatalf("incorrect accepted state %s", w.Body.String())
			}
		}
		if !readTime().Equal(next) {
			t.Fatal("actual booking time differs from agreed time")
		}
		for _, owner := range []*http.Cookie{proposer, approver} {
			snapshot := readParticipantSnapshot(owner, next)
			found := false
			for _, q := range snapshot.Requests {
				if q.ID == op && q.State == "ACCEPTED" {
					found = true
				}
			}
			if !found {
				t.Fatal("remote acceptance missing from canonical appointment snapshot")
			}
		}
		readCalendar(proposer, next, 2+i)
		readCalendar(approver, next, 2+i)
		if final := decodeOrder(); *final != *original {
			t.Fatalf("order changed %+v", final)
		}
		current = next
	}
	// All pairs returned to the starting time, but the hold incarnation
	// changed. The previous request must stay stale in both signed views
	// and acceptance must neither move the booking nor touch the order.
	if !current.Equal(target.StartsAt) {
		t.Fatal("transfer matrix did not return to its initial slot")
	}
	for _, owner := range []*http.Cookie{cookie, specialistCookie} {
		var state struct {
			Requests []specialist.RescheduleRequest `json:"requests"`
		}
		w = call("GET", proposalPath, "", owner)
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &state) != nil {
			t.Fatalf("requests %d %s", w.Code, w.Body.String())
		}
		found := false
		for _, q := range state.Requests {
			if q.ID == staleOp {
				found = q.State == "STALE"
			}
		}
		if !found {
			t.Fatal("old proposal resurrected after the slot was reused")
		}
	}
	if w = decide(specialistCookie, staleOp, "ACCEPTED"); w.Code != 409 {
		t.Fatalf("stale proposal accepted after slot reuse %d %s", w.Code, w.Body.String())
	}
	if !readTime().Equal(current) {
		t.Fatal("stale proposal changed booking")
	}
	if final := decodeOrder(); *final != *original {
		t.Fatal("stale proposal changed order")
	}
	var retiredAvailable int
	if err = store.db.QueryRowContext(ctx, `SELECT count(*) FROM booking_slots s WHERE s.specialist_identity_id=$1 AND s.retired AND EXISTS(SELECT 1 FROM booking_holds h WHERE h.slot_id=s.id AND h.state='ACTIVE')`, specialistIdentityID).Scan(&retiredAvailable); err != nil || retiredAvailable != 0 {
		t.Fatalf("retired slot active: %d %v", retiredAvailable, err)
	}
	// Restore normal test availability for an independent conflicting hold.
	if err = store.SaveSchedulePolicy(ctx, specialistIdentityID, specialist.SchedulePolicy{Timezone: "UTC", WorkingDays: 127, StartMinute: 0, EndMinute: 1440, MaxMeetings: 100}); err != nil {
		t.Fatal(err)
	}
	// Reject conflicts with another client's actual active hold, and leave the
	// original booking and pending request intact. Declining/cancelling is final.
	if _, err = service.ConfirmIntent(foreignIntent.ID, []string{"anxiety"}, nil, nil); err != nil {
		t.Fatal(err)
	}
	if _, err = service.AcquireHold(foreignIntent.ID, later.ID, foreignIntent.ClientIdentityID); err != nil {
		t.Fatal(err)
	}
	conflict := id()
	if w = propose(cookie, conflict, later.StartsAt.Add(time.Minute)); w.Code != 201 {
		t.Fatalf("conflict proposal %d %s", w.Code, w.Body.String())
	}
	if w = decide(specialistCookie, conflict, "ACCEPTED"); w.Code != 409 {
		t.Fatalf("held overlapping time accepted %d %s", w.Code, w.Body.String())
	}
	if !readTime().Equal(current) {
		t.Fatal("failed transfer changed booking")
	}
	if w = decide(specialistCookie, conflict, "DECLINED"); w.Code != 200 {
		t.Fatalf("decline %d %s", w.Code, w.Body.String())
	}
	if w = decide(specialistCookie, conflict, "ACCEPTED"); w.Code == 200 {
		t.Fatal("declined proposal accepted")
	}
	cancelOp := id()
	if w = propose(specialistCookie, cancelOp, current.Add(9*time.Minute)); w.Code != 201 {
		t.Fatalf("cancel proposal %d", w.Code)
	}
	if w = decide(cookie, cancelOp, "CANCELLED"); w.Code == 200 {
		t.Fatal("non-proposer cancelled")
	}
	if w = decide(specialistCookie, cancelOp, "CANCELLED"); w.Code != 200 {
		t.Fatalf("cancel %d %s", w.Code, w.Body.String())
	}
	if w = decide(cookie, cancelOp, "ACCEPTED"); w.Code == 200 {
		t.Fatal("cancelled proposal accepted")
	}
	if !readTime().Equal(current) {
		t.Fatal("rejected/cancelled proposal changed booking")
	}
	// A GET-only acknowledgement recovery must work even after the bounded
	// visible history has evicted the operation. Both identities see the same
	// immutable receipt and the current booking, without another mutation.
	for i := 0; i < 101; i++ {
		op := id()
		if w = propose(cookie, op, current.Add(time.Duration(i+30)*time.Minute)); w.Code != 201 {
			t.Fatalf("intervening proposal %d: %d %s", i, w.Code, w.Body.String())
		}
		if w = decide(cookie, op, "CANCELLED"); w.Code != 200 {
			t.Fatalf("intervening decision %d: %d %s", i, w.Code, w.Body.String())
		}
	}
	for i, owner := range []*http.Cookie{cookie, specialistCookie} {
		normal := readParticipantSnapshot(owner, current)
		for _, q := range normal.Requests {
			if q.ID == cancelOp {
				t.Fatal("fixture did not evict receipt")
			}
		}
		var pinned specialist.RescheduleSnapshot
		w = call("GET", proposalPath+"?receipt_id="+cancelOp, "", owner)
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &pinned) != nil || len(pinned.Requests) != 100 || !pinned.Booking.StartsAt.Equal(current) {
			t.Fatalf("bounded receipt recovery %d %s", w.Code, w.Body.String())
		}
		q := pinned.Requests[0]
		if q.ID != cancelOp || q.State != "CANCELLED" || q.Mine != (i == 1) || q.BookingID != booked.ID || !q.OriginalStart.Equal(current) || !q.ProposedStart.Equal(current.Add(9*time.Minute)) {
			t.Fatalf("incorrect pinned receipt %+v", q)
		}
	}
	if w = call("GET", proposalPath+"?receipt_id="+cancelOp, "", foreignCookie); w.Code != 404 {
		t.Fatalf("foreign pinned receipt admitted: %d", w.Code)
	}
	for _, query := range []string{"?receipt_id=", "?receipt_id=invalid", "?receipt_id=" + cancelOp + "&receipt_id=" + cancelOp} {
		if w = call("GET", proposalPath+query, "", cookie); w.Code != 400 {
			t.Fatalf("bad receipt query admitted: %d", w.Code)
		}
	}
	if !readTime().Equal(current) || *decodeOrder() != *original {
		t.Fatal("exact receipt read changed booking or paid order")
	}
	if calls != 1 {
		t.Fatal("new bank operation during participant transfer")
	}

	if err = store.db.QueryRowContext(ctx, `SELECT
 (SELECT count(*) FROM booking_reschedules WHERE booking_id=$1),
 (SELECT count(*) FROM notification_intents WHERE booking_id=$1 AND purpose IN ('BOOKING_RESCHEDULED','BOOKING_RESCHEDULED_SPECIALIST')),
 (SELECT count(*) FROM payment_effects WHERE attempt_id=$2 AND effect_kind='CAPTURED')`, booked.ID, attempt).Scan(&revisions, &notices, &effects); err != nil || revisions != 1+len(moves) || notices != 2*(1+len(moves)) || effects != 1 {
		t.Fatalf("participant replay created duplicate effects: %d %d %d %v", revisions, notices, effects, err)
	}

	// Two simultaneous approvals of different proposals for the same source
	// produce one revision only. The losing proposal reads as stale.
	opA, opB := id(), id()
	if w = propose(cookie, opA, current.Add(9*time.Minute)); w.Code != 201 {
		t.Fatalf("race A %d %s", w.Code, w.Body.String())
	}
	if w = propose(cookie, opB, current.Add(-9*time.Minute)); w.Code != 201 {
		t.Fatalf("race B %d %s", w.Code, w.Body.String())
	}
	results := make(chan int, 2)
	go func() { results <- decide(specialistCookie, opA, "ACCEPTED").Code }()
	go func() { results <- decide(specialistCookie, opB, "ACCEPTED").Code }()
	a, b := <-results, <-results
	if !((a == 200 && b == 409) || (b == 200 && a == 409)) {
		t.Fatalf("concurrent approvals %d %d", a, b)
	}
	actual := readTime()
	if !actual.Equal(current.Add(9*time.Minute)) && !actual.Equal(current.Add(-9*time.Minute)) {
		t.Fatalf("unexpected winning appointment %v", actual)
	}
	if final := decodeOrder(); *final != *original {
		t.Fatal("concurrent transfers changed order")
	}
	readPersonalPurchase(cookie, restartAPI, true, "SUCCEEDED")
	readParticipantSnapshot(cookie, actual)
	readParticipantSnapshot(specialistCookie, actual)
	readCalendar(cookie, actual, 2+len(moves))
	readCalendar(specialistCookie, actual, 2+len(moves))

	if err = store.db.QueryRowContext(ctx, `SELECT count(*) FROM booking_reschedules WHERE booking_id=$1`, booked.ID).Scan(&revisions); err != nil || revisions != 2+len(moves) {
		t.Fatalf("concurrent revision count %d %v", revisions, err)
	}

	if os.Getenv("APGIC_RUN_SPECIALIST_WORKSPACE_BROWSER") == "1" {
		proveSpecialistWorkspaceJourney(t, store, service, booked.ID, specialistIdentityID, cookie, foreignCookie, key, actual, "confirmed")
	}

}
