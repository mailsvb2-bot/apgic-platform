package runtimepostgres

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/academy"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/payments"
)

// Only the isolated migration database is permitted. The fixture emulates
// a missing historical projection after real signed capture + fake transport
// GetState and never contacts a bank.
func TestVerifiedAcademyEntitlementRecovery(t *testing.T) {
	dsn := os.Getenv("APGIC_ENTITLEMENT_RECOVERY_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("requires exclusively isolated migrated database")
	}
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
	author, buyer, foreign := id(), id(), id()
	for _, v := range []string{author, buyer, foreign} {
		exec("INSERT INTO identities(id) VALUES($1::uuid)", v)
	}
	product := id()
	exec(`INSERT INTO products(id,owner_type,owner_id,commercial_owner_ref,revenue_beneficiary_ref,author_refs,name,status,published_at)
	VALUES($1::uuid,'IDENTITY',$2::uuid,$3,$3,ARRAY[$3]::text[],'Recovery fixture product','PUBLISHED',now())`, product, author, "identity/"+author)
	course, err := store.AcademyCreateCourse(author, academy.Course{ProductID: product, Title: "Recovery test", Description: "Isolated recovery fixture"})
	if err != nil {
		t.Fatal(err)
	}
	mod, err := store.AcademyAddModule(author, course.ID, course.VersionID, academy.Module{Title: "Start", Ordinal: 1})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.AcademyAddLesson(author, course.ID, course.VersionID, mod.ID, academy.Lesson{Title: "Reading", Kind: academy.Reading, Ordinal: 1, Body: "Fixture"}); err != nil {
		t.Fatal(err)
	}
	if _, err = store.AcademyDeclareOriginalRights(author, course.ID, course.VersionID, "original/isolated-test"); err != nil {
		t.Fatal(err)
	}
	if _, err = store.AcademyPublish(author, course.ID, course.VersionID); err != nil {
		t.Fatal(err)
	}
	if _, err = store.AcademySetCourseOffer(author, course.ID, "PAID", 12300); err != nil {
		t.Fatal(err)
	}
	provider, config, terminal := id(), id(), "ci-entitlement-"+id()
	credential := "secret-version/" + terminal + "/1"
	owner := "identity/" + author
	exec(`INSERT INTO connector_instances(id,capability_class,provider_kind,status,config_ref) VALUES($1,'PAYMENT_PROVIDER','TBANK','ACTIVE',$2)`, provider, "secret://isolated-ci/"+terminal)
	exec(`INSERT INTO payment_provider_config_versions(id,provider_instance_id,config_version,status,priority,manifest_version,
 certification_evidence_refs,jurisdiction_codes,currencies,method_codes,rail_codes,execution_owner,credential_version_ref,effective_from)
 VALUES($1,$2,'ci-entitlement-v1','ACTIVE',1,'ci-manifest-v1',ARRAY['ci/certification'],ARRAY['RU'],ARRAY['RUB'],
 ARRAY['BANK_CARD'],ARRAY['APGIC_PAYMENT_PROVIDER'],'EXTERNAL_PROVIDER',$3,now()-interval '1 minute')`, config, provider, credential)
	exec(`INSERT INTO commerce_bank_seller_bindings(id,product_owner_ref,provider_config_id,terminal_key,credential_version_ref,
 approved_config_sha256,approval_evidence_ref,approved_by,approved_at) VALUES($1,$2,$3,$4,$5,repeat('a',64),'ci/approval',$6,now()-interval '1 minute')`, id(), owner, config, terminal, credential, author)
	exec(`INSERT INTO payment_provider_health_snapshots(id,provider_config_id,health,conversion_rate_bps,latency_p95_ms,provider_reported_fee_bps,reconciliation_pending_count,reconciliation_mismatch_count,guardrail_action,evidence_refs,observed_at) VALUES($1,$2,'HEALTHY',10000,1,0,0,0,'ALLOW_NEW_ATTEMPTS',ARRAY['ci/health'],now())`, id(), config)
	policy := AcademyBankLegalPolicy{SellerRef: owner, CommercialOwnerRef: owner, PaymentRecipientRef: owner, PlatformRole: "AGENT", FiscalResponsibilityRef: owner, RefundResponsibilityRef: owner, PayoutBeneficiaryRef: owner, LegalPolicyVersion: "ci-legal-v1", PricingPolicyVersion: "ci-price-v1", CommissionPolicyVersion: "ci-commission-v1", RoutingPolicyVersion: "ci-route-v1", ProviderConfigID: config}
	attempt, err := store.AcademyPrepareBankAttempt(buyer, course.ID, "recovery-"+id(), policy)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.AcademyEnroll(buyer, course.ID); !errors.Is(err, academy.ErrEntitlement) {
		t.Fatalf("unpaid buyer admitted: %v", err)
	}
	if n, e := store.RecoverAcademyEntitlements(ctx, 20); e != nil || n != 0 {
		t.Fatalf("unverified recovery: %d %v", n, e)
	}
	if err = store.AcademyClaimBankInit(buyer, attempt.OrderID, attempt.AttemptID); err != nil {
		t.Fatal(err)
	}
	if err = store.AcademyBindBankInit(buyer, attempt.OrderID, attempt.AttemptID, terminal, "123456"); err != nil {
		t.Fatal(err)
	}
	const secret = "isolated-test-only-password"
	fields := map[string]any{"TerminalKey": terminal, "OrderId": attempt.OrderID, "PaymentId": 123456, "Amount": attempt.AmountMinor, "Status": "CONFIRMED", "Success": true, "ErrorCode": "0"}
	token, e := payments.TBankToken(fields, secret)
	if e != nil {
		t.Fatal(e)
	}
	fields["Token"] = token
	signed, e := json.Marshal(fields)
	if e != nil {
		t.Fatal(e)
	}
	calls := 0
	bank, e := payments.NewTBankAcquiring(terminal, secret, &http.Client{Transport: waitlistBankTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.Method != "POST" || r.URL.String() != "https://securepay.tinkoff.ru/v2/GetState" {
			t.Fatalf("unexpected call %s", r.URL)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(signed)))}, nil
	})})
	if e != nil {
		t.Fatal(e)
	}
	captured, e := store.AcademyCommitBankCapture(ctx, attempt.OrderID, signed, bank)
	if e != nil || !captured.Active || !captured.Applied || calls != 1 {
		t.Fatalf("capture: %+v calls=%d err=%v", captured, calls, e)
	}
	// Historical missing projection, emulated exclusively after immutable proof.
	// Disable/enable the no-delete test trigger transactionally under its DDL
	// lock, so it is never absent outside this isolated fixture transaction.
	erase := func() {
		tx, e := store.db.BeginTx(ctx, nil)
		if e != nil {
			t.Fatal(e)
		}
		defer tx.Rollback()
		if _, e = tx.ExecContext(ctx, "ALTER TABLE store_entitlements DISABLE TRIGGER store_entitlements_no_delete"); e != nil {
			t.Fatal(e)
		}
		if _, e = tx.ExecContext(ctx, "DELETE FROM store_entitlements WHERE id=$1::uuid", captured.EntitlementID); e != nil {
			t.Fatal(e)
		}
		if _, e = tx.ExecContext(ctx, "ALTER TABLE store_entitlements ENABLE TRIGGER store_entitlements_no_delete"); e != nil {
			t.Fatal(e)
		}
		if e = tx.Commit(); e != nil {
			t.Fatal(e)
		}
	}
	erase()
	var wg sync.WaitGroup
	counts := make(chan int, 2)
	errs := make(chan error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); n, e := store.RecoverAcademyEntitlements(ctx, 20); counts <- n; errs <- e }()
	}
	wg.Wait()
	close(counts)
	close(errs)
	total := 0
	for n := range counts {
		total += n
	}
	for e := range errs {
		if e != nil {
			t.Fatal(e)
		}
	}
	if total != 1 || calls != 1 {
		t.Fatalf("concurrent recovery duplicated result: %d calls=%d", total, calls)
	}
	// Replay again on a restarted Checker; no further bank operation needed.
	restarted, e := Open(ctx, dsn)
	if e != nil {
		t.Fatal(e)
	}
	defer restarted.Close()
	if n, e := restarted.RecoverAcademyEntitlements(ctx, 20); n != 0 || e != nil {
		t.Fatalf("replayed worker: %d %v", n, e)
	}
	var existing bool
	if e = store.db.QueryRowContext(ctx, "SELECT academy_entitlement_is_active($1::uuid)", captured.EntitlementID).Scan(&existing); e != nil || !existing {
		t.Fatalf("original access missing: %v %v", existing, e)
	}
	// A fresh signed provider retry repairs the same projection, never a new ledger.
	erase()
	replay, e := store.AcademyCommitBankCapture(ctx, attempt.OrderID, signed, bank)
	if e != nil || replay.Applied || !replay.Active || replay.EntitlementID != captured.EntitlementID {
		t.Fatalf("capture replay: %+v %v", replay, e)
	}
	var effects, verifications int
	if e = store.db.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM payment_effects WHERE attempt_id=$1::uuid),(SELECT count(*) FROM store_transaction_verifications WHERE payment_attempt_id=$1::uuid)`, attempt.AttemptID).Scan(&effects, &verifications); e != nil || effects != 1 || verifications != 1 {
		t.Fatalf("duplicated evidence %d/%d %v", effects, verifications, e)
	}
	if _, e = store.AcademyEnroll(foreign, course.ID); !errors.Is(e, academy.ErrEntitlement) {
		t.Fatalf("foreign access %v", e)
	}
	enrolled, e := store.AcademyEnroll(buyer, course.ID)
	if e != nil || enrolled.EntitlementID != captured.EntitlementID {
		t.Fatalf("buyer access not restored: %+v %v", enrolled, e)
	}
	exec("UPDATE store_entitlements SET state='REVOKED',updated_at=now() WHERE id=$1::uuid", captured.EntitlementID)
	if n, e := restarted.RecoverAcademyEntitlements(ctx, 20); n != 0 || e != nil {
		t.Fatalf("revoked recovered: %d %v", n, e)
	}
	replay, e = store.AcademyCommitBankCapture(ctx, attempt.OrderID, signed, bank)
	if e != nil || replay.Active {
		t.Fatalf("revoked replay was active: %+v %v", replay, e)
	}
	var noticeCount, deliveryCount int
	if e = store.db.QueryRowContext(ctx, `SELECT
	  count(*),
	  (SELECT count(*) FROM notification_deliveries d JOIN notification_intents n ON n.id=d.intent_id WHERE n.academy_order_id=$1)
	  FROM notification_intents WHERE academy_order_id=$1`, attempt.OrderID).Scan(&noticeCount, &deliveryCount); e != nil || noticeCount != 3 || deliveryCount != 0 {
		t.Fatalf("entitlement recovery duplicated notices or forged delivery: %d/%d %v", noticeCount, deliveryCount, e)
	}
}
