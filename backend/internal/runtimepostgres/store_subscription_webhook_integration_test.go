package runtimepostgres

import (
	"context"
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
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
	api := httpapi.New(httpapi.Options{Finance: store, ProviderWebhookKeys: keys, ClientSessionKey: sessionKey, ClientPersonal: store, AccountDeletionIntake: store, Now: func() time.Time { return now }})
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
		if len(history.Items) != 1 || history.Items[0].AccessState != want || history.Items[0].AccessAllowed != allowed || history.Items[0].PeriodEndKnown || history.Items[0].Management.BillingCancelledByAPGIC {
			t.Fatalf("history %+v", history)
		}
		notice := history.Items[0].LifecycleNotice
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
	if count("SELECT count(*) FROM notification_intents WHERE store_lifecycle_event_id IS NOT NULL") != 3 {
		t.Fatal("expected one notice per applied signed observation")
	}
	if count("SELECT count(*) FROM ledger_entries") != ledgerBefore || count("SELECT count(*) FROM payment_attempts") != attemptsBefore {
		t.Fatal("nonfinancial observation created money effects")
	}
	if count(`SELECT count(*) FROM notification_deliveries d JOIN notification_intents n ON n.id=d.intent_id WHERE n.store_lifecycle_event_id IS NOT NULL`) != 0 {
		t.Fatal("unexpected external delivery")
	}
	var noticeID, lifecycleID string
	if err = store.db.QueryRowContext(ctx, `SELECT n.id::text,n.store_lifecycle_event_id::text FROM notification_intents n WHERE n.purpose='STORE_SUBSCRIPTION_EXPIRED'`).Scan(&noticeID, &lifecycleID); err != nil {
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
	operations, err := store.PlatformAdminOperations(ctx, admin, "")
	var stats struct {
		Counts map[string]int `json:"counts"`
	}
	if err != nil || json.Unmarshal(operations, &stats) != nil || stats.Counts["subscription_notices_transport_blocked"] != 3 {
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
	applied, _, err := applyFixtureSubscription(ctx, tx, id(), id(), "legacy-tx", ref, subscriptionFixtureUser, 4, "EXPIRED", nil, nil, "legacy-evidence", nil, when.Add(time.Minute))
	if err != nil || !applied {
		t.Fatalf("legacy fixture %v", err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	state("EXPIRED", "", false)
	if count("SELECT count(*) FROM notification_intents WHERE store_lifecycle_event_id IS NOT NULL") != 3 {
		t.Fatal("unsigned lifecycle created notice")
	}
}
