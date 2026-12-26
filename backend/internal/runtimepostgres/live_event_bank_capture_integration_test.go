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
	"os"
	execCommand "os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/academy"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/commerce"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/httpapi"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/liveevents"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/payments"
)

func TestVerifiedLiveEventCaptureAndLateRefundPostgres(t *testing.T) {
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
	org, e := store.CreateOrganization(owner, "Signed live capture fixture")
	if e != nil {
		t.Fatal(e)
	}
	org, e = store.CreateOrganizationDirection(owner, org.ID, "Webinars", "WEBINAR")
	if e != nil {
		t.Fatal(e)
	}
	commercial, beneficiary := "organization/"+org.ID, "identity/"+owner
	// The approved seller binding requires an existing canonical product
	// owner. Publish a real fixture product before provisioning the seller.
	seed, e := store.CreateOrganizationProduct(owner, org.ID, commerce.OrganizationProductDraft{Name: "Seller scope fixture", DirectionID: org.Directions[0].ID, CommercialOwnerRef: commercial, AuthorRefs: []string{beneficiary}, RevenueBeneficiaryRef: beneficiary})
	if e != nil {
		t.Fatal(e)
	}
	if _, e = store.PublishOrganizationProduct(owner, org.ID, seed.ID, time.Now().UTC()); e != nil {
		t.Fatal(e)
	}
	mediaProvider := id()
	exec(`INSERT INTO connector_instances(id,capability_class,provider_kind,status,config_ref) VALUES($1::uuid,'COMMUNICATION_PROVIDER','CI_SFU','ACTIVE',$2)`, mediaProvider, "ci/"+mediaProvider)
	bankProvider, config := id(), id()
	terminal := "ci-capture-" + id()
	credential := "secret-version/" + terminal + "/1"
	exec(`INSERT INTO connector_instances(id,capability_class,provider_kind,status,config_ref) VALUES($1,'PAYMENT_PROVIDER','TBANK','ACTIVE',$2)`, bankProvider, "ci/"+terminal)
	exec(`INSERT INTO payment_provider_config_versions(id,provider_instance_id,config_version,status,priority,manifest_version,
 certification_evidence_refs,jurisdiction_codes,currencies,method_codes,rail_codes,execution_owner,credential_version_ref,effective_from)
 VALUES($1,$2,'ci-capture-v1','ACTIVE',1,'ci-manifest-v1',ARRAY['ci/certification'],ARRAY['RU'],ARRAY['RUB'],
 ARRAY['BANK_CARD'],ARRAY['APGIC_PAYMENT_PROVIDER'],'EXTERNAL_PROVIDER',$3,now()-interval '1 minute')`, config, bankProvider, credential)
	exec(`INSERT INTO commerce_bank_seller_bindings(id,product_owner_ref,provider_config_id,terminal_key,credential_version_ref,
 approved_config_sha256,approval_evidence_ref,approved_by,approved_at) VALUES($1,$2,$3,$4,$5,repeat('a',64),'ci/approval',$6,now()-interval '1 minute')`, id(), commercial, config, terminal, credential, owner)
	exec(`INSERT INTO payment_provider_health_snapshots(id,provider_config_id,health,conversion_rate_bps,latency_p95_ms,provider_reported_fee_bps,reconciliation_pending_count,reconciliation_mismatch_count,guardrail_action,evidence_refs,observed_at) VALUES($1,$2,'HEALTHY',10000,1,0,0,0,'ALLOW_NEW_ATTEMPTS',ARRAY['ci/health'],now())`, id(), config)
	policy := AcademyBankLegalPolicy{SellerRef: beneficiary, CommercialOwnerRef: commercial, PaymentRecipientRef: beneficiary, PlatformRole: "AGENT", FiscalResponsibilityRef: beneficiary, RefundResponsibilityRef: beneficiary, PayoutBeneficiaryRef: beneficiary, LegalPolicyVersion: "ci-legal-v1", PricingPolicyVersion: "ci-price-v1", CommissionPolicyVersion: "ci-commission-v1", RoutingPolicyVersion: "ci-route-v1", ProviderConfigID: config}
	makeEvent := func(starts time.Time) liveevents.Event {
		product, e := store.CreateOrganizationProduct(owner, org.ID, commerce.OrganizationProductDraft{Name: "Signed event product", DirectionID: org.Directions[0].ID, CommercialOwnerRef: commercial, AuthorRefs: []string{beneficiary}, RevenueBeneficiaryRef: beneficiary})
		if e != nil {
			t.Fatal(e)
		}
		if _, e = store.PublishOrganizationProduct(owner, org.ID, product.ID, time.Now().UTC()); e != nil {
			t.Fatal(e)
		}
		event, e := store.CreateLiveEvent(ctx, owner, org.ID, id(), liveevents.DraftInput{Title: "Signed event fixture", Format: liveevents.Webinar, StartsAt: starts, EndsAt: starts.Add(time.Hour), Capacity: 2, PriceMinor: 52000, Currency: "RUB", ProductID: product.ID}, starts.Add(-time.Hour))
		if e != nil {
			t.Fatal(e)
		}
		if _, e = store.ActivateLivePaidReservations(ctx, owner, event.ID); e != nil {
			t.Fatal(e)
		}
		if _, e = store.BindLiveMedia(ctx, owner, event.ID, liveevents.MediaRoom{EventID: event.ID, OrganizationID: org.ID, ProviderInstanceID: mediaProvider, ConferenceID: "ci-room-" + id(), IntegrationID: "ci-int-" + id(), ProviderReadyAt: time.Now().UTC()}); e != nil {
			t.Fatal(e)
		}
		event, e = store.ChangeLiveEvent(ctx, owner, event.ID, liveevents.Published, time.Now().UTC())
		if e != nil {
			t.Fatal(e)
		}
		return event
	}
	makeAttempt := func(event liveevents.Event, buyer string, payment int) (liveevents.SeatHold, AcademyBankAttempt) {
		hold, e := store.ReserveLiveEventSeat(ctx, buyer, event.ID, id())
		if e != nil {
			t.Fatal(e)
		}
		order, e := store.PrepareLiveEventOrderSnapshot(ctx, buyer, hold.ID, policy)
		if e != nil {
			t.Fatal(e)
		}
		attempt, e := store.PrepareLiveEventBankAttempt(ctx, buyer, order, config, policy.RoutingPolicyVersion)
		if e != nil {
			t.Fatal(e)
		}
		replay, e := store.PrepareLiveEventBankAttempt(ctx, buyer, order, config, policy.RoutingPolicyVersion)
		if e != nil || replay.AttemptID != attempt.AttemptID || !replay.Replayed {
			t.Fatalf("attempt replay %+v %v", replay, e)
		}
		if e = store.AcademyClaimBankInit(buyer, order, attempt.AttemptID); !errors.Is(e, academy.ErrDenied) {
			t.Fatalf("live event could issue actual Init: %v", e)
		}
		if e = store.AcademyBankSellerTerminalAuthorized(ctx, buyer, order, attempt.AttemptID, terminal); !errors.Is(e, academy.ErrDenied) {
			t.Fatalf("course seller authorized event %v", e)
		}
		// Isolated fixture emulates already accepted Init. Real Go execution stays
		// closed; no network call is issued. Binding goes through canonical owner.
		exec(`UPDATE payment_attempts SET state='SENT',updated_at=now() WHERE id=$1::uuid`, attempt.AttemptID)
		if e = store.AcademyBindBankInit(buyer, order, attempt.AttemptID, terminal, fmt.Sprint(payment)); e != nil {
			t.Fatal(e)
		}
		return hold, attempt
	}
	const secret = "isolated-live-event-password"
	signed := func(attempt AcademyBankAttempt, payment int, status string, price int64) []byte {
		fields := map[string]any{"TerminalKey": terminal, "OrderId": attempt.OrderID, "PaymentId": payment, "Amount": price, "Status": status, "Success": true, "ErrorCode": "0"}
		token, e := payments.TBankToken(fields, secret)
		if e != nil {
			t.Fatal(e)
		}
		fields["Token"] = token
		raw, e := json.Marshal(fields)
		if e != nil {
			t.Fatal(e)
		}
		return raw
	}
	fakeBank := func(response []byte) *payments.TBankAcquiring {
		b, e := payments.NewTBankAcquiring(terminal, secret, &http.Client{Transport: waitlistBankTransport(func(r *http.Request) (*http.Response, error) {
			if r.Method != "POST" || r.URL.String() != "https://securepay.tinkoff.ru/v2/GetState" {
				t.Errorf("unexpected provider method %s", r.URL)
				return nil, errors.New("only fake readback")
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(response)))}, nil
		})})
		if e != nil {
			t.Fatal(e)
		}
		return b
	}
	event := makeEvent(time.Now().UTC().Add(10 * time.Minute))
	hold, attempt := makeAttempt(event, first, 12001)
	raw := signed(attempt, 12001, "CONFIRMED", attempt.AmountMinor)
	bank := fakeBank(raw)
	// Incorrect signature, mismatched amount, or unsigned local callbacks cannot mint rights.
	if _, e = store.AcademyCommitBankCapture(ctx, attempt.OrderID, signed(attempt, 12001, "CONFIRMED", attempt.AmountMinor+1), bank); !errors.Is(e, academy.ErrDenied) {
		t.Fatalf("wrong amount capture %v", e)
	}
	if _, e = store.RegisterLiveEvent(ctx, first, event.ID, time.Now().UTC()); !errors.Is(e, liveevents.ErrPaymentRequired) {
		t.Fatalf("free registration %v", e)
	}
	// Concurrent authenticated same capture. One effect and one registration.
	type result struct {
		out AcademyBankCaptureResult
		err error
	}
	results := make(chan result, 2)
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			out, e := store.AcademyCommitBankCapture(ctx, attempt.OrderID, raw, bank)
			results <- result{out, e}
		}()
	}
	wg.Wait()
	close(results)
	applied := 0
	var registration string
	for r := range results {
		if r.err != nil || !r.out.Active || r.out.RegistrationID == "" || r.out.EntitlementID != "" || r.out.RefundRequested {
			t.Fatalf("capture %+v %v", r.out, r.err)
		}
		if r.out.Applied {
			applied++
		}
		if registration != "" && registration != r.out.RegistrationID {
			t.Fatal("different registration")
		}
		registration = r.out.RegistrationID
	}
	if applied != 1 {
		t.Fatalf("applied count %d", applied)
	}
	var effects, rows, academyEntitlements int
	var holdState string
	if e = store.db.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM payment_effects WHERE attempt_id=$1::uuid),(SELECT count(*) FROM live_event_registrations WHERE payment_order_id=$2::uuid),(SELECT count(*) FROM store_transaction_verifications WHERE order_id=$2::uuid),(SELECT state FROM live_event_seat_holds WHERE id=$3::uuid)`, attempt.AttemptID, attempt.OrderID, hold.ID).Scan(&effects, &rows, &academyEntitlements, &holdState); e != nil || effects != 1 || rows != 1 || academyEntitlements != 0 || holdState != "CONSUMED" {
		t.Fatalf("capture %d/%d/%d/%s %v", effects, rows, academyEntitlements, holdState, e)
	}
	if r, e := store.MyLiveRegistration(ctx, first, event.ID); e != nil || r == nil || r.ID != registration || !r.PaymentVerified {
		t.Fatalf("registration read %+v %v", r, e)
	}
	if access, e := store.LiveEventAccess(ctx, first, event.ID, time.Now().UTC()); e != nil || !access.Allowed {
		t.Fatalf("verified access %+v %v", access, e)
	}
	if access, e := store.LiveEventAccess(ctx, third, event.ID, time.Now().UTC()); e != nil || access.Allowed {
		t.Fatalf("foreign access %+v %v", access, e)
	}
	if _, e = store.ReserveLiveEventSeat(ctx, first, event.ID, id()); !errors.Is(e, liveevents.ErrConflict) {
		t.Fatalf("paid buyer obtained second seat %v", e)
	}
	if _, e = store.CancelLiveRegistration(ctx, first, event.ID, time.Now().UTC()); !errors.Is(e, liveevents.ErrPaymentRequired) {
		t.Fatalf("paid service silently cancelled %v", e)
	}
	if _, e = store.ChangeLiveEvent(ctx, owner, event.ID, liveevents.Cancelled, time.Now().UTC()); !errors.Is(e, liveevents.ErrPaymentRequired) {
		t.Fatalf("paid event silently cancelled %v", e)
	}
	if restarted, e := Open(ctx, dsn); e != nil {
		t.Fatal(e)
	} else {
		defer restarted.Close()
		out, e := restarted.AcademyCommitBankCapture(ctx, attempt.OrderID, raw, bank)
		if e != nil || out.Applied || out.RegistrationID != registration || !out.Active {
			t.Fatalf("restart %+v %v", out, e)
		}
	}
	// Late capture on a cancelled hold. Full original refund request, not
	// an outgoing transfer; incoming signed refund independently observed.
	lateHold, late := makeAttempt(event, second, 12002)
	if e = store.CancelLiveEventSeat(ctx, second, event.ID); e != nil {
		t.Fatal(e)
	}
	if _, e = store.ReserveLiveEventSeat(ctx, second, event.ID, id()); !errors.Is(e, liveevents.ErrConflict) {
		t.Fatalf("unresolved prior payment created another seat %v", e)
	}
	lateRaw := signed(late, 12002, "CONFIRMED", late.AmountMinor)
	lateBank := fakeBank(lateRaw)
	resultLate, e := store.AcademyCommitBankCapture(ctx, late.OrderID, lateRaw, lateBank)
	if e != nil || !resultLate.Applied || resultLate.Active || !resultLate.RefundRequested || resultLate.RegistrationID != "" {
		t.Fatalf("late capture %+v %v", resultLate, e)
	}
	var refund, state string
	var refundedAmount int64
	if e = store.db.QueryRowContext(ctx, `SELECT id::text,state,amount_minor FROM refund_requests WHERE order_id=$1::uuid`, late.OrderID).Scan(&refund, &state, &refundedAmount); e != nil || state != "REQUESTED" || refundedAmount != late.AmountMinor {
		t.Fatalf("late refund %s %d %v", state, refundedAmount, e)
	}
	if r, e := store.MyLiveRegistration(ctx, second, event.ID); e != nil || r != nil {
		t.Fatalf("cancelled hold got rights %+v %v", r, e)
	}
	if current, e := store.MyLiveEventSeat(ctx, second, event.ID); e != nil || current == nil || current.ID != lateHold.ID || current.State != "CANCELLED" || current.PaymentStatus != "CAPTURED" || current.RefundStatus != "REQUESTED" {
		t.Fatalf("cancelled hold changed %+v %v", current, e)
	}
	t.Setenv("APGIC_TBANK_ACADEMY_REFUND_ENABLED", "true")
	if e = store.AcademyExecuteApprovedBankRefund(ctx, refund); !errors.Is(e, academy.ErrConflict) {
		t.Fatalf("event refund could use Academy outgoing executor: %v", e)
	}
	// Synthetic previously accepted Cancel for independently verified incoming reversal.
	exec(`UPDATE refund_requests SET state='SENT',provider_reference=$2,updated_at=now() WHERE id=$1::uuid`, refund, "tbank/"+terminal+"/12002")
	refundRaw := signed(late, 12002, "REFUNDED", late.AmountMinor)
	refundBank := fakeBank(refundRaw)
	if e = store.AcademyCommitBankRefund(ctx, late.OrderID, refundRaw, refundBank); e != nil {
		t.Fatal(e)
	}
	if e = store.AcademyCommitBankRefund(ctx, late.OrderID, refundRaw, refundBank); e != nil {
		t.Fatal(e)
	}
	if e = store.db.QueryRowContext(ctx, `SELECT state,(SELECT count(*) FROM refund_effects WHERE refund_request_id=r.id) FROM refund_requests r WHERE id=$1::uuid`, refund).Scan(&state, &effects); e != nil || state != "SUCCEEDED" || effects != 1 {
		t.Fatalf("reversal state %s effects %d %v", state, effects, e)
	}
	if current, e := store.MyLiveEventSeat(ctx, second, event.ID); e != nil || current == nil || current.RefundStatus != "SUCCEEDED" {
		t.Fatalf("buyer refund readback %+v %v", current, e)
	}
	// Recover the actual persisted signed capture and independently observed
	// refund from a fresh signed HTTP session, not a local browser cache.
	// An independent signed account must exist to exercise a real empty cabinet.
	exec(`INSERT INTO identities(id) VALUES($1::uuid) ON CONFLICT(id) DO NOTHING`, third)
	sessionKey := []byte(strings.Repeat("x", 48))
	api := httpapi.New(httpapi.Options{ClientSessionKey: sessionKey, LiveEvents: store, LiveEventsEnabled: true, ClientPersonal: store})
	cookie := func(actor string) *http.Cookie {
		payload := base64.RawURLEncoding.EncodeToString([]byte(actor + "|" + id() + "|" + strconv.FormatInt(time.Now().Add(time.Hour).Unix(), 10)))
		data := "v2." + payload
		mac := hmac.New(sha256.New, sessionKey)
		_, _ = mac.Write([]byte(data))
		return &http.Cookie{Name: "__Host-apgic_session", Value: data + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))}
	}
	request := func(actor, path string, want int) liveevents.PurchaseHistory {
		req := httptest.NewRequest(http.MethodGet, "https://localhost"+path, nil)
		if actor != "" {
			req.AddCookie(cookie(actor))
		}
		w := httptest.NewRecorder()
		api.ServeHTTP(w, req)
		if w.Code != want || !strings.Contains(w.Header().Get("Cache-Control"), "no-store") {
			t.Fatalf("history status=%d want=%d %s", w.Code, want, w.Body.String())
		}
		var page liveevents.PurchaseHistory
		if want == 200 {
			if err := json.Unmarshal(w.Body.Bytes(), &page); err != nil {
				t.Fatal(err)
			}
			if page.IdentityID != actor {
				t.Fatalf("owner %s", page.IdentityID)
			}
		}
		return page
	}
	historyPath := "/v1/live-events/me/purchases"
	purchased := request(first, historyPath, 200)
	if len(purchased.Items) != 1 || purchased.Items[0].ID != hold.ID || purchased.Items[0].PaymentStatus != "CAPTURED" || !purchased.Items[0].PaymentVerified ||
		purchased.Items[0].RegistrationState != "REGISTERED" || purchased.Items[0].PriceMinor != attempt.AmountMinor || purchased.Items[0].PaymentAvailable {
		t.Fatalf("purchase history %+v", purchased)
	}
	refunded := request(second, historyPath, 200)
	if len(refunded.Items) != 1 || refunded.Items[0].ID != lateHold.ID || refunded.Items[0].RefundStatus != "SUCCEEDED" || refunded.Items[0].RegistrationState != "NONE" || refunded.Items[0].PaymentVerified {
		t.Fatalf("refund history %+v", refunded)
	}
	if page := request(third, historyPath, 200); len(page.Items) != 0 {
		t.Fatalf("foreign history %+v", page)
	}
	request("", historyPath, 401)
	request(second, historyPath+"?after="+hold.ID, 404)
	request(first, historyPath+"?identity_id="+second, 400)
	request(first, historyPath+"?limit=1&limit=2", 400)
	// Optional real browser/native API proof runs only with the isolated
	// fixture database and explicit local harness flag.
	if os.Getenv("APGIC_RUN_LIVE_PURCHASE_BROWSER") == "1" {
		server := httptest.NewServer(api)
		defer server.Close()
		type testBuyer struct {
			Identity string `json:"identity"`
			Cookie   string `json:"cookie"`
			Hold     string `json:"hold"`
			Event    string `json:"event"`
		}
		buyers := []testBuyer{{first, cookie(first).Name + "=" + cookie(first).Value, hold.ID, event.ID}, {second, cookie(second).Name + "=" + cookie(second).Value, lateHold.ID, event.ID}, {third, cookie(third).Name + "=" + cookie(third).Value, "", ""}}
		payload, e := json.Marshal(buyers)
		if e != nil {
			t.Fatal(e)
		}
		harness, e := filepath.Abs("../../../apps/web/e2e/live-event-purchase-real.mjs")
		if e != nil {
			t.Fatal(e)
		}
		runCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
		cmd := execCommand.CommandContext(runCtx, "node", harness)
		cmd.Env = append(os.Environ(), "APGIC_LIVE_HISTORY_TEST_ORIGIN="+server.URL, "APGIC_LIVE_HISTORY_TEST_BUYERS="+string(payload))
		output, e := cmd.CombinedOutput()
		if e != nil {
			t.Fatalf("real history journey: %v %s", e, output)
		}
		t.Logf("%s", output)
	}
	// Signed owner may recover a different, earlier reservation without
	// creating another order or deriving payment from present product price.
	secondEvent := makeEvent(time.Now().UTC().Add(20 * time.Minute))
	otherHold, e := store.ReserveLiveEventSeat(ctx, first, secondEvent.ID, id())
	if e != nil {
		t.Fatal(e)
	}
	page1 := request(first, historyPath+"?limit=1", 200)
	if len(page1.Items) != 1 || page1.NextCursor == "" {
		t.Fatalf("first page %+v", page1)
	}
	page2 := request(first, historyPath+"?limit=1&after="+page1.NextCursor, 200)
	if len(page2.Items) != 1 || page2.NextCursor != "" || page1.Items[0].ID == page2.Items[0].ID {
		t.Fatalf("second page %+v", page2)
	}
	unpaid := page1.Items[0]
	if unpaid.ID != otherHold.ID {
		unpaid = page2.Items[0]
	}
	if unpaid.ID != otherHold.ID || unpaid.PaymentVerified || unpaid.PaymentStatus != "NOT_STARTED" || unpaid.RegistrationState != "NONE" {
		t.Fatalf("unpaid %+v", unpaid)
	}
	// Actual wall-clock expiry also maps to refund, never a resurrected seat.
	expiresEvent := makeEvent(time.Now().UTC().Add(3 * time.Second))
	expHold, expired := makeAttempt(expiresEvent, third, 12003)
	time.Sleep(time.Until(expHold.ExpiresAt) + 150*time.Millisecond)
	expRaw := signed(expired, 12003, "CONFIRMED", expired.AmountMinor)
	expOut, e := store.AcademyCommitBankCapture(ctx, expired.OrderID, expRaw, fakeBank(expRaw))
	if e != nil || !expOut.RefundRequested || expOut.Active || expOut.RegistrationID != "" {
		t.Fatalf("expired %+v %v", expOut, e)
	}
	exec(`INSERT INTO platform_account_restrictions(identity_id,restricted_by) VALUES($1::uuid,$2::uuid)`, first, owner)
	request(first, historyPath, 403)
}
