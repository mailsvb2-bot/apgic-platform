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
	"sync/atomic"
	"testing"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/academy"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/commerce"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/finance"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/httpapi"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/liveevents"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/payments"
)

// Local MediaProvider double records exact calls; it cannot reach any external
// service and its grant is never visited by the browser or native harness.
type liveEventJourneyMedia struct {
	joins    atomic.Int32
	enrolls  atomic.Int32
	joinHook func(string) error
}

func (m *liveEventJourneyMedia) Prepare(context.Context, liveevents.Event) (liveevents.MediaRoom, error) {
	return liveevents.MediaRoom{}, liveevents.ErrUnavailable
}
func (m *liveEventJourneyMedia) Change(context.Context, liveevents.MediaRoom, liveevents.State) error {
	return liveevents.ErrUnavailable
}
func (m *liveEventJourneyMedia) Enroll(_ context.Context, room liveevents.MediaRoom, identity, role string) error {
	if room.EventID == "" || identity == "" || role != "attendee" {
		return liveevents.ErrForbidden
	}
	m.enrolls.Add(1)
	return nil
}
func (m *liveEventJourneyMedia) Join(_ context.Context, room liveevents.MediaRoom, identity, role string) (liveevents.MediaGrant, error) {
	if room.EventID == "" || identity == "" || (role != "host" && role != "attendee") {
		return liveevents.MediaGrant{}, liveevents.ErrForbidden
	}
	m.joins.Add(1)
	if m.joinHook != nil {
		if err := m.joinHook(identity); err != nil {
			return liveevents.MediaGrant{}, err
		}
	}
	return liveevents.MediaGrant{JoinURL: "https://join.invalid/room#ucr_join=synthetic-local-grant", ExpiresAt: time.Now().UTC().Add(time.Minute)}, nil
}
func (m *liveEventJourneyMedia) Moderate(context.Context, liveevents.MediaRoom, string, string) error {
	return liveevents.ErrUnavailable
}
func (m *liveEventJourneyMedia) Attendance(context.Context, liveevents.MediaRoom, string) (liveevents.MediaParticipantFact, error) {
	return liveevents.MediaParticipantFact{}, liveevents.ErrUnavailable
}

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
	pendingDetail, e := store.ReadLiveEventPurchaseDetail(ctx, first, hold.ID)
	if e != nil || pendingDetail.Item.PaymentStatus != "AWAITING_CONFIRMATION" || pendingDetail.OrderID == nil || *pendingDetail.OrderID != attempt.OrderID || pendingDetail.CapturedAmountMinor != nil || pendingDetail.RefundVerifiedMinor != nil {
		t.Fatalf("pending exact detail %+v %v", pendingDetail, e)
	}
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
	if access, e := store.LiveEventAccess(ctx, first, event.ID, time.Now().UTC()); e != nil || access.Allowed || access.ReasonCode != "LIVE_PAID_SERVICE_NOT_CONFIGURED" {
		t.Fatalf("paid service must remain disabled despite verified registration %+v %v", access, e)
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
	latePending, e := store.ReadLiveEventPurchaseDetail(ctx, second, lateHold.ID)
	if e != nil || latePending.OrderID == nil || *latePending.OrderID != late.OrderID || latePending.CapturedAmountMinor == nil || *latePending.CapturedAmountMinor != late.AmountMinor || latePending.RefundVerifiedMinor != nil || latePending.Item.RefundStatus != "REQUESTED" || latePending.RegistrationID != nil {
		t.Fatalf("late pending detail %+v %v", latePending, e)
	}
	// Immediate event-specific counts remain visible even before the generic
	// stale-refund queue's 15-minute threshold.
	admin := id()
	exec(`INSERT INTO identities(id) VALUES($1::uuid)`, admin)
	if e = store.SetPlatformAdminGrant(ctx, admin, "ci-operator", "event refund observation", false); e != nil {
		t.Fatal(e)
	}
	adminCounts := func(requested, uncertain int) {
		t.Helper()
		raw, e := store.PlatformAdminOperations(ctx, admin, "")
		var view struct {
			Counts map[string]int `json:"counts"`
		}
		if e != nil || json.Unmarshal(raw, &view) != nil || view.Counts["live_event_late_refund_requested"] != requested || view.Counts["live_event_late_refund_uncertain"] != uncertain {
			t.Fatalf("admin event refund counts %s %v", raw, e)
		}
	}
	adminCounts(1, 0)
	operatorID := id()
	exec(`INSERT INTO identities(id) VALUES($1::uuid)`, operatorID)
	operator := newEventRefundOperator(t, store, operatorID)
	operator.read(refund, operatorID, 401)
	operator.read(refund, operatorID, 403, operator.signedCookie(first))
	operator.read(refund, operatorID, 428, operator.session)
	operator.verify()
	operator.read(refund, first, 403, operator.session, operator.step)
	operator.read(id(), operatorID, 404, operator.session, operator.step)
	operator.assert(refund, late.OrderID, late.AttemptID, event.ID, lateHold.ID, "REQUESTED", "NOT_PROVEN", "NOT_RECORDED", late.AmountMinor)
	operator.browser(refund, first, "requested", admin)
	t.Setenv("APGIC_TBANK_LIVE_EVENT_REFUND_ENABLED", "false")
	t.Setenv("APGIC_TBANK_ACADEMY_REFUND_ENABLED", "true")
	if e = store.AcademyExecuteApprovedBankRefund(ctx, refund); !errors.Is(e, academy.ErrConflict) {
		t.Fatalf("event refund could use Academy outgoing executor: %v", e)
	}
	// Exercise the actual existing worker, including a transport timeout after
	// a durable one-shot claim. The transport is synthetic and cannot leave the
	// process; no real /Cancel is sent. Neither Academy nor consultation flags
	// alone may select an event refund.
	noBank := func(context.Context, string, string, string) (bankRefundCanceller, error) {
		t.Fatal("disabled event refund reached transport")
		return nil, academy.ErrConflict
	}
	t.Setenv("APGIC_TBANK_CONSULTATION_REFUND_ENABLED", "true")
	if n, e := store.executePendingBankRefunds(ctx, 10, noBank); e != nil || n != 0 {
		t.Fatalf("cross-scope worker %d %v", n, e)
	}
	t.Setenv("APGIC_TBANK_ACADEMY_REFUND_ENABLED", "false")
	t.Setenv("APGIC_TBANK_CONSULTATION_REFUND_ENABLED", "false")
	t.Setenv("APGIC_TBANK_LIVE_EVENT_REFUND_ENABLED", "true")
	var cancelCalls atomic.Int32
	cancelTransport := waitlistBankTransport(func(r *http.Request) (*http.Response, error) {
		cancelCalls.Add(1)
		if r.Method != "POST" || r.URL.String() != "https://securepay.tinkoff.ru/v2/Cancel" {
			t.Errorf("unexpected refund transport %s", r.URL)
			return nil, errors.New("invalid transport")
		}
		var payload map[string]any
		if decodeErr := json.NewDecoder(r.Body).Decode(&payload); decodeErr != nil {
			t.Errorf("refund decode %v", decodeErr)
			return nil, decodeErr
		}
		actualToken := payload["Token"]
		delete(payload, "Token")
		token, tokenErr := payments.TBankToken(payload, secret)
		if tokenErr != nil || actualToken != token || payload["TerminalKey"] != terminal || payload["PaymentId"] != "12002" || payload["Amount"] != float64(late.AmountMinor) {
			t.Errorf("unbound original refund instruction")
			return nil, errors.New("wrong refund")
		}
		var status, ref string
		if queryErr := store.db.QueryRowContext(ctx, `SELECT state,provider_reference FROM refund_requests WHERE id=$1::uuid`, refund).Scan(&status, &ref); queryErr != nil || status != "SENT" || ref != "tbank/"+terminal+"/12002" {
			t.Errorf("external claim before durable SENT %s %s %v", status, ref, queryErr)
		}
		return nil, errors.New("synthetic transport timeout after accepted request")
	})
	cancelBank, e := payments.NewTBankAcquiring(terminal, secret, &http.Client{Transport: cancelTransport})
	if e != nil {
		t.Fatal(e)
	}
	resolve := func(_ context.Context, order, attempt, selectedTerminal string) (bankRefundCanceller, error) {
		if order != late.OrderID || attempt != late.AttemptID || selectedTerminal != terminal {
			t.Errorf("refund crossed owner/route")
			return nil, academy.ErrDenied
		}
		return cancelBank, nil
	}
	var refundWG sync.WaitGroup
	for i := 0; i < 2; i++ {
		refundWG.Add(1)
		go func() { defer refundWG.Done(); _, _ = store.executePendingBankRefunds(ctx, 10, resolve) }()
	}
	refundWG.Wait()
	if cancelCalls.Load() != 1 {
		t.Fatalf("refund emitted %d Cancel commands", cancelCalls.Load())
	}
	if n, e := store.executePendingBankRefunds(ctx, 10, noBank); e != nil || n != 0 {
		t.Fatalf("uncertain Cancel reissued %d %v", n, e)
	}
	if current, e := store.MyLiveEventSeat(ctx, second, event.ID); e != nil || current == nil || current.RefundStatus != "SENT" {
		t.Fatalf("ambiguous request misreported as refunded %+v %v", current, e)
	}
	adminCounts(0, 1)
	operator.assert(refund, late.OrderID, late.AttemptID, event.ID, lateHold.ID, "SENT", "NOT_PROVEN", "NOT_RECORDED", late.AmountMinor)
	// A synthetic stored observation cannot mint a signed reversal.
	exec(`INSERT INTO bank_refund_readback_schedule(refund_id,confirmed_at) VALUES($1::uuid,clock_timestamp())`, refund)
	operator.assert(refund, late.OrderID, late.AttemptID, event.ID, lateHold.ID, "SENT", "NOT_PROVEN", "BANK_REFUNDED_AT_OBSERVATION", late.AmountMinor)
	// Only the independently signed incoming reversal can confirm the refund.
	refundRaw := signed(late, 12002, "REFUNDED", late.AmountMinor)
	refundBank := fakeBank(refundRaw)
	unavailableBank, e := payments.NewTBankAcquiring(terminal, secret, &http.Client{Transport: waitlistBankTransport(func(*http.Request) (*http.Response, error) { return nil, errors.New("isolated readback unavailable") })})
	if e != nil {
		t.Fatal(e)
	}
	if e = store.AcademyCommitBankRefund(ctx, late.OrderID, refundRaw, unavailableBank); e == nil {
		t.Fatal("unconfirmed recovery incorrectly committed")
	}
	operator.assert(refund, late.OrderID, late.AttemptID, event.ID, lateHold.ID, "SENT", "SIGNED_RECOVERY_QUEUED", "BANK_REFUNDED_AT_OBSERVATION", late.AmountMinor)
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
	adminCounts(0, 0)
	operator.assert(refund, late.OrderID, late.AttemptID, event.ID, lateHold.ID, "SUCCEEDED", "SIGNED_REFUND_RECORDED", "BANK_REFUNDED_AT_OBSERVATION", late.AmountMinor)
	var exactAudit string
	if e = store.db.QueryRowContext(ctx, `SELECT id::text FROM audit_records WHERE actor_id=$1 AND action='authorization.decision' AND resource_ref=$2 AND new_state->>'decision'='ALLOW' ORDER BY occurred_at DESC,id DESC LIMIT 1`, operatorID, "tenant/apgic/finance-operations/resource/live-event-refund/"+refund).Scan(&exactAudit); e != nil {
		t.Fatal(e)
	}
	operatorSessionRef := fmt.Sprintf("session:%x", sha256.Sum256([]byte(operator.session.Value)))
	if _, e = store.FinanceLiveEventRefundReadback(ctx, operatorID, operator.grant, operatorSessionRef, exactAudit, id()); !errors.Is(e, finance.ErrOperatorNotGranted) {
		t.Fatalf("different refund reused audit %v", e)
	}
	operator.browser(refund, first, "confirmed", admin)
	exec(`INSERT INTO platform_account_restrictions(identity_id,restricted_by) VALUES($1::uuid,$2::uuid)`, operatorID, owner)
	operator.read(refund, operatorID, 403, operator.session, operator.step)
	if e = store.RevokeFinanceMFA(ctx, operatorID, "synthetic/approval", "isolated factor revoke", time.Now().UTC()); e != nil {
		t.Fatal(e)
	}
	operator.read(refund, operatorID, 428, operator.session, operator.step)
	if e = store.RevokeFinanceOperator(ctx, operator.grant, "synthetic/approval", "isolated role revoke", time.Now().UTC()); e != nil {
		t.Fatal(e)
	}
	operator.read(refund, operatorID, 403, operator.session, operator.step)
	// Recover the actual persisted signed capture and independently observed
	// refund from a fresh signed HTTP session, not a local browser cache.
	// An independent signed account must exist to exercise a real empty cabinet.
	exec(`INSERT INTO identities(id) VALUES($1::uuid) ON CONFLICT(id) DO NOTHING`, third)
	sessionKey := []byte(strings.Repeat("x", 48))
	media := &liveEventJourneyMedia{}
	api := httpapi.New(httpapi.Options{ClientSessionKey: sessionKey, LiveEvents: store, LiveEventsEnabled: true, ClientPersonal: store, Organizations: store, LiveMedia: media})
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
	assertNotices := func(item liveevents.PurchaseHistoryItem, want ...string) {
		t.Helper()
		actual := map[string]bool{}
		for _, n := range item.Notices {
			if n.State != "TRANSPORT_NOT_CONFIGURED" || n.CreatedAt.IsZero() {
				t.Fatalf("false transport evidence %+v", n)
			}
			actual[n.Purpose] = true
		}
		if len(actual) != len(want) || len(item.Notices) != len(want) {
			t.Fatalf("notice count %+v want %v", item.Notices, want)
		}
		for _, purpose := range want {
			if !actual[purpose] {
				t.Fatalf("notice absent %s %+v", purpose, item.Notices)
			}
		}
	}
	joinHTTP := func(actor, eventID, expected string, want int) map[string]any {
		t.Helper()
		r := httptest.NewRequest(http.MethodPost, "https://localhost/v1/live-events/"+eventID+"/join", nil)
		r.AddCookie(cookie(actor))
		if expected != "" {
			r.Header.Set("X-Live-Identity", expected)
		}
		w := httptest.NewRecorder()
		api.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("join %d want %d %s", w.Code, want, w.Body.String())
		}
		var payload map[string]any
		if want != 200 && strings.Contains(w.Body.String(), "join_url") {
			t.Fatal("failed join leaked media capability")
		}
		if want == 200 {
			if err := json.Unmarshal(w.Body.Bytes(), &payload); err != nil {
				t.Fatal(err)
			}
			if payload["join_url"] != "https://join.invalid/room#ucr_join=synthetic-local-grant" {
				t.Fatal("unbound simulated grant")
			}
		}
		return payload
	}
	calendarHTTP := func(actor, eventID, expected string, want int) string {
		t.Helper()
		r := httptest.NewRequest(http.MethodGet, "https://localhost/v1/live-events/"+eventID+"/calendar.ics", nil)
		if actor != "" {
			r.AddCookie(cookie(actor))
		}
		if expected != "" {
			r.Header.Set("X-Live-Identity", expected)
		}
		w := httptest.NewRecorder()
		api.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("calendar %d want %d %s", w.Code, want, w.Body.String())
		}
		body := w.Body.String()
		if want == 200 {
			if w.Header().Get("Content-Type") != "text/calendar; charset=utf-8" || !strings.Contains(w.Header().Get("Cache-Control"), "no-store") || !strings.Contains(body, "SUMMARY:Встреча\r\nCLASS:PRIVATE\r\n") || strings.Contains(body, actor) || strings.Contains(body, eventID) || strings.Contains(body, "ucr_join") || strings.Contains(body, "ATTENDEE") || strings.Contains(body, "DESCRIPTION") {
				t.Fatalf("calendar private snapshot %q", body)
			}
		} else if strings.Contains(body, "BEGIN:VCALENDAR") {
			t.Fatal("unauthorized calendar leaked")
		}
		return body
	}
	paidCalendar := calendarHTTP(first, event.ID, first, 200)
	if paidCalendar != calendarHTTP(first, event.ID, first, 200) {
		t.Fatal("paid calendar is not a stable snapshot")
	}
	calendarHTTP("", event.ID, "", 401)
	calendarHTTP(third, event.ID, third, 404)
	calendarHTTP(first, event.ID, third, 403)
	calendarHTTP(second, event.ID, second, 404)
	calendarHTTP(owner, event.ID, owner, 404)
	// The paid PUBLISHED join window used to leak service despite the paid
	// LIVE gate. Neither provider host priming nor attendee grant may run.
	for _, actor := range []string{first, owner} {
		if _, _, err := store.LiveMediaForJoin(ctx, actor, event.ID, time.Now().UTC()); !errors.Is(err, liveevents.ErrPaidServiceUnavailable) {
			t.Fatalf("paid canonical join bypass %v", err)
		}
		joinHTTP(actor, event.ID, actor, 503)
	}
	if media.joins.Load() != 0 || media.enrolls.Load() != 0 {
		t.Fatal("paid service reached provider")
	}
	historyPath := "/v1/live-events/me/purchases"
	purchased := request(first, historyPath, 200)
	if len(purchased.Items) != 1 || purchased.Items[0].ID != hold.ID || purchased.Items[0].PaymentStatus != "CAPTURED" || !purchased.Items[0].PaymentVerified ||
		purchased.Items[0].RegistrationState != "REGISTERED" || purchased.Items[0].PriceMinor != attempt.AmountMinor || purchased.Items[0].PaymentAvailable {
		t.Fatalf("purchase history %+v", purchased)
	}
	assertNotices(purchased.Items[0], "LIVE_EVENT_REGISTERED")
	refunded := request(second, historyPath, 200)
	if len(refunded.Items) != 1 || refunded.Items[0].ID != lateHold.ID || refunded.Items[0].RefundStatus != "SUCCEEDED" || refunded.Items[0].RegistrationState != "NONE" || refunded.Items[0].PaymentVerified {
		t.Fatalf("refund history %+v", refunded)
	}
	assertNotices(refunded.Items[0], "LIVE_EVENT_REFUND_CONFIRMED")
	if page := request(third, historyPath, 200); len(page.Items) != 0 {
		t.Fatalf("foreign history %+v", page)
	}
	request("", historyPath, 401)
	request(second, historyPath+"?after="+hold.ID, 404)
	request(first, historyPath+"?identity_id="+second, 400)
	request(first, historyPath+"?limit=1&limit=2", 400)
	detailHTTP := func(actor, expected, holdID string, want int) liveevents.PurchaseDetail {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "https://localhost/v1/live-events/me/purchases/"+holdID, nil)
		if actor != "" {
			req.AddCookie(cookie(actor))
		}
		req.Header.Set("X-Live-Identity", expected)
		w := httptest.NewRecorder()
		api.ServeHTTP(w, req)
		if w.Code != want || !strings.Contains(w.Header().Get("Cache-Control"), "no-store") {
			t.Fatalf("detail %d want %d %s", w.Code, want, w.Body.String())
		}
		var detail liveevents.PurchaseDetail
		if want == 200 {
			if err := json.Unmarshal(w.Body.Bytes(), &detail); err != nil {
				t.Fatal(err)
			}
		}
		return detail
	}
	paidDetail := detailHTTP(first, first, hold.ID, 200)
	if paidDetail.OrderID == nil || *paidDetail.OrderID != attempt.OrderID || paidDetail.CapturedAmountMinor == nil || *paidDetail.CapturedAmountMinor != attempt.AmountMinor || paidDetail.RefundVerifiedMinor != nil || paidDetail.RegistrationID == nil || !paidDetail.CurrentReservation || paidDetail.FiscalReceiptState != "NOT_VERIFIED" || paidDetail.MediaEntryState != "PAID_SERVICE_NOT_CONFIGURED" {
		t.Fatalf("paid detail %+v", paidDetail)
	}
	newer, e := store.ReserveLiveEventSeat(ctx, second, event.ID, id())
	if e != nil {
		t.Fatal(e)
	}
	if e = store.CancelLiveEventSeatExpected(ctx, second, event.ID, newer.ID); e != nil {
		t.Fatal(e)
	}
	oldDetail := detailHTTP(second, second, lateHold.ID, 200)
	if oldDetail.CurrentReservation || oldDetail.OrderID == nil || *oldDetail.OrderID != late.OrderID || oldDetail.CapturedAmountMinor == nil || *oldDetail.CapturedAmountMinor != late.AmountMinor || oldDetail.RefundVerifiedMinor == nil || *oldDetail.RefundVerifiedMinor != late.AmountMinor || oldDetail.RegistrationID != nil {
		t.Fatalf("historical exact detail %+v", oldDetail)
	}
	newerDetail := detailHTTP(second, second, newer.ID, 200)
	if !newerDetail.CurrentReservation || newerDetail.OrderID != nil || newerDetail.CapturedAmountMinor != nil || newerDetail.RefundVerifiedMinor != nil {
		t.Fatalf("new reservation mixed old order %+v", newerDetail)
	}
	detailHTTP(third, third, hold.ID, 404)
	detailHTTP(second, first, hold.ID, 403)
	detailHTTP(first, "", hold.ID, 403)
	detailHTTP("", "", hold.ID, 401)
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
	calendarHTTP(first, secondEvent.ID, first, 404)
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
	// A paid webinar owner can cancel only before admission, creating exact
	// full-original refunds atomically, never a payment claim or second ledger.
	cancelEvent := makeEvent(time.Now().UTC().Add(time.Hour))
	buyers := []string{id(), id()}
	var cancelHolds []liveevents.SeatHold
	var cancelAttempts []AcademyBankAttempt
	for i, buyer := range buyers {
		h, a := makeAttempt(cancelEvent, buyer, 12004+i)
		r := signed(a, 12004+i, "CONFIRMED", a.AmountMinor)
		result, err := store.AcademyCommitBankCapture(ctx, a.OrderID, r, fakeBank(r))
		if err != nil || !result.Active {
			t.Fatalf("organizer capture %+v %v", result, err)
		}
		cancelHolds = append(cancelHolds, h)
		cancelAttempts = append(cancelAttempts, a)
	}
	if _, err := store.db.ExecContext(ctx, "UPDATE live_events SET state='CANCELLED',updated_at=clock_timestamp() WHERE id=$1::uuid", cancelEvent.ID); err == nil {
		t.Fatal("direct cancellation without owner evidence admitted")
	}
	cancelHTTP := func(actor string, want int) liveevents.Event {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "https://localhost/v1/live-events/"+cancelEvent.ID+"/cancel", nil)
		req.AddCookie(cookie(actor))
		req.Header.Set("Origin", "https://localhost")
		w := httptest.NewRecorder()
		api.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("organizer cancellation HTTP %d want %d %s", w.Code, want, w.Body.String())
		}
		var result liveevents.Event
		if want == 200 && json.Unmarshal(w.Body.Bytes(), &result) != nil {
			t.Fatal(w.Body.String())
		}
		return result
	}
	cancelHTTP(buyers[0], 403)
	ownerView, err := store.LiveEvent(ctx, cancelEvent.ID, owner)
	if err != nil || !ownerView.PaidCancelAvailable {
		t.Fatalf("owner pre-admission decision %+v %v", ownerView, err)
	}
	runOrganizerBrowser := func(mode string) {
		t.Helper()
		if os.Getenv("APGIC_RUN_LIVE_PURCHASE_BROWSER") != "1" {
			return
		}
		server := httptest.NewServer(api)
		defer server.Close()
		signedCookie := func(actor string) string { c := cookie(actor); return c.Name + "=" + c.Value }
		buyerRows := []map[string]string{}
		for _, buyer := range buyers {
			buyerRows = append(buyerRows, map[string]string{"identity": buyer, "cookie": signedCookie(buyer)})
		}
		payload, _ := json.Marshal(buyerRows)
		organizer, _ := json.Marshal(map[string]any{"owner": map[string]string{"cookie": signedCookie(owner)}, "event": cancelEvent.ID, "mode": mode})
		harness, err := filepath.Abs("../../../apps/web/e2e/live-event-purchase-real.mjs")
		if err != nil {
			t.Fatal(err)
		}
		runCtx, stop := context.WithTimeout(ctx, 2*time.Minute)
		defer stop()
		cmd := execCommand.CommandContext(runCtx, "node", harness)
		cmd.Env = append(os.Environ(), "APGIC_LIVE_HISTORY_TEST_ORIGIN="+server.URL, "APGIC_LIVE_HISTORY_TEST_BUYERS="+string(payload), "APGIC_LIVE_ORGANIZER_CANCEL_TEST="+string(organizer))
		output, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("real organizer journey: %v %s", err, output)
		}
		t.Logf("%s", output)
	}
	runOrganizerBrowser("cancel")
	for i := 0; i < 2; i++ {
		result := cancelHTTP(owner, 200)
		if result.State != liveevents.Cancelled || result.OrganizerRefundRequested != 2 || result.OrganizerRefundConfirmed != 0 {
			t.Fatalf("cancel/replay %+v", result)
		}
	}
	organizerOperatorID := id()
	exec(`INSERT INTO identities(id) VALUES($1::uuid)`, organizerOperatorID)
	organizerOperator := newEventRefundOperator(t, store, organizerOperatorID)
	organizerOperator.verify()
	var organizerRefundIDs []string
	for i, buyer := range buyers {
		page := request(buyer, historyPath, 200)
		if len(page.Items) != 1 || page.Items[0].ID != cancelHolds[i].ID || page.Items[0].EventState != "CANCELLED" || page.Items[0].RefundStatus != "REQUESTED" || page.Items[0].PaymentVerified {
			t.Fatalf("cancellation pending history %+v", page)
		}
		assertNotices(page.Items[0], "LIVE_EVENT_CANCELLED", "LIVE_EVENT_REFUND_REQUESTED")
		var amount int64
		var attemptID, policy, reason string
		if err := store.db.QueryRowContext(ctx, `SELECT amount_minor,original_payment_attempt_id::text,policy_version,reason_code FROM refund_requests WHERE order_id=$1::uuid`, cancelAttempts[i].OrderID).Scan(&amount, &attemptID, &policy, &reason); err != nil || amount != cancelAttempts[i].AmountMinor || attemptID != cancelAttempts[i].AttemptID || policy != "live-event-organizer-cancellation-v1" || reason != "ORGANIZER_CANCELLED_BEFORE_SERVICE" {
			t.Fatalf("original refund basis %d %s %s %s %v", amount, attemptID, policy, reason, err)
		}
		var organizerRefundID string
		if e = store.db.QueryRowContext(ctx, `SELECT id::text FROM refund_requests WHERE order_id=$1::uuid`, cancelAttempts[i].OrderID).Scan(&organizerRefundID); e != nil {
			t.Fatal(e)
		}
		organizerRefundIDs = append(organizerRefundIDs, organizerRefundID)
		organizerOperator.assert(organizerRefundID, cancelAttempts[i].OrderID, cancelAttempts[i].AttemptID, cancelEvent.ID, cancelHolds[i].ID, "REQUESTED", "NOT_PROVEN", "NOT_RECORDED", amount)
		if exact := organizerOperator.read(organizerRefundID, organizerOperatorID, 200, organizerOperator.session, organizerOperator.step); exact.Policy != "live-event-organizer-cancellation-v1" {
			t.Fatalf("organizer reason mixed %+v", exact)
		}
		calendarHTTP(buyer, cancelEvent.ID, buyer, 409)
		access, err := store.LiveEventAccess(ctx, buyer, cancelEvent.ID, time.Now().UTC().Add(time.Hour))
		if err == nil && access.Allowed {
			t.Fatal("cancelled event access granted")
		}
	}
	t.Setenv("APGIC_TBANK_LIVE_EVENT_REFUND_ENABLED", "false")
	if n, err := store.executePendingBankRefunds(ctx, 10, noBank); err != nil || n != 0 {
		t.Fatalf("disabled organizer worker %d %v", n, err)
	}
	t.Setenv("APGIC_TBANK_LIVE_EVENT_REFUND_ENABLED", "true")
	var organizerCalls atomic.Int32
	cancelTransport2 := waitlistBankTransport(func(r *http.Request) (*http.Response, error) {
		var payload map[string]any
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			return nil, err
		}
		actual := payload["Token"]
		delete(payload, "Token")
		token, err := payments.TBankToken(payload, secret)
		if err != nil || token != actual || r.URL.String() != "https://securepay.tinkoff.ru/v2/Cancel" || payload["TerminalKey"] != terminal || payload["Amount"] != float64(cancelAttempts[0].AmountMinor) || (payload["PaymentId"] != "12004" && payload["PaymentId"] != "12005") {
			t.Errorf("wrong organizer instruction")
			return nil, academy.ErrDenied
		}
		organizerCalls.Add(1)
		return nil, errors.New("synthetic uncertain organizer refund")
	})
	bank2, err := payments.NewTBankAcquiring(terminal, secret, &http.Client{Transport: cancelTransport2})
	if err != nil {
		t.Fatal(err)
	}
	resolver2 := func(_ context.Context, order, attempt, selectedTerminal string) (bankRefundCanceller, error) {
		for _, a := range cancelAttempts {
			if a.OrderID == order && a.AttemptID == attempt && selectedTerminal == terminal {
				return bank2, nil
			}
		}
		return nil, academy.ErrDenied
	}
	if _, err = store.executePendingBankRefunds(ctx, 10, resolver2); !errors.Is(err, academy.ErrUnavailable) {
		t.Fatal(err)
	}
	if organizerCalls.Load() != 2 {
		t.Fatalf("organizer instruction count %d", organizerCalls.Load())
	}
	if n, err := store.executePendingBankRefunds(ctx, 10, noBank); err != nil || n != 0 {
		t.Fatalf("organizer retry %d %v", n, err)
	}
	for i, buyer := range buyers {
		if page := request(buyer, historyPath, 200); page.Items[0].RefundStatus != "SENT" {
			t.Fatalf("uncertainty presented as refund %+v", page)
		}
		a := cancelAttempts[i]
		r := signed(a, 12004+i, "REFUNDED", a.AmountMinor)
		for j := 0; j < 2; j++ {
			if err := store.AcademyCommitBankRefund(ctx, a.OrderID, r, fakeBank(r)); err != nil {
				t.Fatal(err)
			}
		}
		page := request(buyer, historyPath, 200)
		if page.Items[0].RefundStatus != "SUCCEEDED" || page.Items[0].RegistrationState != "CANCELLED" || page.Items[0].PaymentVerified {
			t.Fatalf("signed final refund %+v", page)
		}
		assertNotices(page.Items[0], "LIVE_EVENT_CANCELLED", "LIVE_EVENT_REFUND_CONFIRMED")
		organizerOperator.assert(organizerRefundIDs[i], a.OrderID, a.AttemptID, cancelEvent.ID, cancelHolds[i].ID, "SUCCEEDED", "SIGNED_REFUND_RECORDED", "NOT_RECORDED", a.AmountMinor)
	}
	ownerView, err = store.LiveEvent(ctx, cancelEvent.ID, owner)
	if err != nil || ownerView.OrganizerRefundConfirmed != 2 || ownerView.OrganizerRefundRequested != 0 || ownerView.OrganizerRefundUnconfirmed != 0 {
		t.Fatalf("final owner evidence %+v %v", ownerView, err)
	}
	runOrganizerBrowser("confirmed")
	// A persisted provider attendance fact defeats cancellation, even if the
	// event starts in the future. Attempting to append attendance after an
	// accepted cancellation is rejected by the same event lock/state guard.
	attended := makeEvent(time.Now().UTC().Add(time.Hour))
	attBuyer := id()
	_, attAttempt := makeAttempt(attended, attBuyer, 12006)
	attRaw := signed(attAttempt, 12006, "CONFIRMED", attAttempt.AmountMinor)
	attProof, err := store.AcademyCommitBankCapture(ctx, attAttempt.OrderID, attRaw, fakeBank(attRaw))
	if err != nil || !attProof.Active {
		t.Fatalf("attendance capture %+v %v", attProof, err)
	}
	attendanceTx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer attendanceTx.Rollback()
	if _, err = attendanceTx.ExecContext(ctx, `INSERT INTO live_event_attendance_facts(id,event_id,registration_id,connector_instance_id,provider_event_id,fact_type,occurred_at) VALUES($1::uuid,$2::uuid,$3::uuid,$4::uuid,$5,'JOINED',clock_timestamp())`, id(), attended.ID, attProof.RegistrationID, mediaProvider, "ci-attended-"+id()); err != nil {
		t.Fatal(err)
	}
	cancelRace := make(chan error, 1)
	go func() {
		_, raceErr := store.ChangeLiveEvent(ctx, owner, attended.ID, liveevents.Cancelled, time.Now().UTC())
		cancelRace <- raceErr
	}()
	select {
	case early := <-cancelRace:
		t.Fatalf("cancellation did not serialize with attendance: %v", early)
	case <-time.After(100 * time.Millisecond):
	}
	if err = attendanceTx.Commit(); err != nil {
		t.Fatal(err)
	}
	select {
	case raceErr := <-cancelRace:
		if !errors.Is(raceErr, liveevents.ErrPaymentRequired) {
			t.Fatalf("delivered service cancellation %v", raceErr)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("attendance race did not finish")
	}
	transport := request(attBuyer, historyPath, 200)
	if len(transport.Items) != 1 || transport.Items[0].Attendance != "TRANSPORT_ONLY" {
		t.Fatalf("transport did not project separately from media %+v", transport)
	}
	if _, err := store.ChangeLiveEvent(ctx, owner, attended.ID, liveevents.Live, time.Now().UTC().Add(time.Hour)); !errors.Is(err, liveevents.ErrPaymentRequired) {
		t.Fatalf("paid service accidentally enabled %v", err)
	}
	if _, err := store.db.ExecContext(ctx, `INSERT INTO live_event_attendance_facts(id,event_id,registration_id,connector_instance_id,provider_event_id,fact_type,occurred_at)
	SELECT $1::uuid,r.event_id,r.id,$2::uuid,$3,'JOINED',clock_timestamp() FROM live_event_registrations r WHERE r.payment_order_id=$4::uuid`, id(), mediaProvider, "ci-late-attendance-"+id(), cancelAttempts[0].OrderID); err == nil {
		t.Fatal("canceled event admitted attendance")
	}
	// Actual due reminder through the original queue, exact owner readback,
	// duplicate worker suppression, cancellation/re-registration revocation.
	freeStart := time.Now().UTC().Add(15*time.Minute + 4*time.Second)
	free, err := store.CreateLiveEvent(ctx, owner, org.ID, id(), liveevents.DraftInput{Title: "Free scheduled notification fixture", Format: liveevents.Webinar, StartsAt: freeStart, EndsAt: freeStart.Add(time.Hour), Capacity: 3, Currency: "RUB"}, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.BindLiveMedia(ctx, owner, free.ID, liveevents.MediaRoom{EventID: free.ID, OrganizationID: org.ID, ProviderInstanceID: mediaProvider, ConferenceID: "free-room-" + id(), IntegrationID: "free-int-" + id(), ProviderReadyAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	if _, err = store.ChangeLiveEvent(ctx, owner, free.ID, liveevents.Published, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	freeBuyer := id()
	exec(`INSERT INTO identities(id) VALUES($1::uuid)`, freeBuyer)
	wrong := httptest.NewRequest(http.MethodPost, "https://localhost/v1/live-events/"+free.ID+"/registrations", nil)
	wrong.AddCookie(cookie(first))
	wrong.Header.Set("X-Live-Identity", freeBuyer)
	wrongResponse := httptest.NewRecorder()
	api.ServeHTTP(wrongResponse, wrong)
	if wrongResponse.Code != 403 {
		t.Fatalf("cross-session registration %d", wrongResponse.Code)
	}
	req := httptest.NewRequest(http.MethodPost, "https://localhost/v1/live-events/"+free.ID+"/registrations", nil)
	req.AddCookie(cookie(freeBuyer))
	req.Header.Set("Origin", "https://localhost")
	w := httptest.NewRecorder()
	api.ServeHTTP(w, req)
	if w.Code != 201 && w.Code != 200 {
		t.Fatalf("free registration %d %s", w.Code, w.Body.String())
	}
	registrationRead := func(actor string, want int) liveevents.Registration {
		t.Helper()
		r := httptest.NewRequest(http.MethodGet, "https://localhost/v1/live-events/"+free.ID+"/registration", nil)
		r.AddCookie(cookie(actor))
		out := httptest.NewRecorder()
		api.ServeHTTP(out, r)
		if out.Code != want {
			t.Fatalf("free registration read %d %s", out.Code, out.Body.String())
		}
		var reg liveevents.Registration
		if want == 200 {
			if err := json.Unmarshal(out.Body.Bytes(), &reg); err != nil {
				t.Fatal(err)
			}
			if reg.IdentityID != actor {
				t.Fatal("foreign registration")
			}
		}
		return reg
	}
	freeReg := registrationRead(freeBuyer, 200)
	assertNotices(liveevents.PurchaseHistoryItem{Notices: freeReg.Notices}, "LIVE_EVENT_REGISTERED")
	registrationRead(first, 404)
	// Future time supplied to the scheduler is not evidence that a reminder is due.
	if _, err := store.QueueDueLiveReminders(ctx, freeStart.Add(time.Hour), 100); err != nil {
		t.Fatal(err)
	}
	var dueCount int
	if err := store.db.QueryRowContext(ctx, `SELECT count(*) FROM notification_intents WHERE live_event_id=$1::uuid AND purpose='LIVE_EVENT_REMINDER'`, free.ID).Scan(&dueCount); err != nil || dueCount != 0 {
		t.Fatalf("premature reminder %d %v", dueCount, err)
	}
	time.Sleep(time.Until(freeStart.Add(-15*time.Minute)) + 150*time.Millisecond)
	reminderErrors := make(chan error, 2)
	for i := 0; i < 2; i++ {
		go func() { _, err := store.QueueDueLiveReminders(ctx, time.Now().UTC(), 100); reminderErrors <- err }()
	}
	for i := 0; i < 2; i++ {
		if err := <-reminderErrors; err != nil {
			t.Fatal(err)
		}
	}
	freeReg = registrationRead(freeBuyer, 200)
	assertNotices(liveevents.PurchaseHistoryItem{Notices: freeReg.Notices}, "LIVE_EVENT_REGISTERED", "LIVE_EVENT_REMINDER")
	if freeReg.Notices[1].ReminderCode != "PT15M" {
		t.Fatalf("reminder code %+v", freeReg.Notices)
	}
	// Direct wrong-recipient construction or generic transport cannot bypass
	// current event/recipient binding, even with exact valid notification ID.
	var reminderID string
	if err := store.db.QueryRowContext(ctx, `SELECT id::text FROM notification_intents WHERE live_event_id=$1::uuid AND purpose='LIVE_EVENT_REMINDER'`, free.ID).Scan(&reminderID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.ExecContext(ctx, `INSERT INTO notification_intents(id,recipient_identity_id,live_event_id,live_event_registration_id,live_event_registration_at,live_event_reminder_id,purpose,idempotency_key,transactional,data_class,channel_policy_version,template_version,channel_preferences,not_before,consent_basis,sensitive_preview_policy,created_at)
	SELECT $1::uuid,$2::uuid,live_event_id,live_event_registration_id,live_event_registration_at,live_event_reminder_id,purpose,idempotency_key,transactional,data_class,channel_policy_version,template_version,channel_preferences,not_before,consent_basis,sensitive_preview_policy,created_at FROM notification_intents WHERE id=$3::uuid ON CONFLICT(idempotency_key) DO NOTHING`, id(), first, reminderID); err == nil || !strings.Contains(err.Error(), "event notice requires") {
		t.Fatalf("forged recipient %v", err)
	}
	if _, err := store.db.ExecContext(ctx, `INSERT INTO notification_deliveries(id,intent_id,channel,endpoint_ref,provider_instance_id,delivery_idempotency_key,state,created_at,updated_at) VALUES($1::uuid,$2::uuid,'EMAIL','synthetic',$3::uuid,$4,'PENDING',now(),now())`, id(), reminderID, mediaProvider, "synthetic-"+id()); err == nil || !strings.Contains(err.Error(), "transport is not configured") {
		t.Fatalf("unconfigured generic send %v", err)
	}
	if _, err := store.CancelLiveRegistration(ctx, freeBuyer, free.ID, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	if freeReg = registrationRead(freeBuyer, 200); len(freeReg.Notices) != 0 {
		t.Fatalf("revoked reminder %+v", freeReg.Notices)
	}
	if _, err := store.RegisterLiveEvent(ctx, freeBuyer, free.ID, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	freeReg = registrationRead(freeBuyer, 200)
	assertNotices(liveevents.PurchaseHistoryItem{Notices: freeReg.Notices}, "LIVE_EVENT_REGISTERED")
	if _, err := store.ChangeLiveEvent(ctx, owner, free.ID, liveevents.Cancelled, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	freeReg = registrationRead(freeBuyer, 200)
	assertNotices(liveevents.PurchaseHistoryItem{Notices: freeReg.Notices}, "LIVE_EVENT_CANCELLED")
	if freeReg.EventState != liveevents.Cancelled {
		t.Fatalf("canceled registration state %+v", freeReg)
	}
	registrationRead(first, 404)
	if _, err := store.LiveEvent(ctx, free.ID, first); !errors.Is(err, liveevents.ErrNotFound) {
		t.Fatalf("foreign cancelled free event %v", err)
	}

	if _, err := store.QueueDueLiveReminders(ctx, freeStart.Add(time.Hour), 100); err != nil {
		t.Fatal(err)
	}
	if err := store.db.QueryRowContext(ctx, `SELECT count(*) FROM notification_intents WHERE live_event_id=$1::uuid AND purpose='LIVE_EVENT_REMINDER'`, free.ID).Scan(&dueCount); err != nil || dueCount != 1 {
		t.Fatalf("duplicate/stale reminder %d %v", dueCount, err)
	}
	adminRecords, err := store.PlatformAdminRecords(ctx, admin, "notifications", "")
	if err != nil || !strings.Contains(string(adminRecords), "SUPPRESSED_STALE") || !strings.Contains(string(adminRecords), "TRANSPORT_NOT_CONFIGURED") {
		t.Fatalf("admin notices %s %v", adminRecords, err)
	}
	if os.Getenv("APGIC_RUN_LIVE_PURCHASE_BROWSER") == "1" {
		server := httptest.NewServer(api)
		defer server.Close()
		c := cookie(freeBuyer)
		payload, _ := json.Marshal([]map[string]string{{"identity": freeBuyer, "cookie": c.Name + "=" + c.Value}})
		config, _ := json.Marshal(map[string]string{"event": free.ID, "mode": "free-cancelled"})
		harness, err := filepath.Abs("../../../apps/web/e2e/live-event-purchase-real.mjs")
		if err != nil {
			t.Fatal(err)
		}
		runCtx, stop := context.WithTimeout(ctx, 2*time.Minute)
		defer stop()
		cmd := execCommand.CommandContext(runCtx, "node", harness)
		cmd.Env = append(os.Environ(), "APGIC_LIVE_HISTORY_TEST_ORIGIN="+server.URL, "APGIC_LIVE_HISTORY_TEST_BUYERS="+string(payload), "APGIC_LIVE_ORGANIZER_CANCEL_TEST="+string(config))
		output, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("real free event notice journey: %v %s", err, output)
		}
		t.Logf("%s", output)
	}
	// Recover the free registrations across fresh signed sessions, including
	// cancelled history and an actual eligible event. Media grant stays
	// provider-owned and no external network is used by this fixture.
	activeStart := time.Now().UTC().Add(10 * time.Minute)
	active, err := store.CreateLiveEvent(ctx, owner, org.ID, id(), liveevents.DraftInput{Title: "Free entry fixture", Format: liveevents.Webinar, StartsAt: activeStart, EndsAt: activeStart.Add(time.Hour), Capacity: 3, Currency: "RUB"}, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.BindLiveMedia(ctx, owner, active.ID, liveevents.MediaRoom{EventID: active.ID, OrganizationID: org.ID, ProviderInstanceID: mediaProvider, ConferenceID: "free-entry-" + id(), IntegrationID: "free-entry-int-" + id(), ProviderReadyAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	if _, err = store.ChangeLiveEvent(ctx, owner, active.ID, liveevents.Published, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	activeReg, err := store.RegisterLiveEvent(ctx, freeBuyer, active.ID, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	freeHistoryPath := "/v1/live-events/me/registrations"
	freeHistory := func(actor, path string, want int) liveevents.FreeRegistrationHistory {
		t.Helper()
		r := httptest.NewRequest(http.MethodGet, "https://localhost"+path, nil)
		if actor != "" {
			r.AddCookie(cookie(actor))
		}
		w := httptest.NewRecorder()
		api.ServeHTTP(w, r)
		if w.Code != want || !strings.Contains(w.Header().Get("Cache-Control"), "no-store") {
			t.Fatalf("free history HTTP %d want %d %s", w.Code, want, w.Body.String())
		}
		var result liveevents.FreeRegistrationHistory
		if want == 200 {
			if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
				t.Fatal(err)
			}
			if result.IdentityID != actor {
				t.Fatal("foreign owner history")
			}
		}
		return result
	}
	all := freeHistory(freeBuyer, freeHistoryPath, 200)
	if len(all.Items) != 2 {
		t.Fatalf("free history %+v", all)
	}
	byEvent := map[string]liveevents.FreeRegistrationItem{}
	for _, i := range all.Items {
		byEvent[i.EventID] = i
	}
	if byEvent[free.ID].EventState != liveevents.Cancelled || byEvent[active.ID].EventState != liveevents.Published || byEvent[active.ID].ID != activeReg.ID {
		t.Fatalf("free event recovery %+v", all)
	}
	if items := freeHistory(first, freeHistoryPath, 200).Items; len(items) != 0 {
		t.Fatalf("paid purchase leaked into free history %+v", items)
	}
	freeHistory("", freeHistoryPath, 401)
	freeHistory(first, freeHistoryPath+"?after="+activeReg.ID, 404)
	freeHistory(freeBuyer, freeHistoryPath+"?identity_id="+first, 400)
	firstPage := freeHistory(freeBuyer, freeHistoryPath+"?limit=1", 200)
	if len(firstPage.Items) != 1 || firstPage.NextCursor == "" {
		t.Fatalf("free cursor %+v", firstPage)
	}
	secondPage := freeHistory(freeBuyer, freeHistoryPath+"?limit=1&after="+firstPage.NextCursor, 200)
	if len(secondPage.Items) != 1 || secondPage.NextCursor != "" || secondPage.Items[0].ID == firstPage.Items[0].ID {
		t.Fatalf("free cursor %+v", secondPage)
	}
	joinHTTP(first, active.ID, first, 403)
	freeCalendar := calendarHTTP(freeBuyer, active.ID, freeBuyer, 200)
	if freeCalendar == paidCalendar || freeCalendar != calendarHTTP(freeBuyer, active.ID, freeBuyer, 200) {
		t.Fatal("free calendar identity/stability")
	}
	calendarHTTP(first, active.ID, first, 404)
	calendarHTTP(freeBuyer, free.ID, freeBuyer, 409)
	joinHTTP(freeBuyer, active.ID, first, 403)
	joinHTTP(freeBuyer, free.ID, freeBuyer, 409)
	if media.joins.Load() != 0 || media.enrolls.Load() != 0 {
		t.Fatal("unauthorized free path reached provider")
	}
	if grant := joinHTTP(owner, active.ID, owner, 200); grant["role"] != "host" {
		t.Fatalf("host grant %+v", grant)
	}
	if grant := joinHTTP(freeBuyer, active.ID, freeBuyer, 200); grant["role"] != "attendee" {
		t.Fatalf("attendee grant %+v", grant)
	}
	// A grant alone is not attendance. Reuse the canonical immutable provider
	// projection via the existing store, using synthetic facts only.
	attendanceRead := func(expected string) {
		t.Helper()
		items := freeHistory(freeBuyer, freeHistoryPath, 200).Items
		for _, item := range items {
			if item.EventID == active.ID {
				if item.Attendance != expected {
					t.Fatalf("participant history %s want %s", item.Attendance, expected)
				}
				req := httptest.NewRequest(http.MethodGet, "https://localhost/v1/live-events/"+active.ID+"/registration", nil)
				req.AddCookie(cookie(freeBuyer))
				req.Header.Set("X-Live-Identity", freeBuyer)
				w := httptest.NewRecorder()
				api.ServeHTTP(w, req)
				var result liveevents.Registration
				if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &result) != nil || result.Attendance != expected || !strings.Contains(w.Header().Get("Cache-Control"), "no-store") {
					t.Fatalf("participant readback %d %s", w.Code, w.Body.String())
				}
				return
			}
		}
		t.Fatal("missing participant registration")
	}
	attendanceRead("UNVERIFIED")
	exec(`INSERT INTO live_event_attendance_facts(id,event_id,registration_id,connector_instance_id,provider_event_id,fact_type,occurred_at) VALUES($1::uuid,$2::uuid,$3::uuid,$4::uuid,$5,'JOINED',clock_timestamp())`, id(), active.ID, activeReg.ID, mediaProvider, "ci-free-attendance-"+id())
	attendanceRead("TRANSPORT_ONLY")
	room, _, err := store.LiveMediaForJoin(ctx, freeBuyer, active.ID, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	at := time.Now().UTC()
	fact := liveevents.MediaParticipantFact{Joined: true, MediaReady: true, JoinCount: 1, ReconnectCount: 1, MediaReadyCount: 2, ConnectedSeconds: 12, FirstJoinedAt: at.Add(-12 * time.Second), FirstMediaReadyAt: at.Add(-11 * time.Second)}
	invalid := fact
	invalid.ReconnectCount = 0
	if err = store.SaveLiveAttendance(ctx, room, freeBuyer, invalid, at); !errors.Is(err, liveevents.ErrInvalid) {
		t.Fatalf("unproved media-ready count accepted: %v", err)
	}
	if err = store.SaveLiveAttendance(ctx, room, freeBuyer, fact, at); err != nil {
		t.Fatal(err)
	}
	if err = store.SaveLiveAttendance(ctx, room, freeBuyer, fact, at); err != nil {
		t.Fatal(err)
	}
	var count, reconnects, ready, snapshots int
	if err = store.db.QueryRowContext(ctx, `SELECT count(*), max(join_count), max(reconnect_count), max(media_ready_count)
        FROM live_event_attendance_snapshots WHERE event_id=$1::uuid AND identity_id=$2::uuid`, active.ID, freeBuyer).Scan(&snapshots, &count, &reconnects, &ready); err != nil || snapshots != 1 || count != 1 || reconnects != 1 || ready != 2 {
		t.Fatalf("exact reconnect evidence not persisted once: %d %d %d %d %v", snapshots, count, reconnects, ready, err)
	}
	attendanceRead("MEDIA_CONFIRMED")
	if media.joins.Load() != 2 || media.enrolls.Load() != 1 {
		t.Fatalf("free canonical media calls joins=%d enrolls=%d", media.joins.Load(), media.enrolls.Load())
	}
	if os.Getenv("APGIC_RUN_LIVE_PURCHASE_BROWSER") == "1" {
		server := httptest.NewServer(api)
		defer server.Close()
		c := cookie(freeBuyer)
		payload, _ := json.Marshal([]map[string]string{{"identity": freeBuyer, "cookie": c.Name + "=" + c.Value}})
		foreign := cookie(first)
		config, _ := json.Marshal(map[string]string{"event": active.ID, "cancelled_event": free.ID, "registration": activeReg.ID, "mode": "free-history", "foreign_cookie": foreign.Name + "=" + foreign.Value})
		harness, err := filepath.Abs("../../../apps/web/e2e/live-event-purchase-real.mjs")
		if err != nil {
			t.Fatal(err)
		}
		runCtx, stop := context.WithTimeout(ctx, 2*time.Minute)
		defer stop()
		cmd := execCommand.CommandContext(runCtx, "node", harness)
		cmd.Env = append(os.Environ(), "APGIC_LIVE_HISTORY_TEST_ORIGIN="+server.URL, "APGIC_LIVE_HISTORY_TEST_BUYERS="+string(payload), "APGIC_LIVE_ORGANIZER_CANCEL_TEST="+string(config))
		output, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("real free registration recovery/entry journey: %v %s", err, output)
		}
		t.Logf("%s", output)
	}
	if _, _, err := store.LiveMediaForJoin(ctx, freeBuyer, active.ID, time.Now().UTC().Add(6*time.Minute)); !errors.Is(err, liveevents.ErrUnavailable) {
		t.Fatalf("stale free media readiness %v", err)
	}
	raceBuyer := id()
	exec(`INSERT INTO identities(id) VALUES($1::uuid)`, raceBuyer)
	if _, err := store.RegisterLiveEvent(ctx, raceBuyer, active.ID, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	media.joinHook = func(identity string) error {
		if identity == raceBuyer {
			_, err := store.CancelLiveRegistration(ctx, raceBuyer, active.ID, time.Now().UTC())
			return err
		}
		return nil
	}
	joinHTTP(raceBuyer, active.ID, raceBuyer, 403)
	media.joinHook = nil
	calendarHTTP(raceBuyer, active.ID, raceBuyer, 409)
	banBuyer := id()
	exec(`INSERT INTO identities(id) VALUES($1::uuid)`, banBuyer)
	if _, err := store.RegisterLiveEvent(ctx, banBuyer, active.ID, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	calendarHTTP(banBuyer, active.ID, banBuyer, 200)
	if err := store.BanLiveParticipant(ctx, owner, active.ID, banBuyer, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	calendarHTTP(banBuyer, active.ID, banBuyer, 409)
	// Actual wall-clock expiry also maps to refund, never a resurrected seat.
	expiresEvent := makeEvent(time.Now().UTC().Add(3 * time.Second))
	expHold, expired := makeAttempt(expiresEvent, third, 12003)
	time.Sleep(time.Until(expHold.ExpiresAt) + 150*time.Millisecond)
	expRaw := signed(expired, 12003, "CONFIRMED", expired.AmountMinor)
	expOut, e := store.AcademyCommitBankCapture(ctx, expired.OrderID, expRaw, fakeBank(expRaw))
	if e != nil || !expOut.RefundRequested || expOut.Active || expOut.RegistrationID != "" {
		t.Fatalf("expired %+v %v", expOut, e)
	}
	expiredDetail := detailHTTP(third, third, expHold.ID, 200)
	if expiredDetail.OrderID == nil || *expiredDetail.OrderID != expired.OrderID || expiredDetail.Item.State != "EXPIRED" || expiredDetail.Item.RefundStatus != "REQUESTED" || expiredDetail.CapturedAmountMinor == nil || *expiredDetail.CapturedAmountMinor != expired.AmountMinor || expiredDetail.RefundVerifiedMinor != nil || expiredDetail.RegistrationID != nil {
		t.Fatalf("expired exact detail %+v", expiredDetail)
	}
	exec(`INSERT INTO platform_account_restrictions(identity_id,restricted_by) VALUES($1::uuid,$2::uuid)`, freeBuyer, owner)
	freeHistory(freeBuyer, freeHistoryPath, 403)
	calendarHTTP(freeBuyer, active.ID, freeBuyer, 404)
	exec(`INSERT INTO platform_account_restrictions(identity_id,restricted_by) VALUES($1::uuid,$2::uuid)`, first, owner)
	request(first, historyPath, 403)
	detailHTTP(first, first, hold.ID, 403)
	// Retained immutable evidence is no longer visible after confirmed
	// account deletion, consistently with free history and registration detail.
	request(attBuyer, historyPath, 200)
	if receipt, e := store.SubmitAccountDeletionRequest(ctx, attBuyer, "WEB"); e != nil || receipt.State != "REQUESTED" {
		t.Fatalf("canonical deletion request %+v %v", receipt, e)
	}
	sessionRef := fmt.Sprintf("session:%x", sha256.Sum256([]byte(cookie(attBuyer).Value)))
	if receipt, e := store.ConfirmAccountDeletionFromSession(ctx, attBuyer, sessionRef); e != nil || receipt.State != "IDENTITY_RECONFIRMED" {
		t.Fatalf("canonical reconfirmation %+v %v", receipt, e)
	}
	request(attBuyer, historyPath, 403)
	deletedReq := httptest.NewRequest(http.MethodGet, "https://localhost/v1/live-events/"+attended.ID+"/registration", nil)
	deletedReq.AddCookie(cookie(attBuyer))
	rec := httptest.NewRecorder()
	api.ServeHTTP(rec, deletedReq)
	if rec.Code != 404 || !strings.Contains(rec.Header().Get("Cache-Control"), "no-store") {
		t.Fatalf("historical detail after deletion %d %s", rec.Code, rec.Body.String())
	}
}
