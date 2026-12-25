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
	"sync/atomic"
	"testing"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/academy"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/payments"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/persistentid"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/runtimepostgres"
)

// Keep all real HTTP and PostgreSQL owner paths. Only the server-controlled
// bank transport fixture replaces the real operator secret and network.
type academyPublicationCheckoutFixture struct {
	*runtimepostgres.Checker
	policy runtimepostgres.AcademyBankLegalPolicy
	bank   *payments.TBankAcquiring
	calls  atomic.Int32
}

func (f *academyPublicationCheckoutFixture) AcademyStartBankCheckout(ctx context.Context, buyer, course, key string) (academy.BankCheckoutRedirect, error) {
	f.calls.Add(1)
	receipt := json.RawMessage(`{"Taxation":"usn_income","Items":[{"Name":"Course","Price":259900,"Quantity":1,"Amount":259900,"Tax":"none","PaymentObject":"service"}]}`)
	result, err := f.Checker.AcademyRunBankCheckout(ctx, buyer, course, key, f.policy, receipt, "Course", "https://apgic.ru/v1/payments/tbank/notification", f.bank)
	return academy.BankCheckoutRedirect{OrderID: result.OrderID, PaymentURL: result.PaymentURL, State: result.State}, err
}
func TestAcademyExplicitCommercialPublicationSignedPostgres(t *testing.T) {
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
	defer store.Close()
	id := func() string {
		v, e := persistentid.New()
		if e != nil {
			t.Fatal(e)
		}
		return v
	}
	author, buyer, other, approver := id(), id(), id(), id()
	exec := func(query string, args ...any) {
		if _, e := db.Exec(query, args...); e != nil {
			t.Fatalf("fixture: %v", e)
		}
	}
	for _, actor := range []string{author, buyer, other, approver} {
		exec(`INSERT INTO identities(id) VALUES($1::uuid)`, actor)
	}
	fixture := &academyPublicationCheckoutFixture{Checker: store}
	key := []byte(strings.Repeat("q", 48))
	manager, e := newClientSessionManager(key, nil)
	if e != nil {
		t.Fatal(e)
	}
	cookie := func(actor string) *http.Cookie {
		c, e := manager.issue(actor)
		if e != nil {
			t.Fatal(e)
		}
		return c
	}
	authorCookie, buyerCookie, otherCookie := cookie(author), cookie(buyer), cookie(other)
	server := httptest.NewTLSServer(New(Options{Academy: fixture, ClientSessionKey: key}))
	defer server.Close()
	request := func(method, path string, c *http.Cookie, body string, want int, out any) {
		t.Helper()
		r, e := http.NewRequest(method, server.URL+path, strings.NewReader(body))
		if e != nil {
			t.Fatal(e)
		}
		if c != nil {
			r.AddCookie(c)
		}
		r.Header.Set("Content-Type", "application/json")
		if strings.HasSuffix(path, "/checkout") {
			r.Header.Set("Idempotency-Key", "publication-fixture-checkout-1")
		}
		resp, e := server.Client().Do(r)
		if e != nil {
			t.Fatal(e)
		}
		defer resp.Body.Close()
		raw, e := io.ReadAll(resp.Body)
		if e != nil || resp.StatusCode != want {
			t.Fatalf("%s %s got %d want %d %s %v", method, path, resp.StatusCode, want, raw, e)
		}
		if out != nil && json.Unmarshal(raw, out) != nil {
			t.Fatalf("response %s", raw)
		}
		if strings.HasSuffix(path, "/commercial-publication") && !strings.Contains(resp.Header.Get("Cache-Control"), "no-store") {
			t.Fatal("author readback must be private no-store")
		}
	}
	var course academy.Course
	request("POST", "/v1/academy/drafts", authorCookie, `{"title":"Standalone course publication","description":"Signed teaching fixture"}`, 201, &course)
	base := "/v1/academy/courses/" + course.ID
	version := base + "/versions/" + course.VersionID
	pub := base + "/commercial-publication"
	var state academy.CommercialPublication
	var catalog struct {
		Courses []academy.Course `json:"courses"`
	}
	var offer academy.CourseOffer
	request("GET", pub, authorCookie, "", 200, &state)
	if state.CanPublish || state.ProductState != "DRAFT" || state.BlockingReason != "CURRICULUM_NOT_READY" {
		t.Fatalf("pre-release %+v", state)
	}
	request("GET", pub, buyerCookie, "", 403, nil)
	request("GET", pub, nil, "", 401, nil)
	var module academy.Module
	request("POST", version+"/modules", authorCookie, `{"title":"Start","ordinal":1}`, 201, &module)
	request("POST", version+"/modules/"+module.ID+"/lessons", authorCookie, `{"title":"Reading","kind":"READING","ordinal":1,"body":"Synthetic original content"}`, 201, nil)
	request("POST", version+"/rights/original", authorCookie, `{"provenance_ref":"original/publication-proof","acknowledged":true}`, 201, nil)
	request("POST", version+"/publish", authorCookie, "", 200, nil)
	request("POST", base+"/offer", authorCookie, `{"access_mode":"PAID","price_minor":259900}`, 200, &offer)
	body := func(version string, revision int64) string {
		return fmt.Sprintf(`{"expected_version_id":%q,"expected_offer_revision":%d}`, version, revision)
	}
	request("GET", pub, authorCookie, "", 200, &state)
	if state.CanPublish || state.ProductState != "DRAFT" || state.BlockingReason != "SELLER_NOT_APPROVED" || state.OfferRevision != offer.Revision {
		t.Fatalf("no seller authority %+v", state)
	}
	request("POST", pub, authorCookie, body(course.VersionID, offer.Revision), 409, nil)
	request("GET", "/v1/academy/courses", nil, "", 200, &catalog)
	for _, row := range catalog.Courses {
		if row.ID == course.ID {
			t.Fatal("unpublished paid draft exposed in catalog")
		}
	}
	request("POST", base+"/checkout", buyerCookie, `{}`, 409, nil)
	if fixture.calls.Load() != 0 {
		t.Fatal("unpublished product reached bank")
	}
	owner := "identity/" + author
	provider, config, terminal := id(), id(), "fixture-pub-"+id()
	credential := "secret-version/" + terminal + "/1"
	exec(`INSERT INTO connector_instances(id,capability_class,provider_kind,status,config_ref) VALUES($1,'PAYMENT_PROVIDER','TBANK','ACTIVE',$2)`, provider, "secret://isolated-ci/"+terminal)
	exec(`INSERT INTO payment_provider_config_versions(id,provider_instance_id,config_version,status,priority,manifest_version,certification_evidence_refs,jurisdiction_codes,currencies,method_codes,rail_codes,execution_owner,credential_version_ref,effective_from)
 VALUES($1,$2,'test-v1','ACTIVE',1,'test-manifest',ARRAY['ci/certification'],ARRAY['RU'],ARRAY['RUB'],ARRAY['BANK_CARD'],ARRAY['APGIC_PAYMENT_PROVIDER'],'EXTERNAL_PROVIDER',$3,now()-interval '1 minute')`, config, provider, credential)
	seller := id()
	exec(`INSERT INTO commerce_bank_seller_bindings(id,product_owner_ref,provider_config_id,terminal_key,credential_version_ref,approved_config_sha256,approval_evidence_ref,approved_by,approved_at) VALUES($1,$2,$3,$4,$5,repeat('a',64),'ci/approval',$6,now()-interval '1 minute')`, seller, owner, config, terminal, credential, approver)
	exec(`INSERT INTO payment_provider_health_snapshots(id,provider_config_id,health,conversion_rate_bps,latency_p95_ms,provider_reported_fee_bps,reconciliation_pending_count,reconciliation_mismatch_count,guardrail_action,evidence_refs,observed_at) VALUES($1,$2,'HEALTHY',10000,1,0,0,0,'ALLOW_NEW_ATTEMPTS',ARRAY['ci/health'],now())`, id(), config)
	fixture.policy = runtimepostgres.AcademyBankLegalPolicy{SellerRef: owner, CommercialOwnerRef: owner, PaymentRecipientRef: owner, PlatformRole: "DIRECT_SELLER", FiscalResponsibilityRef: owner, RefundResponsibilityRef: owner, PayoutBeneficiaryRef: owner, LegalPolicyVersion: "test-v1", PricingPolicyVersion: "test-v1", CommissionPolicyVersion: "test-v1", RoutingPolicyVersion: "test-v1", ProviderConfigID: config}
	var bankCalls atomic.Int32
	fixture.bank, err = payments.NewTBankAcquiring(terminal, "synthetic-pub-test-secret", &http.Client{Transport: academyRecoveryTransport(func(r *http.Request) (*http.Response, error) {
		bankCalls.Add(1)
		if !strings.HasSuffix(r.URL.Path, "/Init") {
			return nil, errors.New("unexpected provider operation")
		}
		var req map[string]any
		if json.NewDecoder(r.Body).Decode(&req) != nil || req["Amount"] != float64(259900) || req["TerminalKey"] != terminal {
			t.Fatal("incorrect canonical Init")
		}
		if err := payments.VerifyTBankNotificationToken(req, "synthetic-pub-test-secret"); err != nil {
			t.Fatal(err)
		}
		raw := fmt.Sprintf(`{"Success":true,"ErrorCode":"0","PaymentId":"765432112","OrderId":%q,"Status":"NEW","PaymentURL":"https://securepay.tinkoff.ru/payment/test"}`, req["OrderId"])
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(raw)), Header: http.Header{}}, nil
	})})
	if err != nil {
		t.Fatal(err)
	}
	request("GET", pub, authorCookie, "", 200, &state)
	if !state.CanPublish || !state.SellerApproved || state.ProductState != "DRAFT" {
		t.Fatalf("explicit readiness %+v", state)
	}
	request("POST", pub, buyerCookie, body(course.VersionID, offer.Revision), 403, nil)
	request("POST", pub, authorCookie, body(id(), offer.Revision), 409, nil)
	request("POST", pub, authorCookie, body(course.VersionID, offer.Revision+1), 409, nil)
	// The first and replayed explicit action reuse the same Product and one audit.
	for i := 0; i < 2; i++ {
		request("POST", pub, authorCookie, body(course.VersionID, offer.Revision), 200, &state)
		if state.ProductState != "PUBLISHED" || state.ProductID != course.ProductID || state.CanPublish {
			t.Fatalf("publish %+v", state)
		}
	}
	request("GET", pub, authorCookie, "", 200, &state)
	if state.ProductState != "PUBLISHED" {
		t.Fatal("publication readback absent")
	}
	var count int
	if err = db.QueryRow(`SELECT count(*) FROM audit_records WHERE action='product.published' AND resource_ref=$1`, course.ProductID).Scan(&count); err != nil || count != 1 {
		t.Fatalf("product publication audit count %d %v", count, err)
	}
	if err = db.QueryRow(`SELECT count(*) FROM specialist_publications WHERE specialist_id IN (SELECT id FROM specialist_profiles WHERE identity_id=$1)`, author).Scan(&count); err != nil || count != 0 {
		t.Fatal("Academy commercial publication minted qualification")
	}
	request("GET", "/v1/academy/courses", nil, "", 200, &catalog)
	found := false
	for _, row := range catalog.Courses {
		if row.ID == course.ID {
			found = true
		}
	}
	if !found {
		t.Fatal("explicitly published paid course missing from public catalog")
	}
	var redirect academy.BankCheckoutRedirect
	request("POST", base+"/checkout", buyerCookie, `{}`, 201, &redirect)
	if redirect.OrderID == "" || redirect.State != "SENT" || bankCalls.Load() != 1 {
		t.Fatalf("verified synthetic bank preflight %+v calls %d", redirect, bankCalls.Load())
	}
	if _, err = store.AcademyEnroll(buyer, course.ID); !errors.Is(err, academy.ErrEntitlement) {
		t.Fatal("unpaid redirect granted access")
	}
	// An already CREATED order cannot proceed after account or seller authority withdrawal.
	prepared, err := store.AcademyPrepareBankAttempt(other, course.ID, "fixture-other-buyer", fixture.policy)
	if err != nil {
		t.Fatal(err)
	}
	exec(`INSERT INTO platform_account_restrictions(identity_id,restricted_by) VALUES($1,$2)`, author, approver)
	request("GET", pub, authorCookie, "", 403, nil)
	request("POST", base+"/checkout", otherCookie, `{}`, 409, nil)
	if err = store.AcademyClaimBankInit(other, prepared.OrderID, prepared.AttemptID); !errors.Is(err, academy.ErrDenied) {
		t.Fatalf("restricted author claim %v", err)
	}
	exec(`UPDATE platform_account_restrictions SET restored_at=now() WHERE identity_id=$1`, author)
	exec(`UPDATE commerce_bank_seller_bindings SET revoked_at=now() WHERE id=$1`, seller)
	if err = store.AcademyClaimBankInit(other, prepared.OrderID, prepared.AttemptID); !errors.Is(err, academy.ErrDenied) {
		t.Fatalf("revoked seller claim %v", err)
	}
	if bankCalls.Load() != 1 {
		t.Fatal("revoked authority produced external operation")
	}
}
