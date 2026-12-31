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
	execCommand "os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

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
	exec(`INSERT INTO products(id,owner_type,owner_id,commercial_owner_ref,revenue_beneficiary_ref,author_refs,name,status,published_at) VALUES($1,'IDENTITY',$2,$3,$3,ARRAY[$3]::text[],'ZZZ Recovery fixture','PUBLISHED',now())`, product, author, owner)
	course, err := store.AcademyCreateCourse(author, academy.Course{ProductID: product, Title: "ZZZ Recovery fixture"})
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
	enrollExact := func(cookie *http.Cookie, identity, orderID, entitlement, origin string, want int, version ...string) academy.Enrollment {
		t.Helper()
		input := map[string]string{"order_id": orderID, "entitlement_id": entitlement}
		if len(version) != 0 {
			input["version_id"] = version[0]
		}
		payload, _ := json.Marshal(input)
		r, e := http.NewRequest("POST", server.URL+"/v1/academy/courses/"+course.ID+"/enroll-purchase", strings.NewReader(string(payload)))
		if e != nil {
			t.Fatal(e)
		}
		if cookie != nil {
			r.AddCookie(cookie)
		}
		r.Header.Set("Content-Type", "application/json")
		if identity != "" {
			r.Header.Set("X-Checkout-Identity", identity)
		}
		if origin != "" {
			r.Header.Set("Origin", origin)
			r.Header.Set("Sec-Fetch-Site", "same-origin")
		}
		res, e := server.Client().Do(r)
		if e != nil {
			t.Fatal(e)
		}
		defer res.Body.Close()
		body, e := io.ReadAll(res.Body)
		if e != nil || res.StatusCode != want || res.Header.Get("Cache-Control") != "private, no-store" {
			t.Fatalf("exact purchase enrollment HTTP %d wanted %d: %s %v", res.StatusCode, want, body, e)
		}
		var en academy.Enrollment
		if want == 201 && json.Unmarshal(body, &en) != nil {
			t.Fatal("invalid enrollment response")
		}
		return en
	}
	read(current, ownerCookie, 200, &status)
	if status.OrderID != order || status.NextAction != "CONTINUE_CHECKOUT" || status.EntitlementActive || len(status.Notices) != 1 || status.Notices[0].Purpose != "ACADEMY_ORDER_CREATED" {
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
	enrollExact(ownerCookie, buyer, order, id(), "", 402)
	enrollExact(foreignCookie, buyer, order, id(), "", 403)
	enrollExact(ownerCookie, "", order, id(), "", 403)
	enrollExact(ownerCookie, buyer, order, id(), "https://foreign.invalid", 403)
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
	// Local synthetic bank transport. No external API or payment/refund call.
	signedState := func(state string) []byte {
		fields := map[string]any{"TerminalKey": terminal, "OrderId": order, "PaymentId": 765432111, "Amount": 259900, "Status": state, "Success": true, "ErrorCode": "0"}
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
	syntheticBank := func(raw []byte) *payments.TBankAcquiring {
		b, e := payments.NewTBankAcquiring(terminal, secret, &http.Client{Transport: academyRecoveryTransport(func(r *http.Request) (*http.Response, error) {
			if r.Method != "POST" || r.URL.Path != "/v2/GetState" {
				t.Fatalf("unexpected external action %s", r.URL.Path)
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(raw)))}, nil
		})})
		if e != nil {
			t.Fatal(e)
		}
		return b
	}
	assertNotices := func(expected ...string) {
		t.Helper()
		read(history+"/"+order, newCookie, 200, &status)
		if len(status.Notices) != len(expected) {
			t.Fatalf("notice count %+v want %v", status.Notices, expected)
		}
		keys := map[string]bool{}
		for _, n := range status.Notices {
			if n.ID == "" || n.DeliveryState != "TRANSPORT_NOT_CONFIGURED" || n.CreatedAt.IsZero() || keys[n.Purpose] {
				t.Fatalf("invalid notice %+v", n)
			}
			keys[n.Purpose] = true
		}
		for _, purpose := range expected {
			if !keys[purpose] {
				t.Fatalf("missing notice %s %+v", purpose, status.Notices)
			}
		}
	}
	assertNotices("ACADEMY_ORDER_CREATED")
	exec("SELECT apgic_record_academy_order_notice($1::uuid,NULL,'ACADEMY_PAYMENT_CONFIRMED')", order)
	assertNotices("ACADEMY_ORDER_CREATED")
	forgeNotice := func(actor, purpose string) {
		t.Helper()
		_, e := db.Exec(`INSERT INTO notification_intents(id,recipient_identity_id,academy_order_id,purpose,idempotency_key,transactional,data_class,channel_policy_version,template_version,channel_preferences,not_before,consent_basis,sensitive_preview_policy,created_at)
	  VALUES(gen_random_uuid(),$1::uuid,$2::uuid,$3::text,'academy-order-notice:'||$2::uuid::text||':'||$3::text,true,'TRANSACTIONAL_ACADEMY','academy-order-transport-blocked-v1','academy-order-notice-v1','{"PUSH":false,"EMAIL":false,"SMS":false}',now(),'TRANSACTIONAL_NECESSITY','GENERIC_ONLY',now())`, actor, order, purpose)
		if e == nil || !strings.Contains(e.Error(), "academy notice requires exact commercial evidence and blocked transport") {
			t.Fatalf("forged notice not rejected by canonical guard: %v", e)
		}
	}
	forgeNotice(buyer, "ACADEMY_PAYMENT_CONFIRMED")
	forgeNotice(foreign, "ACADEMY_ORDER_CREATED")
	browserProof := func(phase string) {
		if os.Getenv("APGIC_RUN_ACADEMY_ORDER_NOTICE_BROWSER") != "1" {
			return
		}
		browserAPI := httptest.NewServer(New(Options{Academy: store, ClientPersonal: store, ClientSessionKey: key}))
		defer browserAPI.Close()
		fixture, _ := json.Marshal(map[string]string{"owner": newCookie.Name + "=" + newCookie.Value, "foreign": foreignCookie.Name + "=" + foreignCookie.Value, "ownerID": buyer, "foreignID": foreign, "order": order, "courseID": course.ID, "courseTitle": course.Title, "originalVersion": course.VersionID, "phase": phase, "catalogBeyond": os.Getenv("APGIC_RUN_ACADEMY_ENROLLMENT_RESUME")})
		harness, e := filepath.Abs("../../../apps/web/e2e/academy-order-notice-real.mjs")
		if e != nil {
			t.Fatal(e)
		}
		runCtx, stop := context.WithTimeout(ctx, 2*time.Minute)
		defer stop()
		cmd := execCommand.CommandContext(runCtx, "node", harness)
		cmd.Env = append(os.Environ(), "APGIC_ACADEMY_NOTICE_ORIGIN="+browserAPI.URL, "APGIC_ACADEMY_NOTICE_FIXTURE="+string(fixture))
		output, e := cmd.CombinedOutput()
		if e != nil {
			t.Fatalf("real academy notice browser %v %s", e, output)
		}
		t.Logf("%s", output)
	}
	raw := signedState("CONFIRMED")
	capture, e := store.AcademyCommitBankCapture(ctx, order, raw, syntheticBank(raw))
	if e != nil || !capture.Applied || !capture.Active {
		t.Fatalf("signed academy capture %+v %v", capture, e)
	}
	assertNotices("ACADEMY_ORDER_CREATED", "ACADEMY_PAYMENT_CONFIRMED", "ACADEMY_ACCESS_GRANTED")
	if !status.PaymentVerified || status.CaptureConfirmedAt == nil || status.AccessRecoveryState != "ACCESS_ACTIVE" {
		t.Fatalf("signed original access %+v", status)
	}
	paidNotices := append([]academy.BankOrderNotice(nil), status.Notices...)
	if _, e = store.AcademyCommitBankCapture(ctx, order, raw, syntheticBank(raw)); e != nil {
		t.Fatal(e)
	}
	assertNotices("ACADEMY_ORDER_CREATED", "ACADEMY_PAYMENT_CONFIRMED", "ACADEMY_ACCESS_GRANTED")
	for i, n := range status.Notices {
		if n.ID != paidNotices[i].ID {
			t.Fatal("capture replay rewrote notice")
		}
	}
	read(history+"/"+order, foreignCookie, 404, nil)
	read(history, foreignCookie, 200, &orders)
	if len(orders.Orders) != 0 {
		t.Fatal("foreign paid notice leaked")
	}
	if _, e = db.Exec("INSERT INTO notification_deliveries(intent_id) VALUES($1::uuid)", paidNotices[0].ID); e == nil || !strings.Contains(e.Error(), "academy commercial notification transport is not configured") {
		t.Fatalf("uncertified delivery not denied: %v", e)
	}
	entitlement := status.EntitlementID
	if entitlement == "" {
		t.Fatal("verified payment lacks entitlement")
	}
	enrollExact(newCookie, buyer, id(), entitlement, "", 402)
	enrollExact(newCookie, buyer, order, id(), "", 402)
	enrollExact(foreignCookie, foreign, order, entitlement, "", 402)
	readExact := func(cookie *http.Cookie, identity, orderID, entitlementID string, want int, version ...string) academy.Enrollment {
		t.Helper()
		path := server.URL + "/v1/academy/courses/" + course.ID + "/enroll-purchase?order_id=" + orderID + "&entitlement_id=" + entitlementID
		if len(version) != 0 {
			path += "&version_id=" + version[0]
		}
		r, err := http.NewRequest("GET", path, nil)
		if err != nil {
			t.Fatal(err)
		}
		if cookie != nil {
			r.AddCookie(cookie)
		}
		r.Header.Set("X-Checkout-Identity", identity)
		resp, err := server.Client().Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		raw, err := io.ReadAll(resp.Body)
		if err != nil || resp.StatusCode != want || resp.Header.Get("Cache-Control") != "private, no-store" {
			t.Fatalf("read exact purchase enrollment %d want %d %s %v", resp.StatusCode, want, raw, err)
		}
		var en academy.Enrollment
		if want == 200 && json.Unmarshal(raw, &en) != nil {
			t.Fatal("invalid readback")
		}
		return en
	}
	readExact(newCookie, buyer, order, entitlement, 404)
	readExact(foreignCookie, buyer, order, entitlement, 403)
	readExact(foreignCookie, foreign, order, entitlement, 402)
	readExact(newCookie, buyer, order, id(), 402)
	var enrollmentCount int
	if e = db.QueryRow("SELECT count(*) FROM academy_enrollments WHERE identity_id=$1 AND entitlement_id=$2", buyer, entitlement).Scan(&enrollmentCount); e != nil || enrollmentCount != 0 {
		t.Fatalf("read created enrollment: %d %v", enrollmentCount, e)
	}
	enrollExact(newCookie, buyer, order, entitlement, "", 409, id())
	browserProof("COLD_NATIVE")
	opened := enrollExact(newCookie, buyer, order, entitlement, "", 201, course.VersionID)
	readback := readExact(newCookie, buyer, order, entitlement, 200)
	if readback.ID != opened.ID || readback.CourseID != course.ID || readback.EntitlementID != entitlement || readback.IdentityID != buyer {
		t.Fatalf("readback mismatch %+v", readback)
	}
	if e = db.QueryRow("SELECT count(*) FROM academy_enrollments WHERE identity_id=$1 AND entitlement_id=$2", buyer, entitlement).Scan(&enrollmentCount); e != nil || enrollmentCount != 1 {
		t.Fatalf("read repeated enrollment: %d %v", enrollmentCount, e)
	}
	if opened.ID == "" || opened.IdentityID != buyer || opened.EntitlementID != entitlement || opened.AccessState != "ACTIVE" {
		t.Fatalf("wrong verified enrollment %+v", opened)
	}
	again := enrollExact(newCookie, buyer, order, entitlement, "", 201)
	if again.ID != opened.ID {
		t.Fatalf("duplicate purchase enrollment %s %s", opened.ID, again.ID)
	}
	var learning struct {
		Lessons []academy.Lesson `json:"lessons"`
	}
	read("/v1/academy/enrollments/"+opened.ID+"/learn", newCookie, 200, &learning)
	if len(learning.Lessons) != 1 || learning.Lessons[0].Body != "Synthetic test lesson" {
		t.Fatalf("verified course lesson %+v", learning)
	}
	if calls.Load() != 1 {
		t.Fatalf("purchase enrollment executed provider %d", calls.Load())
	}
	resumeEnrollment := ""
	if os.Getenv("APGIC_RUN_ACADEMY_ENROLLMENT_RESUME") == "1" {
		resumeEnrollment = proveAcademyEnrollmentResume(t, store, db, course, author, buyer, foreign, key, newCookie, foreignCookie)
	}
	// A new publication after the original enrollment must not erase the
	// historical paid receipt or create another enrollment during recovery.
	v2, e := store.AcademyNewVersion(author, course.ID)
	if e != nil {
		t.Fatal(e)
	}
	module2, e := store.AcademyAddModule(author, course.ID, v2.VersionID, academy.Module{Title: "New version", Ordinal: 1})
	if e != nil {
		t.Fatal(e)
	}
	if _, e = store.AcademyAddLesson(author, course.ID, v2.VersionID, module2.ID, academy.Lesson{Title: "Second edition", Kind: academy.Reading, Ordinal: 1, Body: "New synthetic lesson"}); e != nil {
		t.Fatal(e)
	}
	if _, e = store.AcademyDeclareOriginalRights(author, course.ID, v2.VersionID, "original/isolated-paid-v2"); e != nil {
		t.Fatal(e)
	}
	if _, e = store.AcademyPublish(author, course.ID, v2.VersionID); e != nil {
		t.Fatal(e)
	}
	historical := readExact(newCookie, buyer, order, entitlement, 200)
	if historical.ID != opened.ID || historical.VersionID != course.VersionID {
		t.Fatalf("historical purchase recovery switched version: %+v", historical)
	}
	if e = db.QueryRow("SELECT count(*) FROM academy_enrollments WHERE identity_id=$1 AND entitlement_id=$2", buyer, entitlement).Scan(&enrollmentCount); e != nil || enrollmentCount != 1 {
		t.Fatalf("historical read changed enrollments: %d %v", enrollmentCount, e)
	}
	if got := readExact(newCookie, buyer, order, entitlement, 200, course.VersionID); got.ID != opened.ID {
		t.Fatalf("explicit history changed enrollment: %+v", got)
	}
	readExact(newCookie, buyer, order, entitlement, 404, v2.VersionID)
	enrollExact(newCookie, buyer, order, entitlement, "", 409, v2.VersionID)
	if got := enrollExact(newCookie, buyer, order, entitlement, "", 201); got.ID != opened.ID {
		t.Fatalf("legacy replay changed enrollment: %+v", got)
	}
	if got := enrollExact(newCookie, buyer, order, entitlement, "", 201, course.VersionID); got.ID != opened.ID {
		t.Fatalf("explicit replay changed enrollment: %+v", got)
	}
	readExact(foreignCookie, foreign, order, entitlement, 402, course.VersionID)
	if e = db.QueryRow("SELECT count(*) FROM academy_enrollments WHERE identity_id=$1 AND entitlement_id=$2", buyer, entitlement).Scan(&enrollmentCount); e != nil || enrollmentCount != 1 {
		t.Fatalf("historical replay changed enrollments: %d %v", enrollmentCount, e)
	}
	browserProof("OPEN_COURSE")
	t.Log("ACADEMY_PAID_HISTORICAL_VERSION_RECOVERY_OK")
	// Synthetic approved request; the actual existing canonical refund owner
	// processes signed refund evidence, never calls Cancel in this fixture.
	refund := id()
	exec(`INSERT INTO refund_requests(id,booking_id,order_id,original_payment_attempt_id,original_provider_config_id,amount_minor,currency,policy_version,policy_decision,reason_code,idempotency_key,execution_owner,state,created_at,updated_at)
	SELECT $1,NULL,o.id,pa.id,$2,o.amount_minor,o.currency,'ci-academy-approved-v1','ALLOW','CI_SYNTHETIC_APPROVAL',$3,'EXTERNAL_PROVIDER','REQUESTED',now(),now() FROM orders o JOIN payment_attempts pa ON pa.order_id=o.id WHERE o.id=$4`, refund, config, "ci-refund:"+refund, order)
	assertNotices("ACADEMY_ORDER_CREATED", "ACADEMY_PAYMENT_CONFIRMED", "ACADEMY_ACCESS_GRANTED")
	if status.AccessRecoveryState != "REFUND_PENDING" {
		t.Fatalf("pending refund recovery %+v", status)
	}
	enrollExact(newCookie, buyer, order, entitlement, "", 402)
	exec("UPDATE refund_requests SET state='SENT',provider_reference=$2,updated_at=now() WHERE id=$1", refund, "tbank/"+terminal+"/765432111")
	raw = signedState("REFUNDED")
	if e = store.AcademyCommitBankRefund(ctx, order, raw, syntheticBank(raw)); e != nil {
		t.Fatalf("signed refund %v", e)
	}
	assertNotices("ACADEMY_ORDER_CREATED", "ACADEMY_PAYMENT_CONFIRMED", "ACADEMY_ACCESS_GRANTED", "ACADEMY_REFUND_CONFIRMED")
	readExact(newCookie, buyer, order, entitlement, 402)
	if !status.RefundVerified || status.EntitlementActive || status.NextAction != "REFUNDED" || status.AccessRecoveryState != "REFUNDED" {
		t.Fatalf("refund/access projection %+v", status)
	}
	final := append([]academy.BankOrderNotice(nil), status.Notices...)
	if e = store.AcademyCommitBankRefund(ctx, order, raw, syntheticBank(raw)); e != nil {
		t.Fatal(e)
	}
	assertNotices("ACADEMY_ORDER_CREATED", "ACADEMY_PAYMENT_CONFIRMED", "ACADEMY_ACCESS_GRANTED", "ACADEMY_REFUND_CONFIRMED")
	for i, n := range status.Notices {
		if n.ID != final[i].ID {
			t.Fatal("refund replay rewrote notice")
		}
	}
	enrollExact(newCookie, buyer, order, entitlement, "", 402)
	browserProof("REFUNDED")
	if resumeEnrollment != "" {
		var resumed academy.EnrollmentPage
		read("/v1/academy/my-enrollments?selected="+resumeEnrollment, newCookie, 200, &resumed)
		if resumed.Progress == nil || resumed.Progress.Action != "ACCESS_REVOKED" || resumed.Progress.Total != 0 || resumed.Progress.NextLessonID != "" {
			t.Fatalf("refunded resume leaked progress %+v", resumed)
		}
	}
	if e = store.SetPlatformAdminGrant(ctx, author, "ci-operator", "synthetic academy notice observability", false); e != nil {
		t.Fatal(e)
	}
	// Exact operator diagnostic retains the original access receipt but
	// distinguishes it from current authority after confirmed refund.
	adminNotices := func(expected map[string]string) {
		t.Helper()
		raw, e := store.PlatformAdminFilteredRecords(ctx, author, "notifications", "", "order_id", order)
		var page struct {
			Items []struct {
				Action, Status string
				ResourceID     string `json:"resource_id"`
				RelatedID      string `json:"related_id"`
			}
		}
		if e != nil || json.Unmarshal(raw, &page) != nil || len(page.Items) != 4 {
			t.Fatalf("admin order readback %s %v", raw, e)
		}
		for _, item := range page.Items {
			if item.ResourceID != order || expected[item.Action] != item.Status || item.Action == "ACADEMY_REFUND_CONFIRMED" && item.RelatedID != refund {
				t.Fatalf("admin order historical receipt %+v", item)
			}
		}
	}
	adminNotices(map[string]string{"ACADEMY_ORDER_CREATED": "TRANSPORT_NOT_CONFIGURED", "ACADEMY_PAYMENT_CONFIRMED": "TRANSPORT_NOT_CONFIGURED", "ACADEMY_ACCESS_GRANTED": "SUPPRESSED_STALE", "ACADEMY_REFUND_CONFIRMED": "TRANSPORT_NOT_CONFIGURED"})
	snapshot, e := store.PlatformAdminOperations(ctx, author, "")
	if e != nil {
		t.Fatal(e)
	}
	var ops struct {
		Counts map[string]int `json:"counts"`
	}
	if json.Unmarshal(snapshot, &ops) != nil || ops.Counts["academy_order_notices_transport_blocked"] < 4 {
		t.Fatalf("admin academy notice count missing %v", ops.Counts)
	}
	if e = db.QueryRow("SELECT count(*) FROM notification_intents WHERE academy_order_id=$1", order).Scan(&count); e != nil || count != 4 {
		t.Fatalf("academy order notice count %d %v", count, e)
	}
	exec("INSERT INTO platform_account_restrictions(identity_id,restricted_by) VALUES($1,$2)", buyer, author)
	adminNotices(map[string]string{"ACADEMY_ORDER_CREATED": "SUPPRESSED_ACCOUNT", "ACADEMY_PAYMENT_CONFIRMED": "SUPPRESSED_ACCOUNT", "ACADEMY_ACCESS_GRANTED": "SUPPRESSED_ACCOUNT", "ACADEMY_REFUND_CONFIRMED": "SUPPRESSED_ACCOUNT"})
	// Stage38 deliberately strengthens the production Academy read owner:
	// restriction now denies the entire purchase record, not only its notice
	// preview, even in this isolated API without ClientPersonal middleware.
	read(history+"/"+order, newCookie, 403, nil)
	read(history, newCookie, 403, nil)
	// Restoring the synthetic restriction proves legitimate history and the
	// immutable four notice receipts were not destroyed by the denial.
	exec("UPDATE platform_account_restrictions SET restored_at=clock_timestamp() WHERE identity_id=$1", buyer)
	assertNotices("ACADEMY_ORDER_CREATED", "ACADEMY_PAYMENT_CONFIRMED", "ACADEMY_ACCESS_GRANTED", "ACADEMY_REFUND_CONFIRMED")
	if status.AccessRecoveryState != "REFUNDED" || len(status.Notices) != len(final) {
		t.Fatal("restored lawful history changed")
	}
	for i, n := range status.Notices {
		if n.ID != final[i].ID {
			t.Fatal("restriction rewrote historical notice")
		}
	}
	t.Log("ACADEMY_ORDER_NOTICE_SIGNED_CANONICAL_LIFECYCLE_OK")
}
