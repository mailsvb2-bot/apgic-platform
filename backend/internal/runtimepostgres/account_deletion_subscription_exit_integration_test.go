package runtimepostgres

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"
)

// The dedicated fixture database must contain the verified store purchase
// from ci_r2_mobile_store_invariants.sql, before its synthetic deletion rows.
func TestMobile021SubscriptionExitPostgres(t *testing.T) {
	url := os.Getenv("APGIC_SUBSCRIPTION_EXIT_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("dedicated store fixture database required")
	}
	ctx := context.Background()
	db, err := Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	owner := "00000000-0000-0000-0000-00000000b003"
	foreign := createDeletionOwner(t, db)
	const entitlement = "00000000-0000-0000-0000-00000000a902"
	const target = "https://apps.apple.com/account/subscriptions"

	// Resolve the fixture appointment through its existing transition guard.
	if _, err = db.db.ExecContext(ctx, `UPDATE bookings SET state='CANCELLED',updated_at=GREATEST(now(),updated_at)
		WHERE id='00000000-0000-0000-0000-00000000a301'`); err != nil {
		t.Fatal(err)
	}
	receipt, err := db.SubmitAccountDeletionRequest(ctx, owner, "ANDROID")
	if err != nil || len(receipt.SubscriptionExits) != 1 {
		t.Fatalf("receipt %+v: %v", receipt, err)
	}
	exit := receipt.SubscriptionExits[0]
	if exit.EntitlementID != entitlement || exit.ManagementTarget != target ||
		exit.Action != "MANAGE_EXTERNALLY" || exit.BillingCancelledByAPGIC {
		t.Fatalf("incorrect store affinity: %+v", exit)
	}
	other, err := db.SubmitAccountDeletionRequest(ctx, foreign, "WEB")
	if err != nil || len(other.SubscriptionExits) != 0 {
		t.Fatalf("foreign instruction leak: %+v %v", other, err)
	}
	if _, err = db.ReconfirmAccountDeletionRequest(ctx, owner, "session:"+strings.Repeat("a", 48), time.Now()); err != nil {
		t.Fatal(err)
	}
	policy, key, version := deletionTestPolicy(t, nil, true)
	if moved, e := db.AdvanceApprovedDeletion(ctx, policy, key, version); e != nil || !moved {
		t.Fatalf("advance: %v %v", moved, e)
	}
	receipt, err = db.ReadAccountDeletionRequest(ctx, owner)
	if err != nil || receipt.State != "PROVIDER_ERASURE_PENDING" {
		t.Fatalf("local deletion did not advance: %+v %v", receipt, err)
	}
	if done, e := db.FinalizeVerifiedDeletion(ctx); e != nil || !done {
		t.Fatalf("finalize: %v %v", done, e)
	}
	receipt, err = db.ReadAccountDeletionRequest(ctx, owner)
	if err != nil || receipt.State != "PARTIALLY_RETAINED_WITH_REASON" || len(receipt.SubscriptionExits) != 1 {
		t.Fatalf("terminal receipt: %+v %v", receipt, err)
	}
	var count int
	var state string
	if err = db.db.QueryRowContext(ctx, `SELECT count(*) FROM store_subscription_exit_actions
		WHERE delete_request_id=$1::uuid AND entitlement_id=$2::uuid
		AND management_target=$3 AND billing_cancelled_by_apgic=false`, receipt.ID, entitlement, target).Scan(&count); err != nil || count != 1 {
		t.Fatalf("exit proof count=%d err=%v", count, err)
	}
	if err = db.db.QueryRowContext(ctx, `SELECT state FROM store_entitlements WHERE id=$1::uuid`, entitlement).Scan(&state); err != nil || state != "ACTIVE" {
		t.Fatalf("external entitlement mutated: %s %v", state, err)
	}
	if active, e := db.ClientIdentityDeleted(ctx, foreign); e != nil || active {
		t.Fatalf("foreign account revoked: %v %v", active, e)
	}
}
