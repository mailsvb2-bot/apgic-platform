package httpapi

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/academy"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/payments"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/persistentid"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/runtimepostgres"
)

func TestAcademySellerBankHistorySignedPostgres(t *testing.T) {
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
	if _, err = store.AcademySetCourseOffer(author, course.ID, "PAID", 12300); err != nil {
		t.Fatal(err)
	}
	provider, config, terminal := id(), id(), "fixture-"+id()
	credential := "secret-version/" + terminal + "/1"
	exec(`INSERT INTO connector_instances(id,capability_class,provider_kind,status,config_ref) VALUES($1,'PAYMENT_PROVIDER','TBANK','ACTIVE',$2)`, provider, "secret://isolated-ci/"+terminal)
	exec(`INSERT INTO payment_provider_config_versions(id,provider_instance_id,config_version,status,priority,manifest_version,certification_evidence_refs,jurisdiction_codes,currencies,method_codes,rail_codes,execution_owner,credential_version_ref,effective_from)
 VALUES($1,$2,'test-v1','ACTIVE',1,'test-manifest',ARRAY['ci/certification'],ARRAY['RU'],ARRAY['RUB'],ARRAY['BANK_CARD'],ARRAY['APGIC_PAYMENT_PROVIDER'],'EXTERNAL_PROVIDER',$3,now()-interval '1 minute')`, config, provider, credential)
	exec(`INSERT INTO commerce_bank_seller_bindings(id,product_owner_ref,provider_config_id,terminal_key,credential_version_ref,approved_config_sha256,approval_evidence_ref,approved_by,approved_at) VALUES($1,$2,$3,$4,$5,repeat('a',64),'ci/approval',$6,now()-interval '1 minute')`, id(), owner, config, terminal, credential, author)
	exec(`INSERT INTO payment_provider_health_snapshots(id,provider_config_id,health,conversion_rate_bps,latency_p95_ms,provider_reported_fee_bps,reconciliation_pending_count,reconciliation_mismatch_count,guardrail_action,evidence_refs,observed_at) VALUES($1,$2,'HEALTHY',10000,1,0,0,0,'ALLOW_NEW_ATTEMPTS',ARRAY['ci/health'],now())`, id(), config)
	policy := runtimepostgres.AcademyBankLegalPolicy{SellerRef: owner, CommercialOwnerRef: owner, PaymentRecipientRef: owner, PlatformRole: "DIRECT_SELLER", FiscalResponsibilityRef: owner, RefundResponsibilityRef: owner, PayoutBeneficiaryRef: owner, LegalPolicyVersion: "test-v1", PricingPolicyVersion: "test-v1", CommissionPolicyVersion: "test-v1", RoutingPolicyVersion: "test-v1", ProviderConfigID: config, CommissionMinor: 123}

	attempt, err := store.AcademyPrepareBankAttempt(buyer, course.ID, "sales-"+id(), policy)
	if err != nil {
		t.Fatal(err)
	}
	other, err := store.AcademyPrepareBankAttempt(foreign, course.ID, "sales-"+id(), policy)
	if err != nil {
		t.Fatal(err)
	}
	key := []byte(strings.Repeat("z", 48))
	manager, err := newClientSessionManager(key, nil)
	if err != nil {
		t.Fatal(err)
	}
	cookie := func(actor string) *http.Cookie {
		v, e := manager.issue(actor)
		if e != nil {
			t.Fatal(e)
		}
		return v
	}
	server := httptest.NewTLSServer(New(Options{Academy: store, ClientSessionKey: key}))
	defer server.Close()
	read := func(path, actor string, want int, out any) {
		t.Helper()
		r, e := http.NewRequest("GET", server.URL+path, nil)
		if e != nil {
			t.Fatal(e)
		}
		if actor != "" {
			r.AddCookie(cookie(actor))
		}
		res, e := server.Client().Do(r)
		if e != nil {
			t.Fatal(e)
		}
		defer res.Body.Close()
		raw, e := io.ReadAll(res.Body)
		if e != nil || res.StatusCode != want {
			t.Fatalf("GET %s %d expected %d: %s %v", path, res.StatusCode, want, raw, e)
		}
		if want == 200 {
			if !strings.Contains(res.Header.Get("Cache-Control"), "no-store") || json.Unmarshal(raw, out) != nil {
				t.Fatalf("invalid private response %s", raw)
			}
			if actor == author && (strings.Contains(string(raw), buyer) || strings.Contains(string(raw), foreign) || strings.Contains(string(raw), terminal)) {
				t.Fatal("private provider/buyer data leaked")
			}
		}
	}
	path := "/v1/academy/author/bank/orders"
	var page academy.SellerBankOrderHistory
	read(path, author, 200, &page)
	if page.IdentityID != author || page.Scope != academy.SellerDirectBankScope || len(page.Orders) != 2 || page.Orders[0].OrderID != other.OrderID {
		t.Fatalf("history %+v", page)
	}
	read(path+"?limit=1", author, 200, &page)
	if page.NextCursor != other.OrderID {
		t.Fatalf("cursor %+v", page)
	}
	read(path+"?limit=1&cursor="+page.NextCursor, author, 200, &page)
	if len(page.Orders) != 1 || page.Orders[0].OrderID != attempt.OrderID || page.Orders[0].CapturedMinor != nil || page.Orders[0].AmountMinor != 12300 || page.Orders[0].OrderCommissionMinor != 123 {
		t.Fatalf("initial row %+v", page)
	}
	read(path, buyer, 200, &page)
	if len(page.Orders) != 0 {
		t.Fatal("foreign seller data")
	}
	read(path+"?cursor="+attempt.OrderID, buyer, 404, nil)
	read(path+"?limit=1&limit=2", author, 400, nil)
	read(path, "", 401, nil)
	if err = store.AcademyClaimBankInit(buyer, attempt.OrderID, attempt.AttemptID); err != nil {
		t.Fatal(err)
	}
	if err = store.AcademyBindBankInit(buyer, attempt.OrderID, attempt.AttemptID, terminal, "123456"); err != nil {
		t.Fatal(err)
	}
	secret := "isolated-test-only-password"
	fields := map[string]any{"TerminalKey": terminal, "OrderId": attempt.OrderID, "PaymentId": 123456, "Amount": attempt.AmountMinor, "Status": "CONFIRMED", "Success": true, "ErrorCode": "0"}
	sign := func() []byte {
		delete(fields, "Token")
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
	signed := sign()
	calls := 0
	bank, err := payments.NewTBankAcquiring(terminal, secret, &http.Client{Transport: academyRecoveryTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		if !strings.HasSuffix(r.URL.Path, "/GetState") {
			t.Fatalf("unexpected provider operation %s", r.URL.Path)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(signed)))}, nil
	})})
	if err != nil {
		t.Fatal(err)
	}
	captured, err := store.AcademyCommitBankCapture(ctx, attempt.OrderID, signed, bank)
	if err != nil || !captured.Active || calls != 1 {
		t.Fatalf("capture %+v %v %d", captured, err, calls)
	}
	read(path+"?cursor="+other.OrderID, author, 200, &page)
	row := page.Orders[0]
	if row.CapturedMinor == nil || *row.CapturedMinor != 12300 || row.CapturedAt == nil || row.FiscalReceiptState != "NOT_VERIFIED" || row.PayoutState != "NOT_VERIFIED" || row.RequiresReconciliation {
		t.Fatalf("verified row %+v", row)
	}
	var status academy.BankOrderStatus
	read("/v1/academy/bank/orders/"+attempt.OrderID, buyer, 200, &status)
	if status.NextAction != "OPEN_COURSE" || status.FiscalReceiptState != "NOT_VERIFIED" || status.RefundVerified {
		t.Fatalf("buyer %+v", status)
	}
	if _, err = store.AcademySetCourseOffer(author, course.ID, "PAID", 45600); err != nil {
		t.Fatal(err)
	}
	read(path+"?cursor="+other.OrderID, author, 200, &page)
	if page.Orders[0].AmountMinor != 12300 || page.Orders[0].OrderCommissionMinor != 123 {
		t.Fatal("historical order changed")
	}
	if calls != 1 {
		t.Fatal("read made provider call")
	}
	refund := id()
	exec(`INSERT INTO refund_requests(id,booking_id,order_id,original_payment_attempt_id,original_provider_config_id,amount_minor,currency,policy_version,policy_decision,reason_code,idempotency_key,execution_owner,state,created_at,updated_at)
 VALUES($1,NULL,$2,$3,$4,$5,'RUB','fixture-direct-refund-v1','ALLOW','FIXTURE_REFUND',$6,'EXTERNAL_PROVIDER','REQUESTED',now(),now())`, refund, attempt.OrderID, attempt.AttemptID, config, attempt.AmountMinor, "fixture-refund-"+refund)
	t.Setenv("APGIC_TBANK_ACADEMY_REFUND_ENABLED", "false")
	t.Setenv("APGIC_TBANK_CONSULTATION_REFUND_ENABLED", "false")
	t.Setenv("APGIC_TBANK_LIVE_EVENT_REFUND_ENABLED", "true")
	if err = store.AcademyExecuteApprovedBankRefund(ctx, refund); !errors.Is(err, academy.ErrConflict) {
		t.Fatalf("event flag selected Academy refund %v", err)
	}
	t.Setenv("APGIC_TBANK_LIVE_EVENT_REFUND_ENABLED", "false")
	exec(`UPDATE refund_requests SET state='SENT',provider_reference=(SELECT provider_reference FROM payment_attempts WHERE id=$2),updated_at=now() WHERE id=$1`, refund, attempt.AttemptID)
	read(path+"?cursor="+other.OrderID, author, 200, &page)
	if page.Orders[0].VerifiedRefundMinor != nil || page.Orders[0].RefundState != "SENT" || !page.Orders[0].RequiresReconciliation {
		t.Fatalf("unverified refund %+v", page.Orders[0])
	}
	fields["Status"] = "REFUNDED"
	signed = sign()
	if err = store.AcademyCommitBankRefund(ctx, attempt.OrderID, signed, bank); err != nil {
		t.Fatalf("verified synthetic refund %v", err)
	}
	read(path+"?cursor="+other.OrderID, author, 200, &page)
	row = page.Orders[0]
	if row.VerifiedRefundMinor == nil || *row.VerifiedRefundMinor != 12300 || row.RefundConfirmedAt == nil || row.RequiresReconciliation {
		t.Fatalf("verified refund %+v", row)
	}
	read("/v1/academy/bank/orders/"+attempt.OrderID, buyer, 200, &status)
	if !status.RefundVerified || status.EntitlementActive || status.NextAction != "REFUNDED" || status.FiscalReceiptState != "NOT_VERIFIED" {
		t.Fatalf("buyer refunded %+v", status)
	}
	if calls != 2 {
		t.Fatal("unexpected provider operations")
	}
	exec(`INSERT INTO platform_account_restrictions(identity_id,restricted_by) VALUES($1,$2)`, author, foreign)
	read(path, author, 403, nil)
}
