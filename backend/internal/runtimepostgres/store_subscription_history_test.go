package runtimepostgres

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/commerce"
)

const subscriptionFixtureEntitlement = "00000000-0000-0000-0000-00000000a902"
const subscriptionFixtureUser = "00000000-0000-0000-0000-00000000b003"
const subscriptionFixtureProvider = "00000000-0000-0000-0000-00000000a601"
const subscriptionFixtureRef = "subscription-ci-1"

func readFixtureSubscription(t *testing.T, ctx context.Context, tx *sql.Tx, want string, allowed bool) {
	t.Helper()
	page, err := readStoreSubscriptionHistoryTx(ctx, tx, subscriptionFixtureUser, "", 20)
	if err != nil {
		t.Fatal(err)
	}
	if page.IdentityID != subscriptionFixtureUser {
		t.Fatal("subscription history owner missing or changed")
	}
	var found bool
	for _, item := range page.Items {
		if item.EntitlementID != subscriptionFixtureEntitlement {
			continue
		}
		found = true
		if item.AccessState != want || item.AccessAllowed != allowed || item.PeriodEndKnown || item.Management.BillingCancelledByAPGIC ||
			item.Management.ManagementTarget != "https://apps.apple.com/account/subscriptions" {
			t.Fatalf("subscription state/billing evidence mismatch: %+v", item)
		}
	}
	if !found {
		t.Fatal("subscription history missing canonical purchase")
	}
	var academyAllowed bool
	if err = tx.QueryRowContext(ctx, "SELECT academy_entitlement_is_active($1::uuid)", subscriptionFixtureEntitlement).Scan(&academyAllowed); err != nil || academyAllowed != allowed {
		t.Fatalf("shared learning gate differs from effective subscription: %t %v", academyAllowed, err)
	}
}

func applyFixtureSubscription(ctx context.Context, tx *sql.Tx, event, effect, external, ref, user string, seq int, kind string, amount any, currency any, evidence string, ledger any, when time.Time) (bool, string, error) {
	var applied bool
	var reason string
	err := tx.QueryRowContext(ctx, `SELECT applied,reason_code FROM apgic_apply_store_lifecycle_event(
 $1::uuid,$2::uuid,$3::uuid,$4,$5,$6,$7::uuid,$8::uuid,$9,$10,$11,$12,$13,$14::uuid,$15)`,
		event, effect, subscriptionFixtureProvider, "test/"+event, external, ref, user, subscriptionFixtureEntitlement, seq, kind, amount, currency, evidence, ledger, when).Scan(&applied, &reason)
	return applied, reason, err
}

func TestStoreSubscriptionOwnerLifecycleExpiryAndReplay(t *testing.T) {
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
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	readFixtureSubscription(t, ctx, tx, "REVOKED", false)
	// Prove the existing owner gate in the same actual PostgreSQL transaction,
	// without mutating or reopening a committed account deletion. The positive
	// receipt below is the original owner/entitlement after fixture rollback.
	if _, err = tx.ExecContext(ctx, "SAVEPOINT subscription_owner_deletion"); err != nil {
		t.Fatal(err)
	}
	const deletion = "00000000-0000-0000-0000-0000000f4e90"
	if _, err = tx.ExecContext(ctx, `INSERT INTO delete_account_requests(id,identity_id,source_surface,state,created_at,updated_at)
	 VALUES($1::uuid,$2::uuid,'IOS','REQUESTED',now(),now())`, deletion, subscriptionFixtureUser); err != nil {
		t.Fatal(err)
	}
	readFixtureSubscription(t, ctx, tx, "REVOKED", false)
	if _, err = tx.ExecContext(ctx, `UPDATE delete_account_requests SET state='IDENTITY_RECONFIRMED',reconfirmed_at=now(),
	 reconfirmation_method='VERIFIED_TOTP',reconfirmation_session_ref='session:ci-verified-factor-evidence',
	 updated_at=now()+interval '1 second' WHERE id=$1::uuid`, deletion); err != nil {
		t.Fatal(err)
	}
	if _, err = readStoreSubscriptionHistoryTx(ctx, tx, subscriptionFixtureUser, "", 20); !errors.Is(err, commerce.ErrSubscriptionHistoryForbidden) {
		t.Fatalf("reconfirmed deletion exposed private subscription history: %v", err)
	}
	if _, err = tx.ExecContext(ctx, "ROLLBACK TO SAVEPOINT subscription_owner_deletion"); err != nil {
		t.Fatal(err)
	}
	if _, err = tx.ExecContext(ctx, "RELEASE SAVEPOINT subscription_owner_deletion"); err != nil {
		t.Fatal(err)
	}
	readFixtureSubscription(t, ctx, tx, "REVOKED", false)

	other, err := readStoreSubscriptionHistoryTx(ctx, tx, financeTestClientID, "", 20)
	if err != nil {
		t.Fatal(err)
	}
	if other.IdentityID != financeTestClientID {
		t.Fatal("empty or foreign account page lost owner identity")
	}
	for _, item := range other.Items {
		if item.EntitlementID == subscriptionFixtureEntitlement {
			t.Fatal("foreign subscription exposed")
		}
	}
	if _, err = readStoreSubscriptionHistoryTx(ctx, tx, financeTestClientID, subscriptionFixtureEntitlement, 20); !errors.Is(err, commerce.ErrSubscriptionHistoryCursor) {
		t.Fatalf("foreign cursor: %v", err)
	}
	var at time.Time
	if err = tx.QueryRowContext(ctx, "SELECT updated_at+interval '1 minute' FROM store_subscription_projections WHERE entitlement_id=$1", subscriptionFixtureEntitlement).Scan(&at); err != nil {
		t.Fatal(err)
	}
	const ledger = "00000000-0000-0000-0000-0000000f4e81"
	if _, err = tx.ExecContext(ctx, `INSERT INTO ledger_entries(id,debit_account_ref,credit_account_ref,amount_minor,currency,provider_evidence_ref,economic_event_ref,correlation_id,occurred_at)
 VALUES($1,'external-store-provider/payer','identity/specialist-store-ci',10000,'RUB','store-evidence/ci-subscription-renewal','store-renewal/ci-subscription-proof','corr-subscription-proof',$2)`, ledger, at); err != nil {
		t.Fatal(err)
	}
	event := "00000000-0000-0000-0000-0000000f4e01"
	effect := "00000000-0000-0000-0000-0000000f4e02"
	apply := func(event, effect, ext, kind string, seq int, amount, currency any, evidence string, ledger any, when time.Time) {
		t.Helper()
		ok, reason, err := applyFixtureSubscription(ctx, tx, event, effect, ext, subscriptionFixtureRef, subscriptionFixtureUser, seq, kind, amount, currency, evidence, ledger, when)
		if err != nil || !ok || reason != "STORE_EVENT_APPLIED" {
			t.Fatalf("apply %s %t %s %v", kind, ok, reason, err)
		}
	}
	var initialLedger, initialExternal, initialEvidence, initialCurrency string
	var initialAmount int64
	if err = tx.QueryRowContext(ctx, `SELECT v.ledger_entry_id::text,v.external_transaction_id,l.provider_evidence_ref,l.amount_minor,l.currency
 FROM store_entitlements t JOIN store_transaction_verifications v ON v.id=t.verification_id JOIN ledger_entries l ON l.id=v.ledger_entry_id
 WHERE t.id=$1`, subscriptionFixtureEntitlement).Scan(&initialLedger, &initialExternal, &initialEvidence, &initialAmount, &initialCurrency); err != nil {
		t.Fatal(err)
	}
	withSavepointExpectError(t, tx, func() error {
		_, _, err := applyFixtureSubscription(ctx, tx, event, effect, initialExternal, subscriptionFixtureRef, subscriptionFixtureUser, 5, "RENEWAL", initialAmount, initialCurrency, initialEvidence, initialLedger, at)
		return err
	})

	apply(event, effect, "ci-subscription-renewal", "RENEWAL", 5, 10000, "RUB", "store-evidence/ci-subscription-renewal", ledger, at)
	readFixtureSubscription(t, ctx, tx, "ACTIVE", true)
	ok, reason, err := applyFixtureSubscription(ctx, tx, event, effect, "ci-subscription-renewal", subscriptionFixtureRef, subscriptionFixtureUser, 5, "RENEWAL", 10000, "RUB", "store-evidence/ci-subscription-renewal", ledger, at)
	if err != nil || ok || reason != "STORE_EVENT_DUPLICATE" {
		t.Fatalf("duplicate %t %s %v", ok, reason, err)
	}
	withSavepointExpectError(t, tx, func() error {
		_, _, err := applyFixtureSubscription(ctx, tx, event, effect, "ci-conflicting-transaction", subscriptionFixtureRef, subscriptionFixtureUser, 5, "RENEWAL", 10000, "RUB", "store-evidence/ci-subscription-renewal", ledger, at)
		return err
	})
	withSavepointExpectError(t, tx, func() error {
		_, _, err := applyFixtureSubscription(ctx, tx, "00000000-0000-0000-0000-0000000f4e03", "00000000-0000-0000-0000-0000000f4e04", "ci-second-tx", subscriptionFixtureRef, subscriptionFixtureUser, 6, "RENEWAL", 10000, "RUB", "store-evidence/ci-subscription-renewal", ledger, at.Add(time.Minute))
		return err
	})
	withSavepointExpectError(t, tx, func() error {
		_, _, err := applyFixtureSubscription(ctx, tx, "00000000-0000-0000-0000-0000000f4e03", "00000000-0000-0000-0000-0000000f4e04", "ci-subscription-renewal", "another-subscription", subscriptionFixtureUser, 6, "HOLD_STARTED", nil, nil, "store-evidence/ci-hold", nil, at.Add(time.Minute))
		return err
	})
	withSavepointExpectError(t, tx, func() error {
		_, _, err := applyFixtureSubscription(ctx, tx, "00000000-0000-0000-0000-0000000f4e03", "00000000-0000-0000-0000-0000000f4e04", "ci-subscription-renewal", subscriptionFixtureRef, financeTestClientID, 6, "HOLD_STARTED", nil, nil, "store-evidence/ci-hold", nil, at.Add(time.Minute))
		return err
	})
	apply("00000000-0000-0000-0000-0000000f4e03", "00000000-0000-0000-0000-0000000f4e04", "ci-subscription-renewal", "GRACE_STARTED", 6, nil, nil, "store-evidence/ci-grace", nil, at.Add(time.Minute))
	readFixtureSubscription(t, ctx, tx, "GRACE", true)
	apply("00000000-0000-0000-0000-0000000f4e05", "00000000-0000-0000-0000-0000000f4e06", "ci-subscription-renewal", "HOLD_STARTED", 7, nil, nil, "store-evidence/ci-hold", nil, at.Add(2*time.Minute))
	readFixtureSubscription(t, ctx, tx, "HOLD", false)
	apply("00000000-0000-0000-0000-0000000f4e07", "00000000-0000-0000-0000-0000000f4e08", "ci-subscription-renewal", "EXPIRED", 8, nil, nil, "store-evidence/ci-expired", nil, at.Add(3*time.Minute))
	readFixtureSubscription(t, ctx, tx, "EXPIRED", false)
	withSavepointExpectError(t, tx, func() error {
		_, _, err := applyFixtureSubscription(ctx, tx, "00000000-0000-0000-0000-0000000f4e09", "00000000-0000-0000-0000-0000000f4e10", "ci-subscription-renewal", subscriptionFixtureRef, subscriptionFixtureUser, 9, "GRACE_STARTED", nil, nil, "store-evidence/ci-invalid-reactivation", nil, at.Add(4*time.Minute))
		return err
	})

	// A stale event cannot reactivate expired service or create an effect.
	ok, reason, err = applyFixtureSubscription(ctx, tx, "00000000-0000-0000-0000-0000000f4e09", "00000000-0000-0000-0000-0000000f4e10", "ci-subscription-renewal", subscriptionFixtureRef, subscriptionFixtureUser, 7, "GRACE_STARTED", nil, nil, "store-evidence/ci-stale", nil, at.Add(2*time.Minute))
	if err != nil || ok || reason != "STORE_EVENT_STALE" {
		t.Fatalf("stale event %t %s %v", ok, reason, err)
	}
	readFixtureSubscription(t, ctx, tx, "EXPIRED", false)
}

func TestStoreSubscriptionConcurrentEventsAndRestart(t *testing.T) {
	url := os.Getenv("APGIC_FINANCE_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("isolated finance integration database not configured")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	c, err := Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	first, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Rollback()
	second, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Rollback()
	var when time.Time
	if err = first.QueryRowContext(ctx, "SELECT updated_at+interval '1 minute' FROM store_subscription_projections WHERE entitlement_id=$1", subscriptionFixtureEntitlement).Scan(&when); err != nil {
		t.Fatal(err)
	}
	ok, reason, err := applyFixtureSubscription(ctx, first, "00000000-0000-0000-0000-0000000f4e11", "00000000-0000-0000-0000-0000000f4e12", "ci-concurrent", subscriptionFixtureRef, subscriptionFixtureUser, 5, "REVOCATION", nil, nil, "store-evidence/ci-concurrent-revoke", nil, when)
	if err != nil || !ok || reason != "STORE_EVENT_APPLIED" {
		t.Fatalf("first worker %t %s %v", ok, reason, err)
	}
	type result struct {
		ok     bool
		reason string
		err    error
	}
	done := make(chan result, 1)
	go func() {
		ok, reason, err := applyFixtureSubscription(ctx, second, "00000000-0000-0000-0000-0000000f4e13", "00000000-0000-0000-0000-0000000f4e14", "ci-concurrent", subscriptionFixtureRef, subscriptionFixtureUser, 6, "REVOCATION", nil, nil, "store-evidence/ci-concurrent-revoke-2", nil, when.Add(time.Minute))
		done <- result{ok, reason, err}
	}()
	select {
	case got := <-done:
		t.Fatalf("concurrent subscription update was not fenced %+v", got)
	case <-time.After(100 * time.Millisecond):
	}
	if err = first.Rollback(); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-done:
		if got.err != nil || !got.ok || got.reason != "STORE_EVENT_APPLIED" {
			t.Fatalf("replacement worker %+v", got)
		}
	case <-ctx.Done():
		t.Fatal("subscription lease recovery timed out")
	}
	readFixtureSubscription(t, ctx, second, "REVOKED", false)
	if err = second.Rollback(); err != nil {
		t.Fatal(err)
	}
	// Subsequent process reads original durable verified state, not in-memory cache.
	reopened, err := Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	page, err := reopened.ReadStoreSubscriptionHistory(ctx, subscriptionFixtureUser, "", 20)
	if err != nil {
		t.Fatal(err)
	}
	if page.IdentityID != subscriptionFixtureUser {
		t.Fatal("reopened page owner mismatch")
	}
	found := false
	for _, item := range page.Items {
		if item.EntitlementID == subscriptionFixtureEntitlement {
			found = true
			if item.AccessState != "REVOKED" || item.AccessAllowed {
				t.Fatalf("uncommitted worker state leaked: %+v", item)
			}
		}
	}
	if !found {
		t.Fatal("durable original subscription missing on reopening")
	}
}
