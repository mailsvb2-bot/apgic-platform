package runtimepostgres

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/commerce"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/httpapi"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/persistentid"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/specialist"
)

// Real signed HTTPS, isolated migrated PostgreSQL and actual existing product,
// organization, specialist qualification/offer owners. No package is sold;
// preparation must never mint an order, booking or payment/entitlement effect.
func TestConsultationPackagePreparationSignedPostgres(t *testing.T) {
	dsn := os.Getenv("APGIC_CONSULTATION_PACKAGE_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("isolated consultation package database required")
	}
	ctx := context.Background()
	c, err := Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	id := func() string {
		v, e := persistentid.New()
		if e != nil {
			t.Fatal(e)
		}
		return v
	}
	seller, buyer, foreign := id(), id(), id()
	if _, err = c.UpsertProfile(seller, "Synthetic qualified package specialist", "PSYCHOLOGIST"); err != nil {
		t.Fatal(err)
	}
	if _, err = c.DeclareCapability(seller, "anxiety"); err != nil {
		t.Fatal(err)
	}
	profile, err := c.SubmitEvidence(seller, "anxiety", "DIPLOMA", "synthetic/package-qualification")
	if err != nil || len(profile.Evidence) == 0 {
		t.Fatalf("evidence %v", err)
	}
	if err = c.ReviewEvidence(profile.Evidence[0].ID, true, "reviewer:package-ci"); err != nil {
		t.Fatal(err)
	}
	if err = c.ReviewProfile(seller, true, "reviewer:package-ci"); err != nil {
		t.Fatal(err)
	}
	if _, err = c.SavePublicDetails(ctx, seller, specialist.PublicDetails{Languages: []string{"ru"}}); err != nil {
		t.Fatal(err)
	}
	if err = c.ReviewProfile(seller, true, "reviewer:package-ci"); err != nil {
		t.Fatal(err)
	}
	pub, err := c.Publish(seller, "anxiety")
	if err != nil || !pub.Allowed {
		t.Fatalf("publication %+v %v", pub, err)
	}
	org, err := c.CreateOrganization(seller, "Synthetic package organization")
	if err != nil {
		t.Fatal(err)
	}
	org, err = c.CreateOrganizationDirection(seller, org.ID, "Consultations", "CONSULTATION")
	if err != nil || len(org.Directions) == 0 {
		t.Fatalf("direction %v", err)
	}
	draft := func(name string) commerce.ProductSnapshot {
		v, e := c.CreateOrganizationProduct(seller, org.ID, commerce.OrganizationProductDraft{Name: name, DirectionID: org.Directions[0].ID, CommercialOwnerRef: "organization/" + org.ID, AuthorRefs: []string{"identity/" + seller}, RevenueBeneficiaryRef: "identity/" + seller})
		if e != nil {
			t.Fatal(e)
		}
		v, e = c.PublishOrganizationProduct(seller, org.ID, v.ID, time.Now().UTC())
		if e != nil {
			t.Fatal(e)
		}
		return v
	}
	service, product := draft("Individual consultation"), draft("Five consultation package")
	offer, err := c.CreateBookableOffer(seller, service.ID, "anxiety", 190000)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = c.db.ExecContext(ctx, `INSERT INTO identities(id) VALUES($1::uuid),($2::uuid)`, buyer, foreign); err != nil {
		t.Fatal(err)
	}
	count := func() string {
		var v string
		e := c.db.QueryRowContext(ctx, `SELECT concat_ws(':',(SELECT count(*) FROM orders),(SELECT count(*) FROM bookings),(SELECT count(*) FROM booking_holds),(SELECT count(*) FROM payment_attempts),(SELECT count(*) FROM ledger_entries),(SELECT count(*) FROM store_entitlements),(SELECT count(*) FROM noncash_entitlement_entries))`).Scan(&v)
		if e != nil {
			t.Fatal(e)
		}
		return v
	}
	before := count()
	key := []byte(strings.Repeat("q", 32))
	api := httpapi.New(httpapi.Options{Products: c, ClientPersonal: c, ClientSessionKey: key})
	server := httptest.NewTLSServer(api)
	defer server.Close()
	cookie := func(actor string) *http.Cookie {
		payload := "v2." + base64.RawURLEncoding.EncodeToString([]byte(fmt.Sprintf("%s|%s|%d", actor, id(), time.Now().Add(time.Hour).Unix())))
		mac := hmac.New(sha256.New, key)
		mac.Write([]byte(payload))
		return &http.Cookie{Name: "__Host-apgic_session", Value: payload + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))}
	}
	send := func(actor, method, path, idem, body string) (int, []byte, error) {
		req, e := http.NewRequestWithContext(ctx, method, server.URL+path, strings.NewReader(body))
		if e != nil {
			return 0, nil, e
		}
		if actor != "" {
			req.AddCookie(cookie(actor))
		}
		if method != "GET" {
			req.Header.Set("X-APGIC-Request", "consultation-package-v1")
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Idempotency-Key", idem)
		}
		res, e := server.Client().Do(req)
		if e != nil {
			return 0, nil, e
		}
		defer res.Body.Close()
		raw, e := io.ReadAll(res.Body)
		return res.StatusCode, raw, e
	}
	call := func(actor, method, path, idem, body string, status int, out any) {
		t.Helper()
		code, raw, e := send(actor, method, path, idem, body)
		if e != nil || code != status {
			t.Fatalf("%s %s got %d expected %d %s %v", method, path, code, status, raw, e)
		}
		if out != nil {
			if e = json.Unmarshal(raw, out); e != nil {
				t.Fatal(e)
			}
		}
	}
	orgPath := "/v1/organizations/" + org.ID + "/products/" + product.ID + "/consultation-package-terms"
	clientPath := "/v1/client/personal/consultation-packages"
	prepPath := clientPath + "/" + product.ID + "/preparation"
	var config commerce.ConsultationPackageConfiguration
	call("", "GET", orgPath, "", "", 401, nil)
	call(foreign, "GET", orgPath, "", "", 403, nil)
	call(seller, "GET", orgPath, "", "", 200, &config)
	if config.IdentityID != seller || config.Terms != nil || len(config.EligibleOffers) != 1 || config.EligibleOffers[0].ID != offer.ID || config.CheckoutState != commerce.ConsultationPackageCheckoutBlocked {
		t.Fatalf("configuration %+v", config)
	}
	input := func(rev, amount int) string {
		return fmt.Sprintf(`{"specialist_offer_id":%q,"expected_revision":%d,"session_units":5,"validity_days":90,"amount_minor":%d,"currency":"RUB"}`, offer.ID, rev, amount)
	}
	plannedInput := strings.TrimSuffix(input(0, 825000), "}") + `,"planned_unit_amounts_minor":[150000,160000,170000,170000,175000]}`
	badPlan := strings.Replace(plannedInput, "175000", "175001", 1)
	call(seller, "POST", orgPath, "invalid-plan-key", badPlan, 400, nil)
	var terms commerce.ConsultationPackageTerms
	call(seller, "POST", orgPath, "terms-key-first", plannedInput, 201, &terms)
	if terms.Revision != 1 || terms.AmountMinor != 825000 || terms.SessionUnits != 5 || !terms.Eligible || len(terms.PlannedUnitAmountsMinor) != 5 || terms.PlannedUnitAmountsMinor[4] != 175000 {
		t.Fatalf("terms %+v", terms)
	}
	// Every independent classification owner rejects the already prepared
	// package product before it can create an ordinary checkout or slot.
	for _, table := range []string{"specialist_bookable_offers", "academy_courses", "live_events", "noncash_ai_package_terms"} {
		if _, e := c.db.ExecContext(ctx, "INSERT INTO "+table+"(product_id) VALUES($1::uuid)", product.ID); e == nil || !strings.Contains(e.Error(), "consultation package product cannot be classified") {
			t.Fatalf("cross-classification %s bypass: %v", table, e)
		}
	}
	// Direct SQL cannot manufacture a different allocation plan for the
	// same package total. Existing legitimate revision remains immutable.
	if _, e := c.db.ExecContext(ctx, `INSERT INTO consultation_package_terms(id,product_id,specialist_offer_id,revision,session_units,validity_days,amount_minor,currency,configured_by,idempotency_key,planned_unit_amounts_minor)
	 VALUES(gen_random_uuid(),$1::uuid,$2::uuid,2,5,90,825000,'RUB',$3::uuid,'invalid-direct-plan','[1,1,1,1,1]'::jsonb)`, product.ID, offer.ID, seller); e == nil || !strings.Contains(e.Error(), "consultation_package_plan_exact") {
		t.Fatalf("invalid direct planning allocation accepted: %v", e)
	}
	var replay commerce.ConsultationPackageTerms
	call(seller, "POST", orgPath, "terms-key-first", plannedInput, 201, &replay)
	if replay.ID != terms.ID {
		t.Fatal("term replay minted revision")
	}
	call(seller, "POST", orgPath, "terms-key-first", input(0, 825001), 409, nil)
	call(seller, "POST", orgPath, "terms-key-first", strings.Replace(strings.Replace(plannedInput, "150000", "149999", 1), "175000", "175001", 1), 409, nil)
	call(foreign, "POST", orgPath, "foreign-terms-key", input(1, 830000), 403, nil)
	if _, err = c.db.ExecContext(ctx, `UPDATE consultation_package_terms SET amount_minor=1 WHERE id=$1::uuid`, terms.ID); err == nil {
		t.Fatal("immutable configured price changed")
	}
	if _, err = c.db.ExecContext(ctx, `INSERT INTO orders(id,product_id) VALUES(gen_random_uuid(),$1::uuid)`, product.ID); err == nil || !strings.Contains(err.Error(), "consultation package checkout blocked") {
		t.Fatalf("ordinary order bypass did not reach hard guard: %v", err)
	}
	var view commerce.ConsultationPackageView
	call(buyer, "GET", clientPath, "", "", 200, &view)
	if len(view.Offers) != 1 || view.Offers[0].ID != terms.ID || len(view.Offers[0].PlannedUnitAmountsMinor) != 5 || len(view.Preparations) != 0 || view.IdentityID != buyer || view.CheckoutState != commerce.ConsultationPackageCheckoutBlocked {
		t.Fatalf("buyer view %+v", view)
	}
	body := fmt.Sprintf(`{"terms_id":%q}`, terms.ID)
	call(seller, "POST", prepPath, "self-prep-key", body, 409, nil)
	var wg sync.WaitGroup
	results := make(chan commerce.ConsultationPackagePreparation, 6)
	failures := make(chan string, 6)
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			status, raw, e := send(buyer, "POST", prepPath, "prepare-same-key", body)
			var p commerce.ConsultationPackagePreparation
			if e != nil || status != 201 || json.Unmarshal(raw, &p) != nil {
				failures <- fmt.Sprintf("%d %s %v", status, raw, e)
				return
			}
			results <- p
		}()
	}
	wg.Wait()
	close(results)
	close(failures)
	for f := range failures {
		t.Fatal(f)
	}
	var prep commerce.ConsultationPackagePreparation
	for p := range results {
		if prep.ID != "" && prep.ID != p.ID {
			t.Fatal("parallel same-key created duplicate preparations")
		}
		prep = p
	}
	if prep.ID == "" || prep.OrderCreated || prep.ServiceAccess || prep.State != "PREPARED" || prep.Terms.AmountMinor != 825000 || len(prep.Terms.PlannedUnitAmountsMinor) != 5 || prep.Terms.PlannedUnitAmountsMinor[4] != 175000 || prep.CheckoutState != commerce.ConsultationPackageCheckoutBlocked {
		t.Fatalf("prep %+v", prep)
	}
	call(buyer, "POST", prepPath, "prepare-second-key", body, 409, nil)
	call(foreign, "GET", clientPath, "", "", 200, &view)
	if len(view.Preparations) != 0 || view.IdentityID != foreign {
		t.Fatal("foreign preparation leaked")
	}
	call(foreign, "DELETE", clientPath+"/preparations/"+prep.ID, "", "", 404, nil)
	if _, err = c.db.ExecContext(ctx, `UPDATE consultation_package_preparations SET expires_at=clock_timestamp()+interval '1 hour' WHERE id=$1::uuid`, prep.ID); err == nil {
		t.Fatal("preparation lease changed")
	}
	var next commerce.ConsultationPackageTerms
	call(seller, "POST", orgPath, "terms-key-second", input(1, 900000), 201, &next)
	if next.PlannedUnitAmountsMinor != nil {
		t.Fatal("old plan silently copied into new terms")
	}
	view = commerce.ConsultationPackageView{}
	call(buyer, "GET", clientPath, "", "", 200, &view)
	if len(view.Preparations) != 1 || view.Preparations[0].Terms.AmountMinor != 825000 || len(view.Preparations[0].Terms.PlannedUnitAmountsMinor) != 5 || view.Preparations[0].Terms.PlannedUnitAmountsMinor[4] != 175000 || view.Preparations[0].State != "STALE_TERMS" || view.Offers[0].AmountMinor != 900000 {
		t.Fatalf("immutable original quote %+v", view)
	}
	var cancelled commerce.ConsultationPackagePreparation
	call(buyer, "DELETE", clientPath+"/preparations/"+prep.ID, "", "", 200, &cancelled)
	if cancelled.State != "CANCELLED" {
		t.Fatal("cancelled quote not read back")
	}
	call(buyer, "POST", prepPath, "prepare-same-key", body, 201, &cancelled)
	if cancelled.ID != prep.ID || cancelled.State != "CANCELLED" {
		t.Fatal("cancelled replay reactivated")
	}
	call(buyer, "POST", prepPath, "stale-terms-key", body, 409, nil)
	call(buyer, "POST", prepPath, "new-terms-prepare", fmt.Sprintf(`{"terms_id":%q}`, next.ID), 201, &prep)
	if prep.Terms.AmountMinor != 900000 || prep.OrderCreated || prep.ServiceAccess {
		t.Fatal("new quote used old price or minted rights")
	}
	// Independent keys racing one current revision: only one owner revision wins.
	revisions := make(chan int, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			code, _, e := send(seller, "POST", orgPath, fmt.Sprintf("terms-race-key-%d", i), input(2, 910000+i))
			if e != nil {
				revisions <- 0
				return
			}
			revisions <- code
		}(i)
	}
	wg.Wait()
	close(revisions)
	revisionWins, revisionConflicts := 0, 0
	for code := range revisions {
		if code == 201 {
			revisionWins++
		} else if code == 409 {
			revisionConflicts++
		} else {
			t.Fatalf("terms race status %d", code)
		}
	}
	if revisionWins != 1 || revisionConflicts != 1 {
		t.Fatal("concurrent owner terms revision did not serialize")
	}
	call(seller, "GET", orgPath, "", "", 200, &config)
	if config.Terms == nil || config.Terms.Revision != 3 {
		t.Fatal("current revision missing")
	}
	// Different keys for the same buyer and product cannot reserve parallel preparations.
	scopes := make(chan int, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			code, _, e := send(foreign, "POST", prepPath, fmt.Sprintf("prepare-race-key-%d", i), fmt.Sprintf(`{"terms_id":%q}`, config.Terms.ID))
			if e != nil {
				scopes <- 0
				return
			}
			scopes <- code
		}(i)
	}
	wg.Wait()
	close(scopes)
	wins, conflicts := 0, 0
	for code := range scopes {
		if code == 201 {
			wins++
		} else if code == 409 {
			conflicts++
		} else {
			t.Fatalf("preparation race status %d", code)
		}
	}
	if wins != 1 || conflicts != 1 {
		t.Fatal("different-key package preparation race created parallel quotes")
	}
	// A genuine Academy course creation and package terms publication racing
	// for one separate product may not both succeed.
	raceProduct := draft("Concurrent product classification")
	raceStart := make(chan struct{})
	raceResults := make(chan error, 2)
	go func() {
		<-raceStart
		_, e := c.ConfigureConsultationPackage(ctx, seller, org.ID, raceProduct.ID, "package-classification-race", commerce.ConsultationPackageTermsInput{SpecialistOfferID: offer.ID, SessionUnits: 2, ValidityDays: 30, AmountMinor: 330000, Currency: "RUB"})
		raceResults <- e
	}()
	go func() {
		<-raceStart
		_, e := c.db.ExecContext(ctx, "INSERT INTO academy_courses(id,product_id,author_id,title) VALUES(gen_random_uuid(),$1::uuid,$2::uuid,'Synthetic classification race')", raceProduct.ID, seller)
		raceResults <- e
	}()
	close(raceStart)
	a, b := <-raceResults, <-raceResults
	if (a == nil) == (b == nil) {
		t.Fatalf("exactly one classification must succeed: %v / %v", a, b)
	}
	var classified int
	if e := c.db.QueryRowContext(ctx, "SELECT (SELECT count(*) FROM consultation_package_terms WHERE product_id=$1::uuid)+(SELECT count(*) FROM academy_courses WHERE product_id=$1::uuid)", raceProduct.ID).Scan(&classified); e != nil || classified != 1 {
		t.Fatalf("classification result %d: %v", classified, e)
	}

	if _, err = c.PauseBookableOffer(seller, offer.ID); err != nil {
		t.Fatal(err)
	}
	call(foreign, "GET", clientPath, "", "", 200, &view)
	if len(view.Offers) != 0 || len(view.Preparations) != 1 || view.Preparations[0].State != "BLOCKED" || view.Preparations[0].OrderCreated || view.Preparations[0].ServiceAccess {
		t.Fatalf("withdrawn service retained active preparation %+v", view)
	}
	call(foreign, "POST", prepPath, "paused-offer-key", fmt.Sprintf(`{"terms_id":%q}`, config.Terms.ID), 409, nil)
	if after := count(); before != after {
		t.Fatalf("preparation created commercial side effect %s -> %s", before, after)
	}

}
