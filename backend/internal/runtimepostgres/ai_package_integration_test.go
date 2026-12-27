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
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/commerce"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/connector"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/httpapi"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/persistentid"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/persona"
)

type aiPackageFixture struct {
	owner, seller, organization, direction, product, terms, policySnapshot, decision        string
	slot, hold, booking, legal, order, provider, providerConfig, health, route, attempt     string
	receipt, ledger, effect, verification, entitlement, modelProvider, modelPolicy, persona string
}

func createAIPackageFixture(t *testing.T, c *Checker, units, seconds int) aiPackageFixture {
	t.Helper()
	ctx := context.Background()
	id := func() string {
		out, err := persistentid.New()
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	f := aiPackageFixture{owner: id(), seller: id(), organization: id(), direction: id(), product: id(), terms: id(), policySnapshot: id(), decision: id(),
		slot: id(), hold: id(), booking: id(), legal: id(), order: id(), provider: id(), providerConfig: id(), health: id(), route: id(), attempt: id(), receipt: id(), ledger: id(), effect: id(), verification: id(), entitlement: id(), modelProvider: id(), modelPolicy: "package-ci-" + id(), persona: id()}
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := tx.ExecContext(ctx, q, args...); err != nil {
			t.Fatalf("fixture %s: %v", q, err)
		}
	}
	exec("INSERT INTO identities(id) VALUES($1),($2)", f.owner, f.seller)
	exec("INSERT INTO organizations(id,name,status) VALUES($1,'Synthetic AI package CI','ACTIVE')", f.organization)
	exec("INSERT INTO organization_memberships(organization_id,identity_id,status) VALUES($1,$2,'ACTIVE')", f.organization, f.seller)
	exec("INSERT INTO organization_ownerships(organization_id,identity_id,status) VALUES($1,$2,'ACTIVE')", f.organization, f.seller)
	exec("INSERT INTO organization_directions(id,organization_id,name,status,direction_type) VALUES($1,$2,'AI package CI','ACTIVE','SUBSCRIPTION')", f.direction, f.organization)
	ownerRef := "identity/" + f.seller
	exec(`INSERT INTO products(id,name,status,published_at,owner_type,owner_id,commercial_owner_ref,revenue_beneficiary_ref,author_refs,organization_direction_id)
 VALUES($1,'Synthetic AI session package','PUBLISHED',clock_timestamp(),'ORGANIZATION',$2,$3,$3,ARRAY[$3::text],$4)`, f.product, f.organization, ownerRef, f.direction)
	exec("INSERT INTO store_policy_snapshots(id,policy_version,effective_at) VALUES($1,$2,clock_timestamp()-interval '1 minute')", f.policySnapshot, "package-store-"+f.policySnapshot)
	exec(`INSERT INTO store_policy_rules(id,snapshot_id,product_type,surface,store_code,storefront,jurisdiction_code,enabled,rail_code,reason_code)
 VALUES($1,$2,'AI_SESSION_PACKAGE','IOS','CI_STORE','RU','RU',true,'STORE_BILLING','STORE_BILLING_REQUIRED')`, id(), f.policySnapshot)
	exec(`INSERT INTO noncash_ai_package_terms(id,product_id,store_policy_snapshot_id,store_code,method_code,session_units,validity_seconds)
 VALUES($1,$2,$3,'CI_STORE','APPLE_IAP',$4,$5)`, f.terms, f.product, f.policySnapshot, units, seconds)
	exec(`INSERT INTO store_commerce_decisions(id,snapshot_id,identity_id,product_ref,product_type,surface,store_code,storefront,jurisdiction_code,outcome,rail_code,reason_code,decided_at)
 VALUES($1,$2,$3,$4,'AI_SESSION_PACKAGE','IOS','CI_STORE','RU','RU','ALLOWED','STORE_BILLING','STORE_BILLING_REQUIRED',clock_timestamp())`, f.decision, f.policySnapshot, f.owner, f.product)
	exec(`INSERT INTO booking_slots(id,specialist_identity_id,tenant_scope,starts_at,ends_at,exclusive,product_id)
 VALUES($1,$2,'tenant/package-ci',now()+interval '10 hours',now()+interval '11 hours',true,$3)`, f.slot, f.seller, f.product)
	exec("SELECT * FROM apgic_acquire_slot_hold($1,$2,$3,now()+interval '10 minutes',now())", f.hold, f.slot, f.owner)
	exec("SELECT * FROM apgic_create_booking_from_hold($1,$2,clock_timestamp())", f.booking, f.hold)
	exec("UPDATE bookings SET state='CONFIRMED',updated_at=clock_timestamp() WHERE id=$1", f.booking)
	exec(`INSERT INTO legal_transaction_snapshots(id,transaction_ref,seller_or_service_provider_id,commercial_owner_id,payment_recipient_id,platform_role,fiscal_responsibility_id,refund_responsibility_id,payout_beneficiary_id,policy_version,occurred_at)
 VALUES($1,$2,$3,$3,$3,'MARKETPLACE_INTERMEDIARY',$3,$3,$3,'legal-package-ci',clock_timestamp())`, f.legal, "order/"+f.order, ownerRef)
	exec(`INSERT INTO orders(id,booking_id,offer_ref,price_source_ref,amount_minor,currency,commission_minor,pricing_policy_version,commission_policy_version,legal_snapshot_id,product_id,organization_direction_id,
 product_owner_ref,author_refs,seller_ref,commercial_owner_ref,payment_recipient_ref,platform_role,fiscal_responsibility_ref,refund_responsibility_ref,payout_beneficiary_ref,captured_at)
 VALUES($1,$2,$3,$4,10000,'RUB',1000,$5,'commission-package-ci',$6,$7,$8,$9,ARRAY[$10::text],$10,$10,$10,'MARKETPLACE_INTERMEDIARY',$10,$10,$10,clock_timestamp())`,
		f.order, f.booking, "store-commerce/decision/"+f.decision, "noncash-package/terms/"+f.terms, "noncash-package/"+f.terms, f.legal, f.product, f.direction, "organization/"+f.organization, ownerRef)
	exec("INSERT INTO connector_instances(id,capability_class,provider_kind,status,config_ref) VALUES($1,'PAYMENT_PROVIDER','CI_STORE_PACKAGE','ACTIVE',$2)", f.provider, "secret://ci/"+f.provider)
	exec(`INSERT INTO payment_provider_config_versions(id,provider_instance_id,config_version,status,priority,manifest_version,certification_evidence_refs,jurisdiction_codes,currencies,method_codes,rail_codes,execution_owner,credential_version_ref,effective_from)
 VALUES($1,$2,'package-ci','ACTIVE',1,'ci-manifest',ARRAY['ci/certification'],ARRAY['RU'],ARRAY['RUB'],ARRAY['APPLE_IAP'],ARRAY['STORE_BILLING'],'EXTERNAL_PROVIDER','secret-version/ci',clock_timestamp())`, f.providerConfig, f.provider)
	exec(`INSERT INTO payment_provider_health_snapshots(id,provider_config_id,health,conversion_rate_bps,latency_p95_ms,provider_reported_fee_bps,reconciliation_pending_count,reconciliation_mismatch_count,guardrail_action,evidence_refs,observed_at)
 VALUES($1,$2,'HEALTHY',10000,1,1,0,0,'ALLOW_NEW_ATTEMPTS',ARRAY['ci/health'],clock_timestamp())`, f.health, f.providerConfig)
	exec(`INSERT INTO payment_routing_decisions(id,order_id,policy_version,provider_config_id,jurisdiction_code,selected_method_code,selected_rail_code,candidate_evidence,health_snapshot,health_snapshot_id,decided_at)
 VALUES($1,$2,'ci-package-route',$3,'RU','APPLE_IAP','STORE_BILLING','[{"provider":"CI_STORE_PACKAGE","eligible":true}]','{"status":"HEALTHY","guardrail":"ALLOW_NEW_ATTEMPTS"}',$4,clock_timestamp())`, f.route, f.order, f.providerConfig, f.health)
	exec(`INSERT INTO payment_attempts(id,order_id,routing_decision_id,idempotency_key,amount_minor,currency,state,created_at,updated_at)
 VALUES($1,$2,$3,$4,10000,'RUB','CREATED',statement_timestamp(),statement_timestamp())`, f.attempt, f.order, f.route, "ci-package-attempt-"+f.attempt)
	exec("UPDATE payment_attempts SET state='SENT',provider_reference=$2,updated_at=clock_timestamp() WHERE id=$1", f.attempt, "ci-package/"+f.attempt)
	exec("INSERT INTO connector_instances(id,capability_class,provider_kind,status,config_ref) VALUES($1,'PERSONA_PROVIDER','CI_PACKAGE_PERSONA','ACTIVE',$2)", f.modelProvider, "secret://ci/"+f.modelProvider)
	exec(`INSERT INTO persona_model_deployments(policy_version,connector_instance_id,provider_kind,model_id,model_version,config_version,eval_suite_version,eval_evidence_ref,safety_policy_version,budget_policy_version,starts_per_identity_hour,max_concurrent_per_identity,state,approved_at,ai_package_product_id)
 VALUES($1,$2,'CI_PACKAGE_PERSONA','ci-only','ci','ci','ci','ci/not-live','ci','ci',60,5,'ACTIVE',now(),$3)`, f.modelPolicy, f.modelProvider, f.product)
	exec(`INSERT INTO persona_catalog(id,label,language,voice_profile,visual_profile,supports_video,supports_voice,supports_text,rights_evidence_ref,state)
 VALUES($1,'CI package avatar','ru','ci-voice','ci-visual',false,false,true,'ci/rights','PUBLISHED')`, f.persona)
	exec(`INSERT INTO persona_rights_reviews(persona_id,rights_holder_ref,evidence_sha256,reviewed_by,text_use,voice_use,appearance_use,valid_until)
 VALUES($1,'ci/rights-holder',repeat('c',64),'ci-reviewer',true,false,false,now()+interval '1 hour')`, f.persona)
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	return f
}
func captureAIPackageFixture(t *testing.T, c *Checker, f aiPackageFixture) {
	t.Helper()
	ctx := context.Background()
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := tx.ExecContext(ctx, q, args...); err != nil {
			t.Fatalf("synthetic capture: %v", err)
		}
	}
	evidence := "ci-captured/" + f.attempt
	exec("UPDATE payment_attempts SET state='SUCCEEDED',provider_evidence_ref=$2,updated_at=clock_timestamp() WHERE id=$1", f.attempt, evidence)
	exec("SELECT * FROM apgic_record_payment_webhook($1,$2,$3,$4,clock_timestamp())", f.receipt, f.provider, "ci-event/"+f.receipt, "sha256:synthetic-package")
	exec(`INSERT INTO ledger_entries(id,debit_account_ref,credit_account_ref,amount_minor,currency,provider_evidence_ref,economic_event_ref,correlation_id,occurred_at)
 VALUES($1,'external-store-provider/payer',$2,10000,'RUB',$3,$4,$5,clock_timestamp())`, f.ledger, "identity/"+f.seller, evidence, "payment/"+f.attempt, "ci/"+f.order)
	exec(`INSERT INTO payment_effects(id,receipt_id,attempt_id,effect_kind,provider_evidence_ref,ledger_entry_id,occurred_at)
 VALUES($1,$2,$3,'CAPTURED',$4,$5,clock_timestamp())`, f.effect, f.receipt, f.attempt, evidence, f.ledger)
	exec(`INSERT INTO store_transaction_verifications(id,identity_id,order_id,payment_attempt_id,payment_effect_id,ledger_entry_id,provider_instance_id,external_transaction_id,product_ref,entitlement_kind,policy_snapshot_id,provider_evidence_ref,verified_at)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,'ONE_TIME',$10,'ci/verified-package',clock_timestamp())`, f.verification, f.owner, f.order, f.attempt, f.effect, f.ledger, f.provider, "ci-tx/"+f.attempt, f.product, f.policySnapshot)
	exec(`INSERT INTO store_entitlements(id,identity_id,product_ref,kind,state,verification_id,activated_at,updated_at)
 VALUES($1,$2,$3,'ONE_TIME','ACTIVE',$4,statement_timestamp(),statement_timestamp())`, f.entitlement, f.owner, f.product, f.verification)
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
}
func beginPackage(t *testing.T, c *Checker, f aiPackageFixture, owner, key string) (persona.Session, error) {
	t.Helper()
	return c.BeginAvatar(context.Background(), owner, f.modelProvider, key, f.modelPolicy, persona.Start{PersonaID: f.persona, Purpose: "LISTEN", PrivacyMode: "PRIVATE_EPHEMERAL", Mode: "TEXT", Style: "CALM", Language: "ru"})
}
func expectPackage(t *testing.T, c *Checker, f aiPackageFixture, state string, used, reserved, available int64) {
	t.Helper()
	history, err := c.ReadAIPackageHistory(context.Background(), f.owner, "", 20)
	if err != nil || len(history.Items) != 1 {
		t.Fatalf("package read %+v %v", history, err)
	}
	item := history.Items[0]
	if history.IdentityID != f.owner || history.CheckoutState != commerce.AIPackageCheckoutUnavailable || item.EntitlementID != f.entitlement || item.OrderID != f.order || item.AmountMinor != 10000 || item.Currency != "RUB" || item.StoreMethod != "APPLE_IAP" || item.VerifiedAt.Before(item.CapturedAt) || item.State != state || item.ConsumedUnits != used || item.ReservedUnits != reserved || item.AvailableUnits != available {
		t.Fatalf("wrong package %+v want %s %d %d %d", item, state, used, reserved, available)
	}
}
func TestAIPackageVerifiedPurchaseReservationAndConsumption(t *testing.T) {
	url := os.Getenv("APGIC_FINANCE_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("isolated finance integration database not configured")
	}
	ctx := context.Background()
	c, err := Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	f := createAIPackageFixture(t, c, 1, 3600)
	if _, err = beginPackage(t, c, f, f.owner, "unpaid-package-1"); !errors.Is(err, persona.ErrPackageUnavailable) {
		t.Fatalf("pending payment gave access %v", err)
	}
	history, err := c.ReadAIPackageHistory(ctx, f.owner, "", 20)
	if err != nil || len(history.Items) != 0 {
		t.Fatal("unpaid purchase exposed units")
	}
	// Existing ordinary credits and course subscription fixture do not
	// classify as this package, even for an identity with prior paid rights.
	if _, err = beginPackage(t, c, f, "00000000-0000-0000-0000-00000000b003", "promo-course-not-package"); !errors.Is(err, persona.ErrPackageUnavailable) {
		t.Fatalf("unrelated purchased/promotional rights admitted %v", err)
	}
	if _, err = c.db.ExecContext(ctx, "UPDATE noncash_ai_package_terms SET session_units=99 WHERE id=$1", f.terms); err == nil {
		t.Fatal("purchased terms mutable")
	}

	captureAIPackageFixture(t, c, f)
	expectPackage(t, c, f, "ACTIVE", 0, 0, 1)
	// Exact signed session -> HTTP -> real PG capture+order+entitlement facts.
	// This exercises readback only, not a PSP purchase.
	key := []byte(strings.Repeat("x", 40))
	api := httpapi.New(httpapi.Options{Finance: c, ClientSessionKey: key})
	read := func(actor, suffix string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, "/v1/finance/ai-packages"+suffix, nil)
		if actor != "" {
			session, e := persistentid.New()
			if e != nil {
				t.Fatal(e)
			}
			payload := "v2." + base64.RawURLEncoding.EncodeToString([]byte(fmt.Sprintf("%s|%s|%d", actor, session, time.Now().Add(time.Hour).Unix())))
			mac := hmac.New(sha256.New, key)
			mac.Write([]byte(payload))
			r.AddCookie(&http.Cookie{Name: "__Host-apgic_session", Value: payload + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))})
		}
		rec := httptest.NewRecorder()
		api.ServeHTTP(rec, r)
		return rec
	}
	if rec := read("", ""); rec.Code != 401 {
		t.Fatalf("anon %d", rec.Code)
	}
	for i := 0; i < 2; i++ {
		rec := read(f.owner, "")
		var result commerce.AIPackageHistory
		if e := json.Unmarshal(rec.Body.Bytes(), &result); e != nil || rec.Code != 200 || rec.Header().Get("Cache-Control") != "no-store" || result.IdentityID != f.owner || len(result.Items) != 1 || result.Items[0].OrderID != f.order || result.Items[0].AmountMinor != 10000 {
			t.Fatalf("signed purchase %d %s %v", rec.Code, rec.Body.String(), e)
		}
	}
	if rec := read(f.seller, "?after="+f.entitlement); rec.Code != 404 || strings.Contains(rec.Body.String(), f.order) {
		t.Fatalf("foreign cursor leaked %d %s", rec.Code, rec.Body.String())
	}
	if rec := read(f.seller, ""); rec.Code != 200 || strings.Contains(rec.Body.String(), f.order) {
		t.Fatalf("foreign seller leaked %d %s", rec.Code, rec.Body.String())
	}
	var immutableOrders, effects int
	if e := c.db.QueryRowContext(ctx, "SELECT (SELECT count(*) FROM orders WHERE id=$1::uuid),(SELECT count(*) FROM payment_effects WHERE attempt_id=$2::uuid)", f.order, f.attempt).Scan(&immutableOrders, &effects); e != nil || immutableOrders != 1 || effects != 1 {
		t.Fatalf("read generated purchase: %d %d %v", immutableOrders, effects, e)
	}
	if _, err = beginPackage(t, c, f, financeTestClientID, "foreign-package-1"); !errors.Is(err, persona.ErrPackageUnavailable) {
		t.Fatalf("foreign purchase gave access %v", err)
	}
	if _, err = c.ReadAIPackageHistory(ctx, financeTestClientID, f.entitlement, 20); !errors.Is(err, commerce.ErrAIPackageHistoryCursor) {
		t.Fatal("foreign cursor accepted")
	}
	// Competing starts cannot reserve the same service unit, including across
	// two separate database transactions and goroutines.
	var wg sync.WaitGroup
	results := make(chan persona.Session, 2)
	failures := make(chan error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			s, err := beginPackage(t, c, f, f.owner, fmt.Sprintf("package-race-%d", i))
			if err != nil {
				failures <- err
			} else {
				results <- s
			}
		}(i)
	}
	wg.Wait()
	close(results)
	close(failures)
	if len(results) != 1 || len(failures) != 1 {
		t.Fatalf("reservation concurrency wins=%d failures=%d", len(results), len(failures))
	}
	reserved := <-results
	if err = <-failures; !errors.Is(err, persona.ErrPackageUnavailable) {
		t.Fatalf("wrong reservation error %v", err)
	}
	if !reserved.PackageBound {
		t.Fatal("actual session lacks purchase binding")
	}
	expectPackage(t, c, f, "ACTIVE", 0, 1, 0)
	if err = c.FailAvatar(ctx, reserved.ID, f.owner); err != nil {
		t.Fatal(err)
	}
	expectPackage(t, c, f, "ACTIVE", 0, 0, 1)
	retry, err := beginPackage(t, c, f, f.owner, "package-second-attempt")
	if err != nil {
		t.Fatal(err)
	}
	if err = c.ActivateAvatar(ctx, retry.ID, f.owner, "synthetic-provider-ref", "TEXT"); err != nil {
		t.Fatal(err)
	}
	expectPackage(t, c, f, "ACTIVE", 1, 0, 0)
	if err = c.AuthorizeAvatarTurn(ctx, retry.ID, f.owner); err != nil {
		t.Fatal(err)
	}
	// Read after reopen proves committed durable grant/spend, not process state.
	reopened, err := Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	expectPackage(t, reopened, f, "ACTIVE", 1, 0, 0)
	if err = c.ActivateAvatar(ctx, retry.ID, f.owner, "duplicate-provider-ref", "TEXT"); !errors.Is(err, persona.ErrConflict) {
		t.Fatalf("duplicate activation %v", err)
	}
	if _, err = beginPackage(t, c, f, f.owner, "package-exhausted"); !errors.Is(err, persona.ErrPackageUnavailable) {
		t.Fatalf("exhausted package %v", err)
	}
	// Revoking the purchased entitlement closes new turns immediately, not the
	// human-safety path. No new credit is invented.
	if _, err = c.db.ExecContext(ctx, "UPDATE store_entitlements SET state='REVOKED',updated_at=clock_timestamp() WHERE id=$1", f.entitlement); err != nil {
		t.Fatal(err)
	}
	if err = c.AuthorizeAvatarTurn(ctx, retry.ID, f.owner); !errors.Is(err, persona.ErrConflict) {
		t.Fatalf("revoked package continued %v", err)
	}
	expectPackage(t, c, f, "REVOKED", 1, 0, 0)
}
func TestAIPackageExpiryBeforeProviderAcceptanceDoesNotConsume(t *testing.T) {
	url := os.Getenv("APGIC_FINANCE_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("isolated finance integration database not configured")
	}
	ctx := context.Background()
	c, err := Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	f := createAIPackageFixture(t, c, 1, 2)
	captureAIPackageFixture(t, c, f)
	session, err := beginPackage(t, c, f, f.owner, "package-expiry")
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(2200 * time.Millisecond)
	if err = c.ActivateAvatar(ctx, session.ID, f.owner, "late-provider-ref", "TEXT"); !errors.Is(err, persona.ErrPackageUnavailable) {
		t.Fatalf("late activation got %v", err)
	}
	expectPackage(t, c, f, "EXPIRED", 0, 0, 0)
	var count int
	err = c.db.QueryRowContext(ctx, "SELECT count(*) FROM noncash_entitlement_entries WHERE account_ref=$1 AND event_kind='SPEND'", "store-entitlement/"+f.entitlement).Scan(&count)
	if err != nil || count != 0 {
		t.Fatalf("expiry consumed units %d %v", count, err)
	}
}

func TestAIPackageRevocationBeforeActivationAndFreePath(t *testing.T) {
	url := os.Getenv("APGIC_FINANCE_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("isolated finance integration database not configured")
	}
	ctx := context.Background()
	c, err := Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	f := createAIPackageFixture(t, c, 1, 3600)
	captureAIPackageFixture(t, c, f)
	session, err := beginPackage(t, c, f, f.owner, "pending-package-revoke")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = c.db.ExecContext(ctx, "UPDATE store_entitlements SET state='REVOKED',updated_at=clock_timestamp() WHERE id=$1", f.entitlement); err != nil {
		t.Fatal(err)
	}
	if err = c.ActivateAvatar(ctx, session.ID, f.owner, "provider-accepted-after-revoke", "TEXT"); !errors.Is(err, persona.ErrPackageUnavailable) {
		t.Fatalf("revoked pending activated %v", err)
	}
	if err = c.FailAvatar(ctx, session.ID, f.owner); err != nil {
		t.Fatal(err)
	}
	expectPackage(t, c, f, "REVOKED", 0, 0, 0)
	// A separately approved existing free/safety model is never changed into
	// a paid requirement. It uses the same canonical avatar owner.
	free := f.modelPolicy + "-free"
	if _, err = c.db.ExecContext(ctx, `INSERT INTO persona_model_deployments(policy_version,connector_instance_id,provider_kind,model_id,model_version,config_version,eval_suite_version,eval_evidence_ref,safety_policy_version,budget_policy_version,starts_per_identity_hour,max_concurrent_per_identity,state,approved_at)
 SELECT $1,connector_instance_id,provider_kind,model_id,model_version,config_version,eval_suite_version,eval_evidence_ref,safety_policy_version,budget_policy_version,starts_per_identity_hour,max_concurrent_per_identity,state,now()
 FROM persona_model_deployments WHERE policy_version=$2`, free, f.modelPolicy); err != nil {
		t.Fatal(err)
	}
	f.modelPolicy = free
	freeSession, err := beginPackage(t, c, f, f.owner, "free-safety-session")
	if err != nil || freeSession.PackageBound {
		t.Fatalf("free model was accidentally paywalled %+v %v", freeSession, err)
	}
	if err = c.ActivateAvatar(ctx, freeSession.ID, f.owner, "synthetic-free-provider", "TEXT"); err != nil {
		t.Fatal(err)
	}
	if err = c.AuthorizeAvatarTurn(ctx, freeSession.ID, f.owner); err != nil {
		t.Fatal(err)
	}
	expectPackage(t, c, f, "REVOKED", 0, 0, 0)
}

type packageRecoveryProvider struct {
	opens  int
	active bool
}

func (p *packageRecoveryProvider) Open(context.Context, connector.PersonaOpen) (connector.PersonaTransport, error) {
	p.opens++
	p.active = true
	return connector.PersonaTransport{SessionRef: "synthetic-package-recovery", Mode: "TEXT", ExpiresAt: time.Now().Add(time.Minute)}, nil
}
func (p *packageRecoveryProvider) Close(context.Context, string) error { p.active = false; return nil }
func (p *packageRecoveryProvider) Turn(context.Context, string, string) (string, error) {
	return "synthetic", nil
}
func (p *packageRecoveryProvider) Active(context.Context, string) (bool, error) { return p.active, nil }

func TestAIPackageSignedStartRecovery(t *testing.T) {
	url := os.Getenv("APGIC_FINANCE_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("isolated finance integration database not configured")
	}
	ctx := context.Background()
	c, err := Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	f := createAIPackageFixture(t, c, 3, 3600)
	captureAIPackageFixture(t, c, f)
	key := []byte(strings.Repeat("r", 40))
	provider := &packageRecoveryProvider{}
	api := httpapi.New(httpapi.Options{ClientSessionKey: key, PersonaStore: c, PersonaProvider: provider, PersonaEnabled: true, PersonaProviderInstanceID: f.modelProvider, PersonaPolicyVersion: f.modelPolicy})
	run := func(method, path, actor, expected, body string, consent bool, keys ...string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		if actor != "" {
			id, e := persistentid.New()
			if e != nil {
				t.Fatal(e)
			}
			payload := "v2." + base64.RawURLEncoding.EncodeToString([]byte(fmt.Sprintf("%s|%s|%d", actor, id, time.Now().Add(time.Hour).Unix())))
			mac := hmac.New(sha256.New, key)
			mac.Write([]byte(payload))
			r.AddCookie(&http.Cookie{Name: "__Host-apgic_session", Value: payload + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))})
		}
		r.Header.Set("Idempotency-Key", "exact-recovery-attempt")
		if len(keys) > 0 {
			r.Header.Set("Idempotency-Key", keys[0])
		}
		if consent {
			r.Header.Set("X-Persona-Package-Identity", expected)
			r.Header.Set("X-Persona-Package-Policy", f.modelPolicy)
			r.Header.Set("X-Persona-Package-Consent", "consume-one")
		}
		rec := httptest.NewRecorder()
		api.ServeHTTP(rec, r)
		return rec
	}
	body := fmt.Sprintf(`{"persona_id":"%s","session_purpose":"LISTEN","mode":"TEXT","language":"ru","style":"CALM","privacy_mode":"PRIVATE_EPHEMERAL"}`, f.persona)
	admission := run("GET", "/v1/personas", f.owner, "", "", false)
	if admission.Code != 200 || !strings.Contains(admission.Body.String(), `"available_units":3`) {
		t.Fatal(admission.Code, admission.Body.String())
	}
	for _, actor := range []string{"", financeTestClientID} {
		denied := run("POST", "/v1/avatar-sessions", actor, f.owner, body, true)
		if denied.Code != 403 {
			t.Fatalf("foreign/anonymous: %d %s", denied.Code, denied.Body.String())
		}
	}
	if r := run("POST", "/v1/avatar-sessions", f.owner, f.owner, body, false); r.Code != 403 {
		t.Fatal(r.Code, r.Body.String())
	}
	pending, err := beginPackage(t, c, f, f.owner, "pending-across-reload")
	if err != nil {
		t.Fatal(err)
	}
	samePending := run("POST", "/v1/avatar-sessions", f.owner, f.owner, body, true, "pending-across-reload")
	if samePending.Code != 409 || !strings.Contains(samePending.Body.String(), "PERSONA_START_PENDING") {
		t.Fatal(samePending.Code, samePending.Body.String())
	}
	blocked := run("POST", "/v1/avatar-sessions", f.owner, f.owner, body, true, "different-key-pending")
	if blocked.Code != 409 || !strings.Contains(blocked.Body.String(), "PERSONA_OTHER_START_PENDING") || provider.opens != 0 {
		t.Fatal(blocked.Code, blocked.Body.String(), provider.opens)
	}
	expectPackage(t, c, f, "ACTIVE", 0, 1, 2)
	if err = c.FailAvatar(ctx, pending.ID, f.owner); err != nil {
		t.Fatal(err)
	}
	expectPackage(t, c, f, "ACTIVE", 0, 0, 3)
	first := run("POST", "/v1/avatar-sessions", f.owner, f.owner, body, true)
	if first.Code != 201 {
		t.Fatal(first.Code, first.Body.String())
	}
	var original, again struct {
		Session  persona.Session `json:"session"`
		Replayed bool            `json:"replayed"`
	}
	if err = json.Unmarshal(first.Body.Bytes(), &original); err != nil {
		t.Fatal(err)
	}
	// An app restart may lose its local key. A different key cannot spend a
	// second package unit while the first accepted conversation is active.
	second := run("POST", "/v1/avatar-sessions", f.owner, f.owner, body, true, "new-key-after-reload")
	if second.Code != 409 || !strings.Contains(second.Body.String(), "PERSONA_OTHER_START_PENDING") || provider.opens != 1 {
		t.Fatal(second.Code, second.Body.String(), provider.opens)
	}
	current := run("GET", "/v1/avatar-sessions/current", f.owner, f.owner, "", true)
	if current.Code != 200 || !strings.Contains(current.Body.String(), original.Session.ID) {
		t.Fatal(current.Code, current.Body.String())
	}
	foreignRead := run("GET", "/v1/avatar-sessions/current", financeTestClientID, f.owner, "", true)
	if foreignRead.Code != 403 {
		t.Fatal(foreignRead.Code, foreignRead.Body.String())
	}
	// Deliberately discard the first acknowledgement and resend the same request.
	retry := run("POST", "/v1/avatar-sessions", f.owner, f.owner, body, true)
	if retry.Code != 200 {
		t.Fatal(retry.Code, retry.Body.String())
	}
	if err = json.Unmarshal(retry.Body.Bytes(), &again); err != nil {
		t.Fatal(err)
	}
	if original.Session.ID == "" || original.Session.ID != again.Session.ID || !again.Replayed || provider.opens != 1 {
		t.Fatalf("duplicate dispatch or different session: %+v %+v opens=%d", original, again, provider.opens)
	}
	expectPackage(t, c, f, "ACTIVE", 1, 0, 2)
	changed := run("POST", "/v1/avatar-sessions", f.owner, f.owner, strings.Replace(body, "CALM", "WARM", 1), true)
	if changed.Code != 409 || provider.opens != 1 {
		t.Fatal(changed.Code, changed.Body.String(), provider.opens)
	}
	provider.active = false
	closed := run("POST", "/v1/avatar-sessions", f.owner, f.owner, body, true)
	if closed.Code != 409 || !strings.Contains(closed.Body.String(), "PERSONA_START_CLOSED") || provider.opens != 1 {
		t.Fatal(closed.Code, closed.Body.String(), provider.opens)
	}
	expectPackage(t, c, f, "ACTIVE", 1, 0, 2)
	// Terminal previous session permits a deliberate independent new start.
	fresh := run("POST", "/v1/avatar-sessions", f.owner, f.owner, body, true, "new-after-terminal")
	if fresh.Code != 201 || provider.opens != 2 {
		t.Fatal(fresh.Code, fresh.Body.String(), provider.opens)
	}
	expectPackage(t, c, f, "ACTIVE", 2, 0, 1)
}

// The browser fixture is opt-in and uses the real signed HTTP owner and a
// synthetic connector, never a provider token or a production database.
func TestAIPackageSignedBrowserRecovery(t *testing.T) {
	dsn := os.Getenv("APGIC_FINANCE_TEST_DATABASE_URL")
	if dsn == "" || os.Getenv("APGIC_RUN_PERSONA_RECOVERY_BROWSER") != "1" {
		t.Skip("isolated signed browser fixture required")
	}
	ctx := context.Background()
	c, err := Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	f := createAIPackageFixture(t, c, 3, 3600)
	captureAIPackageFixture(t, c, f)
	key := []byte(strings.Repeat("b", 40))
	provider := &packageRecoveryProvider{}
	api := httpapi.New(httpapi.Options{ClientSessionKey: key, PersonaStore: c, PersonaProvider: provider, PersonaEnabled: true, PersonaProviderInstanceID: f.modelProvider, PersonaPolicyVersion: f.modelPolicy})
	server := httptest.NewServer(api)
	defer server.Close()
	cookie := func(actor string) string {
		id, e := persistentid.New()
		if e != nil {
			t.Fatal(e)
		}
		payload := "v2." + base64.RawURLEncoding.EncodeToString([]byte(fmt.Sprintf("%s|%s|%d", actor, id, time.Now().Add(time.Hour).Unix())))
		mac := hmac.New(sha256.New, key)
		mac.Write([]byte(payload))
		return "__Host-apgic_session=" + payload + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	}
	fixture, err := json.Marshal(map[string]string{"identity": f.owner, "owner_cookie": cookie(f.owner), "foreign_cookie": cookie(financeTestClientID)})
	if err != nil {
		t.Fatal(err)
	}
	harness, err := filepath.Abs("../../../apps/web/e2e/persona-package-recovery-real.mjs")
	if err != nil {
		t.Fatal(err)
	}
	deadline, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(deadline, "node", harness)
	cmd.Env = append(os.Environ(), "APGIC_PERSONA_RECOVERY_TEST_ORIGIN="+server.URL, "APGIC_PERSONA_RECOVERY_TEST_FIXTURE="+string(fixture))
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("real package browser journey: %v %s", err, output)
	}
	t.Logf("%s", output)
	if provider.opens != 2 {
		t.Fatalf("expected exactly two deliberate starts; opens=%d", provider.opens)
	}
	expectPackage(t, c, f, "ACTIVE", 2, 0, 1)
}
