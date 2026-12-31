package runtimepostgres

import (
	"context"
	"encoding/base32"
	"encoding/json"
	"errors"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/marketcell"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/organization"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/specialist"
)

func TestPlatformAdminRegistryAndRestriction(t *testing.T) {
	url := os.Getenv("APGIC_SPECIALIST_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("no isolated specialist PostgreSQL integration database")
	}
	ctx := context.Background()
	db, err := Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	actor := createDeletionOwner(t, db)
	target := createDeletionOwner(t, db)
	other := createDeletionOwner(t, db)
	if err := db.SetPlatformAdminGrant(ctx, actor, "test-operator", "test-approval", false); err != nil {
		t.Fatal(err)
	}
	key := [32]byte{1, 2, 3}
	encoded, err := db.ProvisionSpecialistModerator(ctx, actor, "test-operator", "test-approval", key)
	if err != nil {
		t.Fatal(err)
	}
	secret, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(encoded)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.RecordWorkerObservation(ctx, "outbox", "OK", 0); err != nil {
		t.Fatal(err)
	}
	type emailObservation struct {
		Accepted    int64      `json:"accepted"`
		Failed      int64      `json:"failed"`
		LastAttempt *time.Time `json:"last_attempt_at"`
		WindowHours int        `json:"window_hours"`
	}
	readEmail := func() emailObservation {
		t.Helper()
		raw, err := db.PlatformAdminOperations(ctx, actor, "")
		if err != nil {
			t.Fatal(err)
		}
		var snapshot struct {
			Email emailObservation `json:"account_email_delivery"`
		}
		if err := json.Unmarshal(raw, &snapshot); err != nil || snapshot.Email.WindowHours != 24 {
			t.Fatalf("invalid email observations: %s %v", raw, err)
		}
		return snapshot.Email
	}
	if _, err := db.CollectMarketLiquidity(ctx); err != nil {
		t.Fatal(err)
	}
	if count, err := db.CollectMarketLiquidity(ctx); err != nil || count != 0 {
		t.Fatalf("duplicate hourly collection: %d %v", count, err)
	}
	rawLiquidity, err := db.PlatformAdminOperations(ctx, actor, "")
	if err != nil {
		t.Fatal(err)
	}
	var liquidity struct {
		Market       marketcell.LiquiditySnapshot   `json:"market_liquidity"`
		History      []marketcell.LiquiditySnapshot `json:"market_liquidity_history"`
		PayoutReview *payoutReviewQueue             `json:"payout_review_queue"`
	}
	if err = json.Unmarshal(rawLiquidity, &liquidity); err != nil || len(liquidity.Market.Items) != 4 || len(liquidity.History) == 0 || liquidity.Market.ObservedAt.IsZero() {
		t.Fatalf("invalid liquidity snapshot: %s %v", rawLiquidity, err)
	}
	if liquidity.PayoutReview == nil || liquidity.PayoutReview.Items == nil {
		t.Fatalf("operator payout review missing from the authorized API: %s", rawLiquidity)
	}
	for _, item := range liquidity.Market.Items {
		if item.AttestedContributionCohortOrders == nil || item.AttestedContributionReviewedOrders == nil {
			t.Fatalf("missing finance coverage counts: %+v", item)
		}
		if *item.AttestedContributionReviewedOrders > *item.AttestedContributionCohortOrders {
			t.Fatalf("finance review count exceeds cohort: %+v", item)
		}
		if *item.AttestedContributionCohortOrders == 0 || *item.AttestedContributionReviewedOrders != *item.AttestedContributionCohortOrders {
			if item.AttestedContributionMinor != nil || item.AttestedContributionPercent != nil {
				t.Fatalf("incomplete financial cohort must not produce margin: %+v", item)
			}
		}
		if item.ScaleEligible || item.BookedIntents > item.ConfirmedIntents || item.BookableSpecialists > item.EligibleSpecialists {
			t.Fatalf("invalid liquidity diagnosis: %+v", item)
		}
	}
	before := readEmail()
	// Exercise concurrent UPSERTs on the same purpose/hour and on other purposes.
	var group sync.WaitGroup
	errs := make(chan error, 24)
	for i := 0; i < 24; i++ {
		group.Add(1)
		go func(i int) {
			defer group.Done()
			purpose := []string{"REGISTER", "RESET", "RESEND"}[i%3]
			errs <- db.RecordAccountEmailDelivery(ctx, purpose, i%4 != 0)
		}(i)
	}
	group.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	after := readEmail()
	if after.Accepted-before.Accepted != 18 || after.Failed-before.Failed != 6 || after.LastAttempt == nil {
		t.Fatalf("lost or duplicated observations: before=%+v after=%+v", before, after)
	}
	if err := db.RecordAccountEmailDelivery(ctx, "INVALID", true); err == nil {
		t.Fatal("invalid observation purpose accepted")
	}
	if unchanged := readEmail(); unchanged.Accepted != after.Accepted || unchanged.Failed != after.Failed {
		t.Fatal("invalid purpose affected statistics")
	}
	// Page navigation is the same protected API, not an alternate data path.
	for _, cursor := range []string{"", "00000000-0000-0000-0000-00000000ffff"} {
		if _, err := db.PlatformAdminOperations(ctx, other, cursor); !errors.Is(err, specialist.ErrOfferNotAuthorized) {
			t.Fatalf("unauthorized operations: %v", err)
		}
	}
	missingPayout := "00000000-0000-0000-0000-00000000ffff"
	if _, err := db.PlatformAdminPayoutReadback(ctx, other, missingPayout); !errors.Is(err, specialist.ErrOfferNotAuthorized) {
		t.Fatalf("unauthorized exact payout lookup: %v", err)
	}
	if value, err := db.PlatformAdminPayoutReadback(ctx, actor, missingPayout); err != nil || value != nil {
		t.Fatalf("unknown payout must not imply a financial result: %s %v", value, err)
	}
	for _, days := range []int{7, 30, 90} {
		raw, err := db.PlatformAdminFinance(ctx, actor, days, "")
		if err != nil {
			t.Fatal(err)
		}
		var report struct {
			Days       int    `json:"days"`
			Timezone   string `json:"timezone"`
			Currencies []struct {
				Currency string `json:"currency"`
				Series   []struct {
					Day      string `json:"day"`
					Captured string `json:"captured_minor"`
					Refunded string `json:"refunded_minor"`
				} `json:"series"`
			} `json:"currencies"`
		}
		if err = json.Unmarshal(raw, &report); err != nil || report.Days != days || report.Timezone != "UTC" || report.Currencies == nil {
			t.Fatalf("invalid finance report: %s %v", raw, err)
		}
		for _, currency := range report.Currencies {
			if len(currency.Series) != days {
				t.Fatalf("incomplete daily series: %s", raw)
			}
			for i, point := range currency.Series {
				if point.Captured == "" || point.Refunded == "" || (i > 0 && point.Day <= currency.Series[i-1].Day) {
					t.Fatalf("invalid daily data: %s", raw)
				}
			}
		}
	}
	if _, err := db.PlatformAdminFinance(ctx, other, 30, ""); !errors.Is(err, specialist.ErrOfferNotAuthorized) {
		t.Fatalf("unauthorized finance: %v", err)
	}
	if _, err := db.PlatformAdminFinance(ctx, actor, 365, ""); err == nil {
		t.Fatal("unbounded finance period accepted")
	}
	if _, err := db.PlatformAdminOverview(ctx, actor); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"users", "specialists", "organizations", "organization_members", "organization_products", "directions", "slots", "bookings", "waitlist", "consultations", "payments", "refunds", "calendar", "notifications", "notification_deliveries", "outbox", "connectors", "audit", "deletions"} {
		if _, err := db.PlatformAdminRecords(ctx, actor, kind, ""); err != nil {
			t.Fatalf("registry %s: %v", kind, err)
		}
	}
	readTarget := func(want string) {
		t.Helper()
		raw, err := db.PlatformAdminFilteredRecords(ctx, actor, "users", "", "id", target)
		if err != nil {
			t.Fatal(err)
		}
		var page struct {
			Items []struct {
				ID     string `json:"id"`
				Status string `json:"status"`
			} `json:"items"`
		}
		if err := json.Unmarshal(raw, &page); err != nil {
			t.Fatal(err)
		}
		if len(page.Items) != 1 || page.Items[0].ID != target || page.Items[0].Status != want {
			t.Fatalf("filtered registry: %s", raw)
		}
	}
	readTarget("ACTIVE")
	if _, err := db.PlatformAdminRecords(ctx, other, "users", ""); !errors.Is(err, specialist.ErrOfferNotAuthorized) {
		t.Fatalf("unauthorized registry: %v", err)
	}
	now := time.Now().UTC()
	if err := db.AdminSetAccountRestriction(ctx, actor, target, financeMFACode(secret, now.Unix()/30), "test restriction", true, key, now); err != nil {
		t.Fatal(err)
	}
	readTarget("RESTRICTED")
	if err := db.SetPlatformAdminGrant(ctx, target, "test-operator", "test-approval", false); !errors.Is(err, specialist.ErrOfferNotAuthorized) {
		t.Fatalf("restricted grant: %v", err)
	}
	now = now.Add(30 * time.Second)
	if err := db.AdminSetAccountRestriction(ctx, actor, target, financeMFACode(secret, now.Unix()/30), "test restoration", false, key, now); err != nil {
		t.Fatal(err)
	}
	readTarget("ACTIVE")
	org, err := db.CreateOrganization(target, "Admin archival acceptance")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.db.ExecContext(ctx, "INSERT INTO organization_memberships(organization_id,identity_id,status) VALUES($1::uuid,$2::uuid,'ACTIVE')", org.ID, other); err != nil {
		t.Fatal(err)
	}
	now = now.Add(30 * time.Second)
	if err = db.AdminSetOrganizationMemberSuspended(ctx, actor, org.ID, target, financeMFACode(secret, now.Unix()/30), "owner protection", true, key, now); !errors.Is(err, specialist.ErrSlotConflict) {
		t.Fatalf("owner suspension was not denied: %v", err)
	}
	if err = db.AdminSetOrganizationMemberSuspended(ctx, actor, org.ID, other, financeMFACode(secret, now.Unix()/30), "member suspension", true, key, now); err != nil {
		t.Fatal(err)
	}
	if active, err := db.ActiveOrganizationMembership(other, org.ID); err != nil || active {
		t.Fatalf("suspended membership remains active: %v %v", active, err)
	}
	now = now.Add(30 * time.Second)
	if err = db.AdminSetOrganizationMemberSuspended(ctx, actor, org.ID, other, financeMFACode(secret, now.Unix()/30), "member restoration", false, key, now); err != nil {
		t.Fatal(err)
	}
	now = now.Add(30 * time.Second)
	if err = db.AdminArchiveOrganization(ctx, actor, org.ID, financeMFACode(secret, now.Unix()/30), "test organization archival", key, now); err != nil {
		t.Fatal(err)
	}
	snapshot, err := db.Organization(target, org.ID)
	if err != nil || snapshot.Status != "ARCHIVED" {
		t.Fatalf("historical organization snapshot: %+v %v", snapshot, err)
	}
	if _, err = db.CreateOrganizationDirection(target, org.ID, "Forbidden new direction", "GENERAL"); !errors.Is(err, organization.ErrOwnerRequired) {
		t.Fatalf("archived organization accepted owner write: %v", err)
	}
	if err := db.SetPlatformAdminGrant(ctx, actor, "test-operator", "test-approval", true); err != nil {
		t.Fatal(err)
	}
	if _, err := db.PlatformAdminFinance(ctx, actor, 30, ""); !errors.Is(err, specialist.ErrOfferNotAuthorized) {
		t.Fatalf("revoked finance: %v", err)
	}
	if _, err := db.PlatformAdminOverview(ctx, actor); !errors.Is(err, specialist.ErrOfferNotAuthorized) {
		t.Fatalf("revoked overview: %v", err)
	}
}
