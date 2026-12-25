package httpapi

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/academy"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/payments"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/persistentid"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/runtimepostgres"
)

type academyRecoveryTransport func(*http.Request) (*http.Response, error)

func (f academyRecoveryTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// Real migrated PostgreSQL + signed HTTPS. PSP responses are deliberately
// process-local synthetic receipts: never live bank operations or payments.
func TestAcademyBankRecoveryAcrossDevicesAndRestartPostgres(t *testing.T) {
	dsn := os.Getenv("APGIC_ORGANIZATION_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("isolated migrated PostgreSQL required")
	}
	ctx := context.Background()
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store, err := runtimepostgres.Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if store != nil {
			store.Close()
		}
	}()
	id := func() string {
		v, e := persistentid.New()
		if e != nil {
			t.Fatal(e)
		}
		return v
	}
	author, buyer, foreign, product := id(), id(), id(), id()
	exec := func(query string, args ...any) {
		if _, e := db.Exec(query, args...); e != nil {
			t.Fatalf("fixture: %v", e)
		}
	}
	for _, actor := range []string{author, buyer, foreign} {
		exec(`INSERT INTO identities(id) VALUES($1::uuid)`, actor)
	}
	owner := "identity/" + author
	exec(`INSERT INTO products(id,owner_type,owner_id,commercial_owner_ref,revenue_beneficiary_ref,author_refs,name,status,published_at) VALUES($1,'IDENTITY',$2,$3,$3,ARRAY[$3]::text[],'Recovery fixture','PUBLISHED',now())`, product, author, owner)
	course, err := store.AcademyCreateCourse(author, academy.Course{ProductID: product, Title: "Recovery fixture"})
	if err != nil {
		t.Fatal(err)
	}
	mod, err := store.AcademyAddModule(author, course.ID, course.VersionID, academy.Module{Title: "Start", Ordinal: 1})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.AcademyAddLesson(author, course.ID, course.VersionID, mod.ID, academy.Lesson{Title: "Introduction", Kind: academy.Reading, Ordinal: 1, Body: "Synthetic test lesson"}); err != nil {
		t.Fatal(err)
	}
	if _, err = store.AcademyDeclareOriginalRights(author, course.ID, course.VersionID, "original/recovery-test"); err != nil {
		t.Fatal(err)
	}
	if _, err = store.AcademyPublish(author, course.ID, course.VersionID); err != nil {
		t.Fatal(err)
	}
	if _, err = store.AcademySetCourseOffer(author, course.ID, "PAID", 259900); err != nil {
		t.Fatal(err)
	}
	provider, config, terminal := id(), id(), "fixture-"+id()
	credential := "secret-version/" + terminal + "/1"
	exec(`INSERT INTO connector_instances(id,capability_class,provider_kind,status,config_ref) VALUES($1,'PAYMENT_PROVIDER','TBANK','ACTIVE',$2)`, provider, "secret://isolated-ci/"+terminal)
	exec(`INSERT INTO payment_provider_config_versions(id,provider_instance_id,config_version,status,priority,manifest_version,certification_evidence_refs,jurisdiction_codes,currencies,method_codes,rail_codes,execution_owner,credential_version_ref,effective_from)
 VALUES($1,$2,'test-v1','ACTIVE',1,'test-manifest',ARRAY['ci/certification'],ARRAY['RU'],ARRAY['RUB'],ARRAY['BANK_CARD'],ARRAY['APGIC_PAYMENT_PROVIDER'],'EXTERNAL_PROVIDER',$3,now()-interval '1 minute')`, config, provider, credential)
	exec(`INSERT INTO commerce_bank_seller_bindings(id,product_owner_ref,provider_config_id,terminal_key,credential_version_ref,approved_config_sha256,approval_evidence_ref,approved_by,approved_at) VALUES($1,$2,$3,$4,$5,repeat('a',64),'ci/approval',$6,now()-interval '1 minute')`, id(), owner, config, terminal, credential, author)
	exec(`INSERT INTO payment_provider_health_snapshots(id,provider_config_id,health,conversion_rate_bps,latency_p95_ms,provider_reported_fee_bps,reconciliation_pending_count,reconciliation_mismatch_count,guardrail_action,evidence_refs,observed_at) VALUES($1,$2,'HEALTHY',10000,1,0,0,0,'ALLOW_NEW_ATTEMPTS',ARRAY['ci/health'],now())`, id(), config)
	policy := runtimepostgres.AcademyBankLegalPolicy{SellerRef: owner, CommercialOwnerRef: owner, PaymentRecipientRef: owner, PlatformRole: "DIRECT_SELLER", FiscalResponsibilityRef: owner, RefundResponsibilityRef: owner, PayoutBeneficiaryRef: owner, LegalPolicyVersion: "test-v1", PricingPolicyVersion: "test-v1", CommissionPolicyVersion: "test-v1", RoutingPolicyVersion: "test-v1", ProviderConfigID: config}
	const n = 2
	var got [n]runtimepostgres.AcademyBankAttempt
	var errs [n]error
	var wg sync.WaitGroup
	for i := range got {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			got[i], errs[i] = store.AcademyPrepareBankAttempt(buyer, course.ID, fmt.Sprintf("device-request-%d", i), policy)
		}(i)
	}
	wg.Wait()
	if errs[0] != nil || errs[1] != nil || got[0].OrderID != got[1].OrderID || got[0].AttemptID != got[1].AttemptID {
		t.Fatalf("parallel device checkout %v %+v", errs, got)
	}
	order := got[0].OrderID
	var count int
	if err = db.QueryRow(`SELECT count(*) FROM orders WHERE direct_buyer_identity_id=$1 AND product_id=$2`, buyer, product).Scan(&count); err != nil || count != 1 {
		t.Fatalf("orders %d %v", count, err)
	}
	key := []byte(strings.Repeat("z", 48))
	manager, err := newClientSessionManager(key, nil)
	if err != nil {
		t.Fatal(err)
	}
	setCookie := func(actor string) *http.Cookie {
		cookie, e := manager.issue(actor)
		if e != nil {
			t.Fatal(e)
		}
		return cookie
	}
	ownerCookie, foreignCookie := setCookie(buyer), setCookie(foreign)
	start := func() *httptest.Server {
		return httptest.NewTLSServer(New(Options{Academy: store, ClientSessionKey: key}))
	}
	server := start()
	defer func() { server.Close() }()
	read := func(path string, cookie *http.Cookie, want int, out any) {
		t.Helper()
		r, e := http.NewRequest("GET", server.URL+path, nil)
		if e != nil {
			t.Fatal(e)
		}
		if cookie != nil {
			r.AddCookie(cookie)
		}
		resp, e := server.Client().Do(r)
		if e != nil {
			t.Fatal(e)
		}
		defer resp.Body.Close()
		raw, e := io.ReadAll(resp.Body)
		if e != nil || resp.StatusCode != want {
			t.Fatalf("read %s: %d want %d %s %v", path, resp.StatusCode, want, raw, e)
		}
		if want == 200 && (!strings.Contains(resp.Header.Get("Cache-Control"), "no-store") || json.Unmarshal(raw, out) != nil) {
			t.Fatalf("private read %s", raw)
		}
	}
	current := "/v1/academy/courses/" + course.ID + "/checkout/status"
	history := "/v1/academy/bank/orders"
	var status academy.BankOrderStatus
	var orders academy.BankOrderHistory
	read(current, ownerCookie, 200, &status)
	if status.OrderID != order || status.NextAction != "CONTINUE_CHECKOUT" || status.EntitlementActive {
		t.Fatalf("unclaimed recovery %+v", status)
	}
	read(history, ownerCookie, 200, &orders)
	if orders.IdentityID != buyer || len(orders.Orders) != 1 || orders.Orders[0].OrderID != order {
		t.Fatalf("history %+v", orders)
	}
	read(current, foreignCookie, 404, nil)
	read(history+"/"+order, foreignCookie, 404, nil)
	read(history, foreignCookie, 200, &orders)
	if len(orders.Orders) != 0 {
		t.Fatal("foreign order leak")
	}
	read(history, nil, 401, nil)
	var calls atomic.Int32
	secret := "synthetic-test-secret"
	bank, err := payments.NewTBankAcquiring(terminal, secret, &http.Client{Transport: academyRecoveryTransport(func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		if !strings.HasSuffix(r.URL.Path, "/Init") {
			return nil, errors.New("unexpected provider operation")
		}
		body := fmt.Sprintf(`{"Success":true,"ErrorCode":"0","PaymentId":"765432111","OrderId":%q,"Status":"NEW","PaymentURL":"https://securepay.tinkoff.ru/payment/test"}`, order)
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}}, nil
	})})
	if err != nil {
		t.Fatal(err)
	}
	receipt := func(amount int) json.RawMessage {
		return json.RawMessage(fmt.Sprintf(`{"Taxation":"usn_income","Items":[{"Name":"Course","Price":%d,"Quantity":1,"Amount":%d,"Tax":"none","PaymentObject":"service"}]}`, amount, amount))
	}
	if _, err = store.AcademyRunBankCheckout(ctx, buyer, course.ID, "late-device-4", policy, receipt(123), "Course", "https://apgic.ru/v1/payments/tbank/notification", bank); !errors.Is(err, academy.ErrConflict) || calls.Load() != 0 {
		t.Fatalf("stale receipt must not claim/send: %v %d", err, calls.Load())
	}
	read(current, ownerCookie, 200, &status)
	if status.NextAction != "CONTINUE_CHECKOUT" {
		t.Fatalf("stranded order %+v", status)
	}
	if _, err = store.AcademyRunBankCheckout(ctx, buyer, course.ID, "late-device-5", policy, receipt(259900), "Course", "https://apgic.ru/v1/payments/tbank/notification", bank); err != nil || calls.Load() != 1 {
		t.Fatalf("safe continuation %v calls %d", err, calls.Load())
	}
	if _, err = store.AcademyRunBankCheckout(ctx, buyer, course.ID, "late-device-6", policy, receipt(259900), "Course", "https://apgic.ru/v1/payments/tbank/notification", bank); !errors.Is(err, academy.ErrConflict) || calls.Load() != 1 {
		t.Fatalf("new key repeated Init %v calls %d", err, calls.Load())
	}
	server.Close()
	store.Close()
	store = nil
	store, err = runtimepostgres.Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	server = start()
	newCookie := setCookie(buyer)
	read(current, newCookie, 200, &status)
	if status.OrderID != order || status.PaymentState != "SENT" || status.NextAction != "CHECK_STATUS" || status.EntitlementActive {
		t.Fatalf("fresh device after restart %+v", status)
	}
	read(history, newCookie, 200, &orders)
	if len(orders.Orders) != 1 || !orders.Orders[0].HasProviderReference {
		t.Fatalf("durable history %+v", orders)
	}
	if _, err = store.AcademyEnroll(buyer, course.ID); !errors.Is(err, academy.ErrEntitlement) {
		t.Fatalf("redirect manufactured enrollment %v", err)
	}
}
