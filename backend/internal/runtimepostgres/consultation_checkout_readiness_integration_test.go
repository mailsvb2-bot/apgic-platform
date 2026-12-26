package runtimepostgres

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	execCommand "os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/commerce"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/demand"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/httpapi"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/persistentid"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/specialist"
)

// Only local protected file + CA test material. Same production code paths,
// real PostgreSQL and signed owner/admin API; no acquiring call or credentials.
type readinessJourneyStore struct {
	*Checker
	deps consultationCheckoutDeps
}

func (s *readinessJourneyStore) ReadConsultationCheckoutReadiness(ctx context.Context, actor, after string, limit int) (specialist.ConsultationCheckoutReadiness, error) {
	return s.readConsultationCheckoutReadiness(ctx, actor, after, limit, s.deps)
}
func (s *readinessJourneyStore) ReadAdminConsultationCheckoutReadiness(ctx context.Context, actor, after string, limit int) (specialist.ConsultationCheckoutReadiness, error) {
	return s.readAdminConsultationCheckoutReadiness(ctx, actor, after, limit, s.deps)
}

func TestSignedConsultationCheckoutReadinessPostgres(t *testing.T) {
	dsn := os.Getenv("APGIC_CONSULTATION_READINESS_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("requires isolated migrated database")
	}
	t.Setenv("APGIC_TBANK_CONSULTATION_CHECKOUT_ENABLED", "false")
	t.Setenv("APGIC_ACADEMY_TBANK_WEBHOOK_ENABLED", "false")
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
	type fixture struct{ actor, org, direction, product, offer, beneficiary, commercial string }
	makeOffer := func(name string) fixture {
		actor := id()
		if _, e := store.UpsertProfile(actor, name, "PSYCHOLOGIST"); e != nil {
			t.Fatal(e)
		}
		if _, e := store.DeclareCapability(actor, "anxiety"); e != nil {
			t.Fatal(e)
		}
		profile, e := store.SubmitEvidence(actor, "anxiety", "DIPLOMA", "ci-reviewed-"+id())
		if e != nil || len(profile.Evidence) == 0 {
			t.Fatalf("evidence %+v %v", profile, e)
		}
		if e = store.ReviewEvidence(profile.Evidence[0].ID, true, "reviewer:ci"); e != nil {
			t.Fatal(e)
		}
		if e = store.ReviewProfile(actor, true, "reviewer:ci"); e != nil {
			t.Fatal(e)
		}
		if _, e = store.SavePublicDetails(ctx, actor, specialist.PublicDetails{Languages: []string{"ru"}}); e != nil {
			t.Fatal(e)
		}
		if e = store.ReviewProfile(actor, true, "reviewer:ci"); e != nil {
			t.Fatal(e)
		}
		pub, e := store.Publish(actor, "anxiety")
		if e != nil || !pub.Allowed {
			t.Fatalf("publish %+v %v", pub, e)
		}
		org, e := store.CreateOrganization(actor, name+" organization")
		if e != nil {
			t.Fatal(e)
		}
		org, e = store.CreateOrganizationDirection(actor, org.ID, "Consultation", "CONSULTATION")
		if e != nil {
			t.Fatal(e)
		}
		f := fixture{actor: actor, org: org.ID, direction: org.Directions[0].ID, beneficiary: "identity/" + actor, commercial: "organization/" + org.ID}
		product, e := store.CreateOrganizationProduct(actor, org.ID, commerce.OrganizationProductDraft{Name: "Consultation for " + name, DirectionID: f.direction, CommercialOwnerRef: f.commercial, AuthorRefs: []string{f.beneficiary}, RevenueBeneficiaryRef: f.beneficiary})
		if e != nil {
			t.Fatal(e)
		}
		if _, e = store.PublishOrganizationProduct(actor, org.ID, product.ID, time.Now().UTC()); e != nil {
			t.Fatal(e)
		}
		offer, e := store.CreateBookableOffer(actor, product.ID, "anxiety", 190000)
		if e != nil {
			t.Fatal(e)
		}
		f.product = product.ID
		f.offer = offer.ID
		return f
	}
	seller, foreign := makeOffer("Readiness primary"), makeOffer("Readiness foreign")
	admin := id()
	exec(`INSERT INTO identities(id) VALUES($1::uuid)`, admin)
	if err = store.SetPlatformAdminGrant(ctx, admin, "ci-operator", "synthetic readiness", false); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if e := store.SetPlatformAdminGrant(ctx, admin, "ci-operator", "synthetic readiness cleanup", true); e != nil {
			t.Errorf("revoke isolated admin: %v", e)
		}
	}()
	secretDir := t.TempDir()
	provider, config, terminal := id(), id(), "synthetic-terminal-"+id()
	credential := "secret-version/" + terminal + "/1"
	secretPath := filepath.Join(secretDir, config+".json")
	certServer := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("readiness must never call synthetic provider") }))
	defer certServer.Close()
	ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certServer.Certificate().Raw})
	deps := consultationCheckoutDeps{checkoutEnabled: true, webhookEnabled: true, loadSeller: func(configID, key, digest string) (academyBankSellerSecret, error) {
		return academyLoadApprovedBankSellerSecretAtPath(filepath.Join(secretDir, configID+".json"), key, digest)
	}, loadCA: func() ([]byte, error) { return ca, nil }}
	wrapper := &readinessJourneyStore{Checker: store, deps: deps}
	key := []byte(strings.Repeat("r", 48))
	service, err := demand.NewLiveServiceWithStoresAndSpecialists(nil, store, store, store)
	if err != nil {
		t.Fatal(err)
	}
	api := httpapi.New(httpapi.Options{Specialists: wrapper, ClientPersonal: store, Organizations: store, Demand: service, ClientSessionKey: key})
	cookie := func(actor string) *http.Cookie {
		payload := base64.RawURLEncoding.EncodeToString([]byte(actor + "|" + id() + "|" + strconv.FormatInt(time.Now().Add(time.Hour).Unix(), 10)))
		data := "v2." + payload
		mac := hmac.New(sha256.New, key)
		_, _ = mac.Write([]byte(data))
		return &http.Cookie{Name: "__Host-apgic_session", Value: data + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))}
	}
	request := func(actor, path string, want int) specialist.ConsultationCheckoutReadiness {
		t.Helper()
		r := httptest.NewRequest(http.MethodGet, "https://localhost"+path, nil)
		if actor != "" {
			r.AddCookie(cookie(actor))
		}
		w := httptest.NewRecorder()
		api.ServeHTTP(w, r)
		if w.Code != want || !strings.Contains(w.Header().Get("Cache-Control"), "no-store") {
			t.Fatalf("readiness HTTP %d want %d %s", w.Code, want, w.Body.String())
		}
		var result specialist.ConsultationCheckoutReadiness
		if want == 200 {
			if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
				t.Fatal(err)
			}
			if result.IdentityID != actor {
				t.Fatal("wrong owner")
			}
			for _, forbidden := range []string{terminal, credential, "synthetic-private-password", "synthetic@example.invalid", config, provider, "approved_config_sha256", "terminal_key", "provider_config_id"} {
				if strings.Contains(w.Body.String(), forbidden) {
					t.Fatalf("secret leaked: %s", forbidden)
				}
			}
		}
		return result
	}
	path := "/v1/specialist/offers/readiness"
	adminPath := "/v1/admin/consultation-checkout-readiness"
	current := func() specialist.ConsultationCheckoutReadinessItem {
		p := request(seller.actor, path, 200)
		if len(p.Items) != 1 || p.Items[0].OfferID != seller.offer {
			t.Fatalf("seller scope %+v", p)
		}
		return p.Items[0]
	}
	want := func(binding, route, configuration, state string) {
		t.Helper()
		i := current()
		if i.PublicationState != "ELIGIBLE" || i.BindingState != binding || i.RouteState != route || i.ConfigurationState != configuration || i.CheckoutState != state || i.PayoutState != "NOT_CONFIRMED" {
			t.Fatalf("wrong readiness %+v want %s/%s/%s/%s", i, binding, route, configuration, state)
		}
	}
	want("MISSING", "NOT_CHECKED", "NOT_CHECKED", "BLOCKED")
	request("", path, 401)
	request(foreign.actor, adminPath, 403)
	request(foreign.actor, path+"?after="+seller.offer, 403)
	request(seller.actor, path+"?identity_id="+foreign.actor, 400)
	other := request(foreign.actor, path, 200)
	if len(other.Items) != 1 || other.Items[0].OfferID != foreign.offer || other.Items[0].BindingState != "MISSING" {
		t.Fatalf("cross-org %+v", other)
	}
	exec(`INSERT INTO connector_instances(id,capability_class,provider_kind,status,config_ref) VALUES($1,'PAYMENT_PROVIDER','TBANK','ACTIVE',$2)`, provider, "synthetic/"+id())
	exec(`INSERT INTO payment_provider_config_versions(id,provider_instance_id,config_version,status,priority,manifest_version,certification_evidence_refs,jurisdiction_codes,currencies,method_codes,rail_codes,execution_owner,credential_version_ref,effective_from)
 VALUES($1,$2,'test-readiness','ACTIVE',1,'ci-manifest',ARRAY['synthetic/evidence'],ARRAY['RU'],ARRAY['RUB'],ARRAY['BANK_CARD'],ARRAY['APGIC_PAYMENT_PROVIDER'],'EXTERNAL_PROVIDER',$3,now()-interval '1 minute')`, config, provider, credential)
	material := academyBankSellerSecret{TerminalKey: terminal, Password: "synthetic-private-password", SellerRef: seller.beneficiary, CommercialOwnerRef: seller.commercial, PaymentRecipientRef: seller.beneficiary, PlatformRole: "MARKETPLACE_INTERMEDIARY", FiscalResponsibilityRef: seller.beneficiary, RefundResponsibilityRef: seller.beneficiary, PayoutBeneficiaryRef: seller.beneficiary, LegalPolicyVersion: "ci-legal", PricingPolicyVersion: "ci-price", CommissionPolicyVersion: "ci-commission", RoutingPolicyVersion: "ci-route", CommissionMinor: 1000, FiscalTaxation: "osn", ReceiptTax: "none", ReceiptPaymentObject: "service", ReceiptEmail: "synthetic@example.invalid", Description: "Synthetic consultation readiness"}
	var bindingID string
	bind := func(m academyBankSellerSecret) []byte {
		if bindingID != "" {
			exec(`UPDATE commerce_bank_seller_bindings SET revoked_at=clock_timestamp() WHERE id=$1::uuid`, bindingID)
		}
		raw, e := json.Marshal(m)
		if e != nil {
			t.Fatal(e)
		}
		if e = os.WriteFile(secretPath, raw, 0600); e != nil {
			t.Fatal(e)
		}
		hash := sha256.Sum256(raw)
		bindingID = id()
		exec(`INSERT INTO commerce_bank_seller_bindings(id,product_owner_ref,provider_config_id,terminal_key,credential_version_ref,approved_config_sha256,approval_evidence_ref,approved_by,approved_at) VALUES($1,$2,$3,$4,$5,$6,'ci/approved',$7,clock_timestamp())`, bindingID, seller.commercial, config, terminal, credential, hex.EncodeToString(hash[:]), seller.actor)
		return raw
	}
	original := bind(material)
	want("APPROVED", "HEALTH_MISSING", "VERIFIED_LOCAL", "BLOCKED")
	addHealth := func(state, action string, at time.Time) {
		exec(`INSERT INTO payment_provider_health_snapshots(id,provider_config_id,health,conversion_rate_bps,latency_p95_ms,provider_reported_fee_bps,reconciliation_pending_count,reconciliation_mismatch_count,guardrail_action,evidence_refs,observed_at) VALUES($1,$2,$3,10000,1,0,0,0,$4,ARRAY['synthetic/provider-health'],$5)`, id(), config, state, action, at)
	}
	addHealth("HEALTHY", "ALLOW_NEW_ATTEMPTS", time.Now().UTC().Add(-20*time.Minute))
	want("APPROVED", "HEALTH_STALE", "VERIFIED_LOCAL", "BLOCKED")
	addHealth("DEGRADED", "BLOCK_NEW_ATTEMPTS", time.Now().UTC().Add(-time.Second))
	want("APPROVED", "HEALTH_BLOCKED", "VERIFIED_LOCAL", "BLOCKED")
	addHealth("HEALTHY", "ALLOW_NEW_ATTEMPTS", time.Now().UTC())
	want("APPROVED", "READY", "VERIFIED_LOCAL", "CONFIGURATION_READY")
	if err = os.WriteFile(secretPath, []byte("tampered"), 0600); err != nil {
		t.Fatal(err)
	}
	want("APPROVED", "READY", "APPROVED_CONFIG_UNAVAILABLE", "BLOCKED")
	if err = os.WriteFile(secretPath, original, 0600); err != nil {
		t.Fatal(err)
	}
	wrapper.deps.loadCA = func() ([]byte, error) { return []byte("not a certificate"), nil }
	want("APPROVED", "READY", "LOCAL_TRUST_UNAVAILABLE", "BLOCKED")
	wrapper.deps = deps
	bad := material
	bad.PayoutBeneficiaryRef = foreign.beneficiary
	bind(bad)
	want("APPROVED", "READY", "POLICY_MISMATCH", "BLOCKED")
	bad = material
	bad.ReceiptTax = "invalid"
	bind(bad)
	want("APPROVED", "READY", "RECEIPT_INVALID", "BLOCKED")
	// Exact buyer hold source shares preflight, still no purchase or bank call.
	slot, e := store.AddBookableSlot(seller.actor, seller.offer, time.Now().UTC().Add(24*time.Hour), time.Now().UTC().Add(24*time.Hour+50*time.Minute))
	if e != nil {
		t.Fatal(e)
	}
	buyerW := httptest.NewRecorder()
	api.ServeHTTP(buyerW, httptest.NewRequest(http.MethodPost, "/v1/help-intents", strings.NewReader(`{"free_text":"мне тревожно"}`)))
	var buyerIntent demand.Intent
	if buyerW.Code != 201 || json.Unmarshal(buyerW.Body.Bytes(), &buyerIntent) != nil {
		t.Fatalf("client %+v %s", buyerIntent, buyerW.Body.String())
	}
	if _, e = service.ConfirmIntent(buyerIntent.ID, []string{"anxiety"}, nil, nil); e != nil {
		t.Fatal(e)
	}
	hold, e := service.AcquireHold(buyerIntent.ID, slot.ID, buyerIntent.ClientIdentityID)
	if e != nil {
		t.Fatal(e)
	}
	if _, _, e = store.liveCheckoutSourceWithDeps(ctx, hold.ID, buyerIntent.ClientIdentityID, deps); !errors.Is(e, demand.ErrLivePaymentUnavailable) {
		t.Fatalf("invalid receipt reached checkout preparation %v", e)
	}
	bind(material)
	want("APPROVED", "READY", "VERIFIED_LOCAL", "CONFIGURATION_READY")
	if basis, _, e := store.liveCheckoutSourceWithDeps(ctx, hold.ID, buyerIntent.ClientIdentityID, deps); e != nil || basis.bank == nil || len(basis.receipt) == 0 {
		t.Fatalf("canonical local plan %v", e)
	}
	if _, e := store.LiveCheckoutOptions(ctx, hold.ID, buyerIntent.ClientIdentityID); !errors.Is(e, demand.ErrLivePaymentUnavailable) {
		t.Fatalf("default-off options %v", e)
	}
	if _, e := store.StartLiveCheckout(ctx, hold.ID, buyerIntent.ClientIdentityID, "BANK_CARD", 190000, "RUB"); !errors.Is(e, demand.ErrLivePaymentUnavailable) {
		t.Fatalf("default-off checkout %v", e)
	}
	var orders, attempts int
	if e := store.db.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM orders WHERE product_id=$1::uuid),(SELECT count(*) FROM payment_attempts pa JOIN orders o ON o.id=pa.order_id WHERE o.product_id=$1::uuid)`, seller.product).Scan(&orders, &attempts); e != nil || orders != 0 || attempts != 0 {
		t.Fatalf("readiness created financial rows %d %d %v", orders, attempts, e)
	}
	adminView := request(admin, adminPath, 200)
	found := false
	for _, i := range adminView.Items {
		if i.OfferID == seller.offer {
			found = true
			if i != current() {
				t.Fatalf("admin and owner readiness differ %+v %+v", i, current())
			}
		}
	}
	if !found {
		t.Fatal("admin offer absent")
	}
	wrapper.deps.checkoutEnabled = false
	want("APPROVED", "READY", "VERIFIED_LOCAL", "BLOCKED")
	wrapper.deps = deps
	// Optional signed Web and native tests against this actual isolated API.
	if os.Getenv("APGIC_RUN_CONSULTATION_READINESS_BROWSER") == "1" {
		server := httptest.NewServer(api)
		defer server.Close()
		signedCookie := func(actor string) string { c := cookie(actor); return c.Name + "=" + c.Value }
		payload, _ := json.Marshal([]map[string]string{{"identity": seller.actor, "cookie": signedCookie(seller.actor), "kind": "ready", "offer": seller.offer}, {"identity": foreign.actor, "cookie": signedCookie(foreign.actor), "kind": "missing", "offer": foreign.offer}, {"identity": admin, "cookie": signedCookie(admin), "kind": "admin", "offer": seller.offer}})
		harness, e := filepath.Abs("../../../apps/web/e2e/consultation-checkout-readiness-real.mjs")
		if e != nil {
			t.Fatal(e)
		}
		runCtx, stop := context.WithTimeout(ctx, 2*time.Minute)
		defer stop()
		cmd := execCommand.CommandContext(runCtx, "node", harness)
		cmd.Env = append(os.Environ(), "APGIC_CHECKOUT_READINESS_ORIGIN="+server.URL, "APGIC_CHECKOUT_READINESS_ACTORS="+string(payload))
		output, e := cmd.CombinedOutput()
		if e != nil {
			t.Fatalf("real signed seller journey %v %s", e, output)
		}
		t.Logf("%s", output)
	}
	// Genuine revocation and product-scope loss suppress seller diagnostics.
	exec(`UPDATE commerce_bank_seller_bindings SET revoked_at=clock_timestamp() WHERE id=$1::uuid`, bindingID)
	want("REVOKED", "NOT_CHECKED", "NOT_CHECKED", "BLOCKED")
	if _, e = store.ArchiveOrganizationDirection(seller.actor, seller.org, seller.direction); e != nil {
		t.Fatal(e)
	}
	after := current()
	if after.PublicationState == "ELIGIBLE" || after.BindingState != "NOT_CHECKED" || after.RouteState != "NOT_CHECKED" || after.ConfigurationState != "NOT_CHECKED" {
		t.Fatalf("archived owner readiness %+v", after)
	}
	exec(`INSERT INTO platform_account_restrictions(identity_id,restricted_by) VALUES($1::uuid,$2::uuid)`, seller.actor, admin)
	request(seller.actor, path, 403)
}
