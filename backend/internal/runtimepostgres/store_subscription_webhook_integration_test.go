package runtimepostgres

import (
	"context"
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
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
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/connector"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/finance"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/httpapi"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/persistentid"
)

// Dedicated isolated pre-deletion store fixture: actual signed HTTP ingress,
// canonical SQL effect, internal notice and owner/admin readback. No store API,
// provider charge, bank operation or notification egress.
func TestSignedStoreSubscriptionWebhookNoticeJourney(t *testing.T) {
	dsn := os.Getenv("APGIC_STORE_LIFECYCLE_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("isolated migrated store fixture required")
	}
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
		if _, e := store.db.ExecContext(ctx, q, args...); e != nil {
			t.Fatal(e)
		}
	}
	var verifiedAt time.Time
	var original string
	if err = store.db.QueryRowContext(ctx, `SELECT v.verified_at,v.external_transaction_id FROM store_entitlements t JOIN store_transaction_verifications v ON v.id=t.verification_id WHERE t.id=$1::uuid`, subscriptionFixtureEntitlement).Scan(&verifiedAt, &original); err != nil {
		t.Fatal(err)
	}
	// The preexisting synthetic CI purchase uses time offsets. The trusted
	// handler clock is injected; the request cannot influence this clock.
	when := verifiedAt.Add(time.Second).Truncate(time.Microsecond)
	now := when.Add(10 * time.Minute)
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	keys := connectorWebhookKeyMap{subscriptionFixtureProvider + "/test-lifecycle-key": pub}
	sessionKey := []byte(strings.Repeat("s", 48))
	api := httpapi.New(httpapi.Options{Finance: store, Specialists: store, ProviderWebhookKeys: keys, ClientSessionKey: sessionKey, ClientPersonal: store, AccountDeletionIntake: store, Now: func() time.Time { return now }})
	cookie := func(actor string) *http.Cookie {
		payload := base64.RawURLEncoding.EncodeToString([]byte(actor + "|" + id() + "|" + strconv.FormatInt(now.Add(time.Hour).Unix(), 10)))
		data := "v2." + payload
		mac := hmac.New(sha256.New, sessionKey)
		_, _ = mac.Write([]byte(data))
		return &http.Cookie{Name: "__Host-apgic_session", Value: data + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))}
	}
	envelope := func(streamSeq uint64, providerSeq int64, kind commerce.StoreLifecycleEventType, originalID, ref, eventID string) connector.WebhookEnvelope {
		at := when.Add(time.Duration(streamSeq) * time.Second)
		fact := storeSubscriptionObservation{EntitlementID: subscriptionFixtureEntitlement, OriginalTransactionID: originalID, ExternalTransactionID: "store-observation-" + strconv.FormatUint(streamSeq, 10), SubscriptionRef: ref, ProviderSequence: providerSeq, EventType: kind, ProviderEvidenceRef: "ci/store-signed-observation/" + eventID, OccurredAt: at}
		raw, e := json.Marshal(fact)
		if e != nil {
			t.Fatal(e)
		}
		unsigned := connectorWebhookSigningPayload{ConnectorInstanceID: subscriptionFixtureProvider, ExternalEventID: eventID, StreamID: "store-subscription/" + subscriptionFixtureEntitlement, Sequence: streamSeq, KeyID: "test-lifecycle-key", OccurredAt: at, Payload: raw}
		message, e := json.Marshal(unsigned)
		if e != nil {
			t.Fatal(e)
		}
		return connector.WebhookEnvelope{ConnectorInstanceID: unsigned.ConnectorInstanceID, ExternalEventID: unsigned.ExternalEventID, StreamID: unsigned.StreamID, Sequence: unsigned.Sequence, KeyID: unsigned.KeyID, OccurredAt: at, Payload: raw, Signature: base64.StdEncoding.EncodeToString(ed25519.Sign(priv, message))}
	}
	post := func(event connector.WebhookEnvelope, want int) string {
		t.Helper()
		raw, e := json.Marshal(event)
		if e != nil {
			t.Fatal(e)
		}
		req := httptest.NewRequest(http.MethodPost, "https://localhost/v1/store-subscription-provider-webhooks", strings.NewReader(string(raw)))
		rec := httptest.NewRecorder()
		api.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Fatalf("post status=%d want=%d %s", rec.Code, want, rec.Body.String())
		}
		return rec.Body.String()
	}
	read := func(actor, query string, want int) commerce.StoreSubscriptionHistory {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "https://localhost/v1/finance/subscriptions"+query, nil)
		if actor != "" {
			req.AddCookie(cookie(actor))
		}
		rec := httptest.NewRecorder()
		api.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Fatalf("read status=%d want=%d %s", rec.Code, want, rec.Body.String())
		}
		var page commerce.StoreSubscriptionHistory
		if want == 200 {
			if e := json.Unmarshal(rec.Body.Bytes(), &page); e != nil || page.IdentityID != actor {
				t.Fatalf("owner %s %v", rec.Body.String(), e)
			}
		}
		return page
	}
	state := func(want, purpose string, allowed bool) {
		t.Helper()
		history := read(subscriptionFixtureUser, "", 200)
		var actualAccess bool
		if e := store.db.QueryRowContext(ctx, "SELECT academy_entitlement_is_active($1::uuid)", subscriptionFixtureEntitlement).Scan(&actualAccess); e != nil || actualAccess != allowed {
			t.Fatalf("shared service authorization did not converge: %t %v", actualAccess, e)
		}
		if len(history.Items) != 1 || history.Items[0].AccessState != want || history.Items[0].AccessAllowed != allowed || history.Items[0].PeriodEndKnown || history.Items[0].Management.BillingCancelledByAPGIC {
			t.Fatalf("history %+v", history)
		}
		notice := history.Items[0].LifecycleNotice
		historyItems := history.Items[0].ObservationHistory
		if historyItems == nil || historyItems.Truncated {
			t.Fatalf("missing/bounded signed timeline %+v", historyItems)
		}
		if purpose == "" {
			if notice != nil {
				t.Fatalf("unexpected notice %+v", notice)
			}
		} else if notice == nil || notice.Purpose != purpose || notice.State != "TRANSPORT_NOT_CONFIGURED" {
			t.Fatalf("wrong notice %+v", notice)
		}
	}
	const ref = "ci-signed-subscription-1"
	count := func(q string, args ...any) int {
		t.Helper()
		var n int
		if e := store.db.QueryRowContext(ctx, q, args...).Scan(&n); e != nil {
			t.Fatal(e)
		}
		return n
	}
	operatorID := id()
	exec(`INSERT INTO identities(id) VALUES($1::uuid)`, operatorID)
	operator := newEventRefundOperator(t, store, operatorID)
	opRead := func(entitlement, expected string, want int, cookies ...*http.Cookie) finance.StoreSubscriptionReadback {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "https://localhost/v1/finance/operations/store-subscriptions/"+entitlement, nil)
		req.Header.Set("X-Finance-Identity", expected)
		for _, c := range cookies {
			req.AddCookie(c)
		}
		w := httptest.NewRecorder()
		operator.api.ServeHTTP(w, req)
		if w.Code != want || !strings.Contains(w.Header().Get("Cache-Control"), "no-store") {
			t.Fatalf("support operator %d want %d %s", w.Code, want, w.Body.String())
		}
		var out finance.StoreSubscriptionReadback
		if want == 200 {
			if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
				t.Fatal(err)
			}
		}
		return out
	}
	opRead(subscriptionFixtureEntitlement, operatorID, 401)
	opRead(subscriptionFixtureEntitlement, operatorID, 428, operator.session)
	operator.verify()
	opRead(subscriptionFixtureEntitlement, subscriptionFixtureUser, 403, operator.session, operator.step)
	opRead(subscriptionFixtureEntitlement, operatorID, 403, operator.signedCookie(subscriptionFixtureUser), operator.step)
	opRead(id(), operatorID, 404, operator.session, operator.step)
	diagnose := func(access, proof, transport, domain string, applied, stale int) {
		t.Helper()
		r := opRead(subscriptionFixtureEntitlement, operatorID, 200, operator.session, operator.step)
		if r.OperatorIdentityID != operatorID || r.EntitlementID != subscriptionFixtureEntitlement || r.OriginalCaptureProof != "SIGNED_ORIGINAL_CAPTURE" || r.OriginalCapturedMinor == nil || r.OriginalOrderID == "" || r.EffectiveAccessState != access || r.LatestEvidence != proof || r.LastTransportSequence != transport || r.SignedAppliedObservations != applied || r.SignedStaleObservations != stale || r.DeferredReceipts != 0 || r.RenewalEvidence != "NOT_CONFIGURED" || r.PeriodEndKnown {
			t.Fatalf("support diagnosis %+v", r)
		}
		if domain == "" && r.LastDomainSequence != nil || domain != "" && (r.LastDomainSequence == nil || *r.LastDomainSequence != domain) {
			t.Fatalf("domain sequence %+v", r)
		}
	}
	ledgerBefore := count("SELECT count(*) FROM ledger_entries")
	attemptsBefore := count("SELECT count(*) FROM payment_attempts")
	t.Setenv("APGIC_STORE_LIFECYCLE_WEBHOOK_ENABLED", "false")
	one := envelope(1, 1, commerce.StoreEventGraceStarted, original, ref, id())
	post(one, 503)
	state("INITIAL_PURCHASE", "", true)
	t.Setenv("APGIC_STORE_LIFECYCLE_WEBHOOK_ENABLED", "true")
	bad := one
	bad.Signature = "bad"
	post(bad, 401)
	post(envelope(1, 1, commerce.StoreEventRenewal, original, ref, id()), 409)
	post(envelope(1, 1, commerce.StoreEventGraceStarted, "wrong-original", ref, id()), 409)
	two := envelope(2, 2, commerce.StoreEventHoldStarted, original, ref, id())
	post(two, 409)
	if count("SELECT count(*) FROM connector_delivery_receipts WHERE stream_id=$1", "store-subscription/"+subscriptionFixtureEntitlement) != 0 {
		t.Fatal("rejected ingress persisted receipt")
	}
	diagnose("INITIAL_PURCHASE", "NO_PROJECTION", "0", "", 0, 0)
	if !strings.Contains(post(one, 200), `"lifecycle_applied":true`) {
		t.Fatal("applied lifecycle not confirmed")
	}
	state("GRACE", "STORE_SUBSCRIPTION_GRACE", true)
	if !strings.Contains(post(one, 200), "DUPLICATE") {
		t.Fatal("duplicate not idempotent")
	}
	post(envelope(1, 1, commerce.StoreEventGraceStarted, original, "contradictory-ref", one.ExternalEventID), 409)
	post(envelope(2, 2, commerce.StoreEventHoldStarted, original, "other-subscription", id()), 409)
	post(two, 200)
	state("HOLD", "STORE_SUBSCRIPTION_HOLD", false)
	if !strings.Contains(post(envelope(3, 1, commerce.StoreEventGraceStarted, original, ref, id()), 200), `"reason_code":"STORE_EVENT_STALE"`) {
		t.Fatal("stale receipt mislabeled")
	}
	state("HOLD", "STORE_SUBSCRIPTION_HOLD", false)
	exp := envelope(4, 3, commerce.StoreEventExpired, original, ref, id())
	post(exp, 200)
	state("EXPIRED", "STORE_SUBSCRIPTION_EXPIRED", false)
	post(exp, 200)
	post(envelope(5, 4, commerce.StoreEventRevocation, "foreign-original", ref, id()), 409)
	revocation := envelope(5, 4, commerce.StoreEventRevocation, original, ref, id())
	if !strings.Contains(post(revocation, 200), `"lifecycle_applied":true`) {
		t.Fatal("signed revocation was not applied")
	}
	state("REVOKED", "STORE_SUBSCRIPTION_REVOKED", false)
	if !strings.Contains(post(revocation, 200), "DUPLICATE") {
		t.Fatal("duplicate revocation changed rights")
	}
	if !strings.Contains(post(envelope(6, 3, commerce.StoreEventGraceStarted, original, ref, id()), 200), `"reason_code":"STORE_EVENT_STALE"`) {
		t.Fatal("stale grace after revocation was not recognized")
	}
	post(envelope(7, 5, commerce.StoreEventGraceStarted, original, ref, id()), 409)
	state("REVOKED", "STORE_SUBSCRIPTION_REVOKED", false)
	diagnose("REVOKED", "SIGNED_NONFINANCIAL_OBSERVATION", "6", "4", 4, 2)
	timeline := read(subscriptionFixtureUser, "", 200).Items[0].ObservationHistory
	if timeline == nil || len(timeline.Items) != 4 {
		t.Fatalf("signed applied timeline %+v", timeline)
	}
	for i, want := range []string{"REVOKED", "EXPIRED", "HOLD", "GRACE"} {
		row := timeline.Items[i]
		if row.StateAfter != want || row.Current != (i == 0) || row.EventID == "" || row.OccurredAt.IsZero() {
			t.Fatalf("timeline row %+v want %s", row, want)
		}
	}
	if count("SELECT count(*) FROM notification_intents WHERE store_lifecycle_event_id IS NOT NULL") != 4 {
		t.Fatal("expected one notice per applied signed observation")
	}
	if count("SELECT count(*) FROM ledger_entries") != ledgerBefore || count("SELECT count(*) FROM payment_attempts") != attemptsBefore {
		t.Fatal("nonfinancial observation created money effects")
	}
	if count(`SELECT count(*) FROM notification_deliveries d JOIN notification_intents n ON n.id=d.intent_id WHERE n.store_lifecycle_event_id IS NOT NULL`) != 0 {
		t.Fatal("unexpected external delivery")
	}
	var noticeID, lifecycleID string
	if err = store.db.QueryRowContext(ctx, `SELECT n.id::text,n.store_lifecycle_event_id::text FROM notification_intents n WHERE n.purpose='STORE_SUBSCRIPTION_REVOKED'`).Scan(&noticeID, &lifecycleID); err != nil {
		t.Fatal(err)
	}
	if _, err = store.db.ExecContext(ctx, "INSERT INTO notification_deliveries(intent_id) VALUES($1::uuid)", noticeID); err == nil || !strings.Contains(err.Error(), "subscription notification transport is not configured") {
		t.Fatalf("uncertified delivery %v", err)
	}
	// An unrelated identity and replayed cursor do not disclose the owner.
	foreign := "00000000-0000-0000-0000-00000000b002"
	if page := read(foreign, "", 200); len(page.Items) != 0 {
		t.Fatalf("foreign history %+v", page)
	}
	read(foreign, "?after="+subscriptionFixtureEntitlement, 404)
	read("", "", 401)
	admin := id()
	exec("INSERT INTO identities(id) VALUES($1::uuid)", admin)
	if _, err = store.PlatformAdminRecords(ctx, admin, "notifications", ""); err == nil {
		t.Fatal("ungranted admin read")
	}
	if err = store.SetPlatformAdminGrant(ctx, admin, "ci-operator", "subscription notice", false); err != nil {
		t.Fatal(err)
	}
	records, err := store.PlatformAdminRecords(ctx, admin, "notifications", "")
	if err != nil || !strings.Contains(string(records), noticeID) || !strings.Contains(string(records), "TRANSPORT_NOT_CONFIGURED") || !strings.Contains(string(records), "store-lifecycle:"+lifecycleID) {
		t.Fatalf("admin records %s %v", records, err)
	}
	// Exact signed operator registry marks superseded lifecycle notices stale
	// instead of currently deliverable. The durable receipts are retained.
	adminReq := httptest.NewRequest(http.MethodGet, "https://localhost/v1/admin/records/notifications?field=scope&value=STORE", nil)
	adminReq.AddCookie(cookie(admin))
	adminReq.Header.Set("X-APGIC-Admin-Identity", admin)
	adminRes := httptest.NewRecorder()
	api.ServeHTTP(adminRes, adminReq)
	var adminPage struct {
		Items []struct {
			ID     string
			Action string
			Status string
		}
	}
	if adminRes.Code != 200 || json.Unmarshal(adminRes.Body.Bytes(), &adminPage) != nil || len(adminPage.Items) != 4 {
		t.Fatalf("signed store admin %d %s", adminRes.Code, adminRes.Body.String())
	}
	for _, row := range adminPage.Items {
		want := "SUPPRESSED_STALE"
		if row.ID == noticeID {
			want = "TRANSPORT_NOT_CONFIGURED"
		}
		if row.Status != want {
			t.Fatalf("store current/historical notice %+v want %s", row, want)
		}
	}
	operations, err := store.PlatformAdminOperations(ctx, admin, "")
	var stats struct {
		Counts map[string]int `json:"counts"`
	}
	if err != nil || json.Unmarshal(operations, &stats) != nil || stats.Counts["subscription_notices_transport_blocked"] != 4 {
		t.Fatalf("admin count %s %v", operations, err)
	}
	if err = store.SetPlatformAdminGrant(ctx, admin, "ci-operator", "subscription notice revoke", true); err != nil {
		t.Fatal(err)
	}
	if _, err = store.PlatformAdminRecords(ctx, admin, "notifications", ""); err == nil {
		t.Fatal("revoked admin read")
	}
	// Optional real browser/native API proof with the same signed isolated
	// fixture and no navigation to the external provider.
	if os.Getenv("APGIC_RUN_STORE_NOTICE_BROWSER") == "1" {
		server := httptest.NewServer(api)
		defer server.Close()
		type testBuyer struct {
			Identity string `json:"identity"`
			Cookie   string `json:"cookie"`
		}
		buyers := []testBuyer{{subscriptionFixtureUser, cookie(subscriptionFixtureUser).Name + "=" + cookie(subscriptionFixtureUser).Value}, {foreign, cookie(foreign).Name + "=" + cookie(foreign).Value}}
		payload, e := json.Marshal(buyers)
		if e != nil {
			t.Fatal(e)
		}
		harness, e := filepath.Abs("../../../apps/web/e2e/store-subscription-notice-real.mjs")
		if e != nil {
			t.Fatal(e)
		}
		runCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
		cmd := execCommand.CommandContext(runCtx, "node", harness)
		cmd.Env = append(os.Environ(), "APGIC_STORE_NOTICE_TEST_ORIGIN="+server.URL, "APGIC_STORE_NOTICE_TEST_BUYERS="+string(payload))
		output, e := cmd.CombinedOutput()
		if e != nil {
			t.Fatalf("real store notice journey: %v %s", e, output)
		}
		t.Logf("%s", output)
	}
	// An unsigned database-only observation is deliberately not treated as an
	// authenticated connector notice, even though legacy lifecycle state remains.
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	applied, _, err := applyFixtureSubscription(ctx, tx, id(), id(), "legacy-tx", ref, subscriptionFixtureUser, 5, "REVOCATION", nil, nil, "legacy-evidence", nil, when.Add(time.Minute))
	if err != nil || !applied {
		t.Fatalf("legacy fixture %v", err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	state("REVOKED", "", false)
	diagnose("REVOKED", "LEGACY_LOCAL_RECORD", "6", "5", 4, 2)
	historical := read(subscriptionFixtureUser, "", 200).Items[0].ObservationHistory
	if historical == nil || len(historical.Items) != 4 {
		t.Fatalf("unsigned event corrupted signed history %+v", historical)
	}
	for _, row := range historical.Items {
		if row.Current {
			t.Fatalf("historic signed observation presented current after unsigned event %+v", row)
		}
	}
	if count("SELECT count(*) FROM notification_intents WHERE store_lifecycle_event_id IS NOT NULL") != 4 {
		t.Fatal("unsigned lifecycle created notice")
	}
	// Bound the user projection while retaining immutable older evidence.
	when = when.Add(time.Minute) // follow the final legacy observation monotonically
	for i := 7; i <= 17; i++ {
		if !strings.Contains(post(envelope(uint64(i), int64(i-1), commerce.StoreEventRevocation, original, ref, id()), 200), `"lifecycle_applied":true`) {
			t.Fatal("valid signed follow-up not applied")
		}
	}
	bounded := read(subscriptionFixtureUser, "", 200).Items[0].ObservationHistory
	if bounded == nil || !bounded.Truncated || len(bounded.Items) != 10 || !bounded.Items[0].Current {
		t.Fatalf("unbounded/missing history %+v", bounded)
	}
	seen := map[string]bool{}
	for i, row := range bounded.Items {
		if seen[row.EventID] || row.Current != (i == 0) || row.StateAfter != "REVOKED" {
			t.Fatalf("wrong bounded row %+v", row)
		}
		seen[row.EventID] = true
	}
	if count("SELECT count(*) FROM notification_intents WHERE store_lifecycle_event_id IS NOT NULL") != 15 {
		t.Fatal("history limit lost evidence")
	}
	if count("SELECT count(*) FROM ledger_entries") != ledgerBefore || count("SELECT count(*) FROM payment_attempts") != attemptsBefore {
		t.Fatal("history changed financial state")
	}
	diagnose("REVOKED", "SIGNED_NONFINANCIAL_OBSERVATION", "17", "16", 15, 2)
	observationPage := func(actor, entitlement, after, expected string, want int) commerce.StoreSubscriptionObservationPage {
		t.Helper()
		path := "https://localhost/v1/finance/subscriptions/" + entitlement + "/observations?limit=10"
		if after != "" {
			path += "&after=" + after
		}
		req := httptest.NewRequest(http.MethodGet, path, nil)
		if actor != "" {
			req.AddCookie(cookie(actor))
		}
		req.Header.Set("X-Subscription-Identity", expected)
		w := httptest.NewRecorder()
		api.ServeHTTP(w, req)
		if w.Code != want || !strings.Contains(w.Header().Get("Cache-Control"), "no-store") {
			t.Fatalf("observation page %d want %d %s", w.Code, want, w.Body.String())
		}
		var page commerce.StoreSubscriptionObservationPage
		if want == 200 {
			if e := json.Unmarshal(w.Body.Bytes(), &page); e != nil {
				t.Fatal(e)
			}
		}
		return page
	}
	firstPage := observationPage(subscriptionFixtureUser, subscriptionFixtureEntitlement, "", subscriptionFixtureUser, 200)
	if len(firstPage.Items) != 10 || firstPage.NextCursor == "" || !firstPage.Items[0].Current || firstPage.IdentityID != subscriptionFixtureUser || firstPage.EntitlementID != subscriptionFixtureEntitlement {
		t.Fatalf("first exact history %+v", firstPage)
	}
	secondPage := observationPage(subscriptionFixtureUser, subscriptionFixtureEntitlement, firstPage.NextCursor, subscriptionFixtureUser, 200)
	if len(secondPage.Items) != 5 || secondPage.NextCursor != "" || secondPage.Items[0].Current || secondPage.Items[4].StateAfter != "GRACE" {
		t.Fatalf("second exact history %+v", secondPage)
	}
	for _, row := range secondPage.Items {
		if seen[row.EventID] || row.Current {
			t.Fatalf("duplicate/current history %+v", row)
		}
	}
	observationPage(foreign, subscriptionFixtureEntitlement, "", foreign, 404)
	observationPage(subscriptionFixtureUser, subscriptionFixtureEntitlement, id(), subscriptionFixtureUser, 404)
	observationPage(subscriptionFixtureUser, subscriptionFixtureEntitlement, "", foreign, 403)
	observationPage("", subscriptionFixtureEntitlement, "", "", 401)
	if os.Getenv("APGIC_RUN_STORE_SUPPORT_BROWSER") == "1" {
		if err = store.SetPlatformAdminGrant(ctx, admin, "ci-operator", "subscription support exact", false); err != nil {
			t.Fatal(err)
		}
		runStoreSupportBrowser(t, store, admin, subscriptionFixtureUser, foreign, subscriptionFixtureEntitlement)
	}
	// Owner account restriction and deletion fence the private history.
	exec(`INSERT INTO platform_account_restrictions(identity_id,restricted_by) VALUES($1::uuid,$2::uuid)`, foreign, admin)
	read(foreign, "", 401) // canonical signed session is revoked before storage
	observationPage(foreign, subscriptionFixtureEntitlement, "", foreign, 401)
	if _, e := store.ReadStoreSubscriptionObservationPage(ctx, foreign, subscriptionFixtureEntitlement, "", 10); !errors.Is(e, commerce.ErrSubscriptionHistoryForbidden) {
		t.Fatalf("restricted storage fence: %v", e)
	}
	receipt, e := store.SubmitAccountDeletionRequest(ctx, subscriptionFixtureUser, "WEB")
	if e != nil || receipt.State != "REQUESTED" {
		t.Fatalf("deletion request %+v %v", receipt, e)
	}
	ownerSession := cookie(subscriptionFixtureUser)
	deleteRef := fmt.Sprintf("session:%x", sha256.Sum256([]byte(ownerSession.Value)))
	if receipt, e = store.ConfirmAccountDeletionFromSession(ctx, subscriptionFixtureUser, deleteRef); e != nil || receipt.State != "IDENTITY_RECONFIRMED" {
		t.Fatalf("deletion confirm %+v %v", receipt, e)
	}
	read(subscriptionFixtureUser, "", 401)
	observationPage(subscriptionFixtureUser, subscriptionFixtureEntitlement, "", subscriptionFixtureUser, 401)
	if _, e := store.ReadStoreSubscriptionHistory(ctx, subscriptionFixtureUser, "", 20); !errors.Is(e, commerce.ErrSubscriptionHistoryForbidden) {
		t.Fatalf("deleted owner history storage fence: %v", e)
	}

	if _, e := store.ReadStoreSubscriptionObservationPage(ctx, subscriptionFixtureUser, subscriptionFixtureEntitlement, "", 10); !errors.Is(e, commerce.ErrSubscriptionHistoryForbidden) {
		t.Fatalf("deleted storage fence: %v", e)
	}
	if e = store.RevokeFinanceMFA(ctx, operatorID, "synthetic/approval", "support factor revoke", time.Now().UTC()); e != nil {
		t.Fatal(e)
	}
	opRead(subscriptionFixtureEntitlement, operatorID, 428, operator.session, operator.step)
	if e = store.RevokeFinanceOperator(ctx, operator.grant, "synthetic/approval", "support role revoke", time.Now().UTC()); e != nil {
		t.Fatal(e)
	}
	opRead(subscriptionFixtureEntitlement, operatorID, 403, operator.session, operator.step)

}
