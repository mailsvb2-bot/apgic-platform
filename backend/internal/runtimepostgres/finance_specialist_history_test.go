package runtimepostgres

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/finance"
)

func TestSpecialistFinanceHistoryIsSellerScopedAndUsesCanonicalEvidence(t *testing.T) {
	url := os.Getenv("APGIC_FINANCE_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("isolated finance integration database not configured")
	}
	ctx := context.Background()
	store, err := Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	raw, err := os.ReadFile(filepath.Join("..", "..", "migrations", "ci_r4_finance_fixture.sql"))
	if err != nil {
		t.Fatal(err)
	}
	fixture, _, ok := strings.Cut(string(raw), "INSERT INTO consultation_sessions")
	if !ok {
		t.Fatal("synthetic capture fixture incomplete")
	}
	mustExec(t, tx, fixture)
	// The synthetic order snapshot and verified payment timestamps differ.
	page, err := readSpecialistFinanceHistoryTx(ctx, tx, financeTestSpecialistID, "", 1)
	if err != nil {
		t.Fatal(err)
	}
	if page.Scope != "SPECIALIST_CONSULTATIONS" || len(page.Items) != 1 || page.NextCursor != financeTestOrderID || page.Items[0].Status.OrderID != financeTestOrderID {
		t.Fatalf("wrong first page %+v", page)
	}
	item := page.Items[0]
	if item.PaymentState != "SUCCEEDED" || item.PaymentCapturedAt == nil || !item.PaymentCapturedAt.After(item.OrderSnapshotAt) || item.ConfirmedRefundMinor != "0" || item.OrderCommissionMinor != "2000" || item.OrderCommissionPolicy != "commission-r2-ci-v1" || item.Status.PayoutStatus != "NOT_ELIGIBLE" {
		t.Fatalf("wrong confirmed observations %+v %+v", item, *item.Status)
	}
	next, err := readSpecialistFinanceHistoryTx(ctx, tx, financeTestSpecialistID, page.NextCursor, 1)
	if err != nil || len(next.Items) != 1 || next.Items[0].Status.OrderID == financeTestOrderID {
		t.Fatalf("duplicate/missing page %+v %v", next, err)
	}
	buyer, err := readSpecialistFinanceHistoryTx(ctx, tx, financeTestClientID, "", 50)
	if err != nil {
		t.Fatal(err)
	}
	for _, i := range buyer.Items {
		if i.Status.OrderID == financeTestOrderID {
			t.Fatal("buyer saw seller-only history")
		}
	}
	if _, err := readSpecialistFinanceHistoryTx(ctx, tx, financeTestClientID, page.NextCursor, 1); !errors.Is(err, finance.ErrHistoryCursorNotOwned) {
		t.Fatalf("foreign cursor error %v", err)
	}
	from := time.Now().UTC().AddDate(0, 0, -2)
	until := time.Now().UTC().AddDate(0, 0, 2)
	if _, err := readSpecialistFinanceRowsTx(ctx, tx, financeTestSpecialistID, "", 1, &from, &until); !errors.Is(err, finance.ErrReportTooLarge) {
		t.Fatalf("report silently truncated or leaked partial data: %v", err)
	}
	// Individual order status still permits the booked client, but not seller history.
	status, err := readFinanceOrderStatusTx(ctx, tx, financeTestOrderID, financeTestClientID)
	if err != nil || status == nil {
		t.Fatalf("owner read regression %v", err)
	}
	encoded, err := json.Marshal(page)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), financeTestClientID) || strings.Contains(string(encoded), "balance") || strings.Contains(string(encoded), "wallet") {
		t.Fatal("seller history leaked buyer or wallet")
	}
}
