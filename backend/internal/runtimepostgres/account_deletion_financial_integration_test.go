package runtimepostgres

import (
	"context"
	"os"
	"testing"
)

// Exercise real canonical refund evidence, not a mock of the deletion query.
// The R2 fixture has a cancelled booking with a fully verified refund.
func TestR5DeletionFinancialEvidencePostgres(t *testing.T) {
	url := os.Getenv("APGIC_PERSONAL_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("PostgreSQL deletion proof URL not configured")
	}
	ctx := context.Background()
	db, err := Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	tx, err := db.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	const attempt = "00000000-0000-0000-0000-00000000d302"
	const refund = "00000000-0000-0000-0000-00000000e101"
	var state string
	var count int
	if err := tx.QueryRowContext(ctx, `SELECT r.state,count(e.id)
		FROM refund_requests r LEFT JOIN refund_effects e ON e.refund_request_id=r.id
		WHERE r.id=$1::uuid AND r.original_payment_attempt_id=$2::uuid
		GROUP BY r.state`, refund, attempt).Scan(&state, &count); err != nil || state != "SUCCEEDED" || count != 1 {
		t.Fatalf("canonical refund fixture absent: %s %d %v", state, count, err)
	}
	var owner string
	if err := tx.QueryRowContext(ctx, `SELECT b.client_identity_id::text
		FROM refund_requests r JOIN bookings b ON b.id=r.booking_id WHERE r.id=$1::uuid`, refund).Scan(&owner); err != nil {
		t.Fatal(err)
	}
	// A completed refund may coexist with other obligations. It must not
	// generate a second refund request when the deletion worker runs.
	if err := requestDeletionSpecialistBankRefundsTx(ctx, tx, owner); err != nil {
		t.Fatal(err)
	}
	if err := requestDeletionSpecialistBankRefundsTx(ctx, tx, owner); err != nil {
		t.Fatal(err)
	}
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM refund_requests
		WHERE original_payment_attempt_id=$1::uuid AND state<>'FAILED_TERMINAL'`, attempt).Scan(&count); err != nil || count != 1 {
		t.Fatalf("refund duplication: %d %v", count, err)
	}
	if _, err := deletionObligationReasonTx(ctx, tx, owner); err != nil {
		t.Fatal(err)
	}
}
