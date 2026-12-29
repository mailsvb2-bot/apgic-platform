package runtimepostgres

import (
	"context"
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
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

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/connector"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/finance"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/httpapi"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/persistentid"
)

// Dedicated isolated synthetic fixture. No worker, network provider, bank,
// purchase, payout or external messaging is activated.
func TestSignedSpecialistFinanceHistoryJourney(t *testing.T) {
	dsn := os.Getenv("APGIC_SPECIALIST_FINANCE_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("isolated migrated finance fixture required")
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
	fixture, e := os.ReadFile(filepath.Join("..", "..", "migrations", "ci_r4_finance_fixture.sql"))
	if e != nil {
		t.Fatal(e)
	}
	tx, e := store.db.BeginTx(ctx, nil)
	if e != nil {
		t.Fatal(e)
	}
	defer tx.Rollback()
	mustExec(t, tx, `INSERT INTO connector_instances(id,capability_class,provider_kind,status,config_ref)
 VALUES('00000000-0000-0000-0000-00000000c001','COMMUNICATION_PROVIDER','CI_COMMUNICATION_A','ACTIVE','secret://ci/communication-a')`)
	mustExec(t, tx, strings.ReplaceAll(string(fixture), "ci-b/attempt-r4", "tbank/CI-terminal/000123"))
	mustExec(t, tx, financeTestCommissionRule)
	mustExec(t, tx, financeTestProviderProfile)
	mustExec(t, tx, "UPDATE connector_instances SET provider_kind='TBANK' WHERE id='"+financeTestProviderB+"'::uuid")
	mustExec(t, tx, "INSERT INTO bank_deal_bindings(payment_attempt_id,provider_config_id,deal_id) VALUES ('00000000-0000-0000-0000-0000000f4470','00000000-0000-0000-0000-00000000d102','456')")
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	pub, priv, e := ed25519.GenerateKey(nil)
	if e != nil {
		t.Fatal(e)
	}
	sessionKey := []byte(strings.Repeat("f", 48))
	api := httpapi.New(httpapi.Options{Finance: store, ProviderWebhookKeys: connectorWebhookKeyMap{financeTestProviderB + "/finance-history-test": pub}, ClientSessionKey: sessionKey, ClientPersonal: store, AccountDeletionIntake: store})
	cookie := func(actor string) *http.Cookie {
		payload := base64.RawURLEncoding.EncodeToString([]byte(actor + "|" + id() + "|" + strconv.FormatInt(time.Now().Add(time.Hour).Unix(), 10)))
		data := "v2." + payload
		mac := hmac.New(sha256.New, sessionKey)
		_, _ = mac.Write([]byte(data))
		return &http.Cookie{Name: "__Host-apgic_session", Value: data + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))}
	}
	read := func(actor, query string, want int) finance.SpecialistHistory {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "https://localhost/v1/finance/specialist/orders"+query, nil)
		if actor != "" {
			req.AddCookie(cookie(actor))
		}
		rec := httptest.NewRecorder()
		api.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Fatalf("history status=%d want=%d: %s", rec.Code, want, rec.Body.String())
		}
		if rec.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("cacheable finance response")
		}
		var page finance.SpecialistHistory
		if want == 200 {
			if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil || page.IdentityID != actor {
				t.Fatalf("incorrect owner %s %v", rec.Body.String(), err)
			}
			if strings.Contains(rec.Body.String(), "CI-terminal") || strings.Contains(rec.Body.String(), "bank/settled") || strings.Contains(rec.Body.String(), "identity/specialist-r4") {
				t.Fatal("private provider details exposed")
			}
		}
		return page
	}
	reportFrom := time.Now().UTC().AddDate(0, 0, -1).Format(time.DateOnly)
	reportUntil := time.Now().UTC().AddDate(0, 0, 2).Format(time.DateOnly)
	report := func(actor, expected, from, until string, want int) finance.SpecialistReport {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "https://localhost/v1/finance/specialist/report?from="+from+"&until="+until, nil)
		if actor != "" {
			req.AddCookie(cookie(actor))
		}
		if expected != "" {
			req.Header.Set("X-Finance-Identity", expected)
		}
		rec := httptest.NewRecorder()
		api.ServeHTTP(rec, req)
		if rec.Code != want || rec.Header().Get("Cache-Control") != "private, no-store" {
			t.Fatalf("report status %d want %d %s", rec.Code, want, rec.Body.String())
		}
		var page finance.SpecialistReport
		if want == 200 {
			if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil || page.IdentityID != actor || page.FromDate != from || page.UntilDate != until || page.Scope != "SPECIALIST_CONSULTATIONS" || page.ObservedAt.IsZero() {
				t.Fatalf("report scope %v %s", err, rec.Body.String())
			}
			for _, forbidden := range []string{"CI-terminal", "bank/settled", "identity/specialist-r4", financeTestClientID} {
				if actor != financeTestClientID && strings.Contains(rec.Body.String(), forbidden) {
					t.Fatal("report leaked provider or buyer private evidence")
				}
			}
		}
		return page
	}
	report("", "", reportFrom, reportUntil, 401)
	report(financeTestSpecialistID, financeTestClientID, reportFrom, reportUntil, 403)
	report(financeTestSpecialistID, financeTestSpecialistID, reportUntil, reportFrom, 400)
	for _, item := range report(financeTestClientID, financeTestClientID, reportFrom, reportUntil, 200).Items {
		if item.Status.OrderID == financeTestOrderID {
			t.Fatal("foreign report disclosed seller order")
		}
	}
	outside := report(financeTestSpecialistID, financeTestSpecialistID, time.Now().UTC().AddDate(0, 0, 3).Format(time.DateOnly), time.Now().UTC().AddDate(0, 0, 4).Format(time.DateOnly), 200)
	if len(outside.Items) != 0 {
		t.Fatal("report ignored immutable order date bound")
	}
	state := func(settlement, payout string, paidAt *time.Time) finance.SpecialistHistoryItem {
		t.Helper()
		page := read(financeTestSpecialistID, "", 200)
		for _, item := range page.Items {
			if item.Status.OrderID == financeTestOrderID {
				if item.Status.SettlementStatus != settlement || item.Status.PayoutStatus != payout || (item.SettlementConfirmedAt != nil) != (settlement == "PROVIDER_SETTLED") || (item.PayoutConfirmedAt != nil) != (paidAt != nil) {
					t.Fatalf("state %+v %+v", item, *item.Status)
				}
				if paidAt != nil && !item.PayoutConfirmedAt.Equal(*paidAt) {
					t.Fatalf("wrong payout time %v wanted %v", item.PayoutConfirmedAt, paidAt)
				}
				reportPage := report(financeTestSpecialistID, financeTestSpecialistID, reportFrom, reportUntil, 200)
				found := false
				for _, row := range reportPage.Items {
					if row.Status.OrderID == item.Status.OrderID {
						a, _ := json.Marshal(row)
						b, _ := json.Marshal(item)
						if string(a) != string(b) {
							t.Fatalf("canonical report diverged from history %s %s", a, b)
						}
						found = true
					}
				}
				if !found {
					t.Fatal("report omitted known immutable order")
				}
				return item
			}
		}
		t.Fatal("owner order not found")
		return finance.SpecialistHistoryItem{}
	}
	mismatch := httptest.NewRequest(http.MethodGet, "https://localhost/v1/finance/specialist/orders", nil)
	mismatch.AddCookie(cookie(financeTestSpecialistID))
	mismatch.Header.Set("X-Finance-Identity", financeTestClientID)
	mismatchReply := httptest.NewRecorder()
	api.ServeHTTP(mismatchReply, mismatch)
	if mismatchReply.Code != 403 {
		t.Fatalf("identity mismatch disclosed history: %d %s", mismatchReply.Code, mismatchReply.Body)
	}
	read("", "", 401)
	read(financeTestClientID, "?after="+financeTestOrderID, 404)
	for _, item := range read(financeTestClientID, "", 200).Items {
		if item.Status.OrderID == financeTestOrderID {
			t.Fatal("buyer saw specialist sale")
		}
	}
	assertNotices := func(item finance.SpecialistHistoryItem, want ...string) {
		t.Helper()
		actual := make(map[string]bool)
		for _, n := range item.Notices {
			if n.ID == "" || n.CreatedAt.IsZero() || n.DeliveryStatus != "TRANSPORT_NOT_CONFIGURED" || actual[n.Purpose] {
				t.Fatalf("unverified or duplicate finance notice: %+v", n)
			}
			actual[n.Purpose] = true
		}
		if len(actual) != len(want) {
			t.Fatalf("notices=%v want=%v", actual, want)
		}
		for _, purpose := range want {
			if !actual[purpose] {
				t.Fatalf("missing notice=%s", purpose)
			}
		}
	}
	assertNotices(state("NOT_INSTRUCTED", "NOT_ELIGIBLE", nil))
	result, e := store.SettleOrder(ctx, financeTestOrderID)
	if e != nil || result.Status != "INSTRUCTED" {
		t.Fatalf("settle %v %+v", e, result)
	}
	state("INSTRUCTED", "AWAITING_PROVIDER_ELIGIBILITY", nil)
	var sequence uint64
	signed := func(payload FinanceEvidencePayload, valid bool, want int) time.Time {
		t.Helper()
		at := time.Now().UTC().Truncate(time.Microsecond)
		raw, e := json.Marshal(payload)
		if e != nil {
			t.Fatal(e)
		}
		unsigned := connectorWebhookSigningPayload{ConnectorInstanceID: financeTestProviderB, ExternalEventID: id(), StreamID: "specialist-finance-history-test", Sequence: sequence + 1, KeyID: "finance-history-test", OccurredAt: at, Payload: raw}
		message, e := json.Marshal(unsigned)
		if e != nil {
			t.Fatal(e)
		}
		signature := ed25519.Sign(priv, message)
		if !valid {
			signature[0] ^= 1
		}
		envelope := connector.WebhookEnvelope{ConnectorInstanceID: unsigned.ConnectorInstanceID, ExternalEventID: unsigned.ExternalEventID, StreamID: unsigned.StreamID, Sequence: unsigned.Sequence, KeyID: unsigned.KeyID, OccurredAt: at, Payload: raw, Signature: base64.StdEncoding.EncodeToString(signature)}
		body, e := json.Marshal(envelope)
		if e != nil {
			t.Fatal(e)
		}
		req := httptest.NewRequest(http.MethodPost, "https://localhost/v1/finance-provider-webhooks", strings.NewReader(string(body)))
		rec := httptest.NewRecorder()
		api.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Fatalf("post %s status=%d want=%d: %s", payload.EvidenceKind, rec.Code, want, rec.Body.String())
		}
		if want == 200 {
			sequence++
		}
		return at
	}
	settle := FinanceEvidencePayload{EvidenceKind: "SETTLEMENT_EXECUTED", SettlementInstructionID: result.SettlementInstructionID, ProviderReference: "bank/settled", GrossAmountMinor: 20000, Currency: "RUB"}
	signed(settle, false, 401)
	assertNotices(state("INSTRUCTED", "AWAITING_PROVIDER_ELIGIBILITY", nil))
	settledAt := signed(settle, true, 200)
	if item := state("PROVIDER_SETTLED", "AWAITING_PROVIDER_ELIGIBILITY", nil); !item.SettlementConfirmedAt.Equal(settledAt) {
		t.Fatal("wrong settlement date")
	} else {
		assertNotices(item, "FINANCE_SETTLEMENT_CONFIRMED_SPECIALIST")
	}
	eligible := true
	signed(FinanceEvidencePayload{EvidenceKind: "PAYOUT_ELIGIBILITY", SettlementInstructionID: result.SettlementInstructionID, ProviderReference: "bank/eligible", PayoutEligible: &eligible, ComplianceEvidenceRef: "bank/kyc", Currency: "RUB"}, true, 200)
	var decisionID string
	if err = store.db.QueryRowContext(ctx, "SELECT id::text FROM finance_verified_payout_authorizations WHERE settlement_instruction_id=$1::uuid", result.SettlementInstructionID).Scan(&decisionID); err != nil {
		t.Fatal(err)
	}
	accepted := FinanceEvidencePayload{EvidenceKind: "PAYOUT_ACCEPTED", SettlementInstructionID: result.SettlementInstructionID, ProviderReference: "789", GrossAmountMinor: 18000, Currency: "RUB", BankPayoutDecisionID: decisionID, BankDealID: "456", BankOrderID: decisionID, BankPaymentID: "789", BankStatus: "CHECKED", BankObservationSource: "INIT"}
	final := accepted
	final.EvidenceKind, final.BankStatus, final.BankObservationSource = "PAYOUT_EXECUTED", "COMPLETED", "GET_STATE"
	signed(final, true, 409)
	signed(accepted, true, 200)
	assertNotices(state("PROVIDER_SETTLED", "INSTRUCTED", nil), "FINANCE_SETTLEMENT_CONFIRMED_SPECIALIST")
	wrong := final
	wrong.GrossAmountMinor = 17999
	signed(wrong, true, 409)
	paidAt := signed(final, true, 200)
	paidItem := state("PROVIDER_SETTLED", "PROVIDER_PAID_OUT", &paidAt)
	assertNotices(paidItem, "FINANCE_SETTLEMENT_CONFIRMED_SPECIALIST", "FINANCE_PAYOUT_CONFIRMED_SPECIALIST")
	// Fresh receipt identity for the same provider fact must not duplicate
	// the already committed internal settlement notice.
	signed(settle, true, 200)
	assertNotices(state("PROVIDER_SETTLED", "PROVIDER_PAID_OUT", &paidAt), "FINANCE_SETTLEMENT_CONFIRMED_SPECIALIST", "FINANCE_PAYOUT_CONFIRMED_SPECIALIST")
	var noticeCount int
	if err := store.db.QueryRowContext(ctx, `SELECT count(*) FROM notification_intents WHERE finance_evidence_id IS NOT NULL AND recipient_identity_id=$1::uuid`, financeTestSpecialistID).Scan(&noticeCount); err != nil || noticeCount != 2 {
		t.Fatalf("committed notice count %d %v", noticeCount, err)
	}
	// No provider dispatch can be created even if a future worker tries.
	if _, err := store.db.ExecContext(ctx, `INSERT INTO notification_deliveries(id,intent_id,channel,endpoint_ref,provider_instance_id,delivery_idempotency_key,state,created_at,updated_at)
      VALUES(gen_random_uuid(),$1::uuid,'EMAIL','synthetic', $2::uuid,'finance-test-closed','PENDING',now(),now())`, paidItem.Notices[0].ID, financeTestProviderB); err == nil || !strings.Contains(err.Error(), "specialist finance notification transport is not configured") {
		t.Fatalf("transport was not closed: %v", err)
	}
	// Signed API and native/Web same-source proof performed before/after conflict.
	browser := func(want string) {
		t.Helper()
		if os.Getenv("APGIC_RUN_SPECIALIST_FINANCE_BROWSER") != "1" {
			return
		}
		server := httptest.NewServer(api)
		defer server.Close()
		type person struct {
			Identity string `json:"identity"`
			Cookie   string `json:"cookie"`
		}
		people := []person{}
		for _, actor := range []string{financeTestSpecialistID, financeTestClientID} {
			c := cookie(actor)
			people = append(people, person{actor, c.Name + "=" + c.Value})
		}
		raw, e := json.Marshal(people)
		if e != nil {
			t.Fatal(e)
		}
		harness, e := filepath.Abs("../../../apps/web/e2e/specialist-finance-history-real.mjs")
		if e != nil {
			t.Fatal(e)
		}
		runCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
		cmd := execCommand.CommandContext(runCtx, "node", harness)
		cmd.Env = append(os.Environ(), "APGIC_SPECIALIST_HISTORY_TEST_ORIGIN="+server.URL, "APGIC_SPECIALIST_HISTORY_TEST_PEOPLE="+string(raw), "APGIC_SPECIALIST_HISTORY_EXPECTED="+want, "APGIC_SPECIALIST_REPORT_FROM="+reportFrom, "APGIC_SPECIALIST_REPORT_UNTIL="+reportUntil)
		output, e := cmd.CombinedOutput()
		if e != nil {
			t.Fatalf("real specialist history %v %s", e, output)
		}
		t.Logf("%s", output)
	}
	browser("PROVIDER_PAID_OUT")
	proveDiscrepancyQueueJourney(t, store, result.SettlementInstructionID, signed)
	rejection := final
	rejection.EvidenceKind, rejection.BankStatus = "PAYOUT_FAILED", "REJECTED"
	signed(rejection, true, 200)
	item := state("PROVIDER_SETTLED", "BLOCKED", nil)
	if item.Status.PayoutReasonCode != "PAYOUT_BANK_FINAL_STATUS_CONFLICT" {
		t.Fatalf("conflict not exposed: %+v", item.Status)
	}
	assertNotices(item, "FINANCE_SETTLEMENT_CONFIRMED_SPECIALIST", "FINANCE_PAYOUT_REVIEW_SPECIALIST")
	if err := store.db.QueryRowContext(ctx, `SELECT count(*) FROM notification_intents WHERE finance_evidence_id IS NOT NULL AND recipient_identity_id=$1::uuid`, financeTestSpecialistID).Scan(&noticeCount); err != nil || noticeCount != 3 {
		t.Fatalf("historical notice count %d %v", noticeCount, err)
	}
	admin := id()
	if _, err := store.db.ExecContext(ctx, "INSERT INTO identities(id) VALUES($1::uuid)", admin); err != nil {
		t.Fatal(err)
	}
	if _, err := store.PlatformAdminRecords(ctx, admin, "notifications", ""); err == nil {
		t.Fatal("ungranted admin read")
	}
	if err := store.SetPlatformAdminGrant(ctx, admin, "ci-operator", "synthetic-finance-notice", false); err != nil {
		t.Fatal(err)
	}
	records, err := store.PlatformAdminRecords(ctx, admin, "notifications", "")
	if err != nil {
		t.Fatal(err)
	}
	var adminPage struct {
		Items []struct {
			ID     string `json:"id"`
			Status string `json:"status"`
			Action string `json:"action"`
		} `json:"items"`
	}
	if err = json.Unmarshal(records, &adminPage); err != nil {
		t.Fatal(err)
	}
	adminStatuses := map[string]string{}
	for _, row := range adminPage.Items {
		adminStatuses[row.Action] = row.Status
	}
	if adminStatuses["FINANCE_PAYOUT_CONFIRMED_SPECIALIST"] != "SUPPRESSED_STALE" || adminStatuses["FINANCE_PAYOUT_REVIEW_SPECIALIST"] != "TRANSPORT_NOT_CONFIGURED" || adminStatuses["FINANCE_SETTLEMENT_CONFIRMED_SPECIALIST"] != "TRANSPORT_NOT_CONFIGURED" {
		t.Fatalf("unreliable admin projection: %s", records)
	}
	browser("BLOCKED")
	// A revoked account cannot retrieve either page or known order cursor.
	if _, e := store.db.ExecContext(ctx, "INSERT INTO platform_account_restrictions(identity_id,restricted_by) VALUES($1::uuid,$2::uuid)", financeTestSpecialistID, financeTestClientID); e != nil {
		t.Fatal(e)
	}
	// Session authority rejects restricted actors at ingress; the owner
	// independently refuses the read even when invoked by another trusted caller.
	read(financeTestSpecialistID, "", 401)
	read(financeTestSpecialistID, "?after="+financeTestOrderID, 401)
	report(financeTestSpecialistID, financeTestSpecialistID, reportFrom, reportUntil, 401)
	if _, err := store.ReadSpecialistFinanceHistory(ctx, financeTestSpecialistID, "", 20); !errors.Is(err, finance.ErrHistoryDenied) {
		t.Fatalf("restricted repository read %v", err)
	}
}
