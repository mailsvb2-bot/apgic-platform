package runtimepostgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/finance"
)

const (
	financeTestOrderID      = "00000000-0000-0000-0000-0000000f4450"
	financeTestClientID     = "00000000-0000-0000-0000-00000000b002"
	financeTestSpecialistID = "00000000-0000-0000-0000-00000000b001"
	financeTestProviderB    = "00000000-0000-0000-0000-00000000d002"
	financeTestProviderA    = "00000000-0000-0000-0000-00000000d001"
)

const financeTestCommissionRule = `
INSERT INTO finance_commission_rules (id, policy_version, demand_source, product_ref, jurisdiction,
  currency, basis_points, rounding_mode, platform_fee_recipient_ref, created_at)
VALUES ('00000000-0000-0000-0000-0000000f4601','commission-r2-ci-v1','MARKETPLACE_ORGANIC',
        'consultation_booking','RU','RUB',1000,'FLOOR_MINOR','platform/apgic-fee', now())`

const financeTestProviderProfile = `
INSERT INTO finance_provider_execution_profiles (id, provider_config_id, execution_owner, capabilities,
  certification_evidence_refs, effective_from, created_at)
VALUES ('00000000-0000-0000-0000-0000000f4602','00000000-0000-0000-0000-00000000d102','EXTERNAL_PROVIDER',
        ARRAY['MARKETPLACE_SPLIT','SETTLEMENT_EXECUTION','PAYOUT_EXECUTION'],
        ARRAY['evidence/sandbox-b-split-payout'], now() - interval '1 day', now())`

// Revenue convergence scenario (APGIC-REVENUE-001): Provider payment evidence
// -> APGIC ledger -> completed fulfillment -> commission/allocation ->
// provider settlement/payout evidence -> reconciliation, plus fail-closed
// holds, idempotent provider intake, blocked payout, typed mismatch and an
// append-only chargeback. Runs inside one transaction that is rolled back, on
// top of the CI fixture chain (all ci_*.sql invariants applied first).
func TestR4RevenueConvergenceIsNonCustodialIdempotentAndReconciled(t *testing.T) {
	databaseURL := os.Getenv("APGIC_FINANCE_TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("isolated finance integration database is not configured")
	}
	ctx := context.Background()
	store, err := Open(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	fixture, err := os.ReadFile(filepath.Join("..", "..", "migrations", "ci_r4_finance_fixture.sql"))
	if err != nil {
		t.Fatal(err)
	}
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	now := time.Now().UTC()

	// A test-only TBank connector with the canonical incoming reference format.
	// A raw numeric PaymentId alias still identifies the acquisition, while a
	// different outgoing ID is not rejected by this particular guard.
	withSavepoint(t, tx, func() {
		mustExec(t, tx, strings.ReplaceAll(string(fixture), "ci-b/attempt-r4", "tbank/CI-terminal/000123"))
		mustExec(t, tx, financeTestCommissionRule)
		mustExec(t, tx, financeTestProviderProfile)
		mustExec(t, tx, "UPDATE connector_instances SET provider_kind='TBANK' WHERE id='"+financeTestProviderB+"'::uuid")
		result, err := settleOrderTx(ctx, tx, financeTestOrderID, now)
		if err != nil || result.Status != "INSTRUCTED" {
			t.Fatalf("test bank settlement: %+v %v", result, err)
		}
		for ref, expected := range map[string]bool{"tbank/CI-terminal/000123": true, "123": true, "0000123": true, "124": false, "tbank/CI-terminal/124": false} {
			var actual bool
			if err := tx.QueryRowContext(ctx, `SELECT apgic_finance_is_incoming_payout_reference($1::uuid,$2)`, result.SettlementInstructionID, ref).Scan(&actual); err != nil || actual != expected {
				t.Fatalf("bank reference %q: incoming=%v want %v (%v)", ref, actual, expected, err)
			}
		}
	})
	// A safe-deal payout must bind the outgoing payment before final state
	// can enter the specialist's projection. No bank or real funds are used.
	withSavepoint(t, tx, func() {
		mustExec(t, tx, strings.ReplaceAll(string(fixture), "ci-b/attempt-r4", "tbank/CI-terminal/000123"))
		mustExec(t, tx, financeTestCommissionRule)
		mustExec(t, tx, financeTestProviderProfile)
		mustExec(t, tx, "UPDATE connector_instances SET provider_kind='TBANK' WHERE id='"+financeTestProviderB+"'::uuid")
		mustExec(t, tx, "INSERT INTO bank_deal_bindings(payment_attempt_id,provider_config_id,deal_id) VALUES ('00000000-0000-0000-0000-0000000f4470','00000000-0000-0000-0000-00000000d102','456')")
		result, err := settleOrderTx(ctx, tx, financeTestOrderID, now)
		if err != nil || result.Status != "INSTRUCTED" {
			t.Fatalf("bank settlement: %+v %v", result, err)
		}
		instructionID := result.SettlementInstructionID
		var sequence uint64
		record := func(event string, ev FinanceEvidencePayload) (FinanceEvidenceDecision, error) {
			stamp := time.Now().UTC()
			body, err := json.Marshal(ev)
			if err != nil {
				t.Fatal(err)
			}
			ev, err = decodeFinanceProviderPayload(body)
			if err != nil {
				return FinanceEvidenceDecision{}, err
			}
			decision, err := recordSequencedFinanceEvidenceTx(ctx, tx, financeTestProviderB, event, "bank-payout-stream", sequence+1, fmt.Sprintf("sha256:%064x", sequence+1), ev, stamp, stamp)
			if err == nil && decision.Accepted {
				sequence++
			}
			return decision, err
		}
		progress := func(want, reason string) {
			status, err := readFinanceOrderStatusTx(ctx, tx, financeTestOrderID, financeTestSpecialistID)
			if err != nil || status == nil || status.PayoutStatus != want || (reason != "" && status.PayoutReasonCode != reason) {
				t.Fatalf("specialist payout wanted %s/%s: %+v %v", want, reason, status, err)
			}
			exact, err := platformAdminPayoutReadbackTx(ctx, tx, instructionID)
			if err != nil || exact == nil || exact.InstructionID != instructionID || exact.OrderID != financeTestOrderID ||
				exact.Status == nil || exact.Status.PayoutStatus != want || exact.Status.PayoutReasonCode != status.PayoutReasonCode || exact.ObservedAt.IsZero() {
				t.Fatalf("exact operator payout readback wanted %s/%s: %+v %v", want, reason, exact, err)
			}
			if want == "PROVIDER_PAID_OUT" && (exact.BankObservation == nil || exact.BankObservation.CompletedReportedAt == nil || exact.BankObservation.PaymentID != "789") {
				t.Fatalf("confirmed payout disappeared without exact evidence: %+v", exact)
			}
			if reason == "PAYOUT_BANK_FINAL_STATUS_CONFLICT" && (exact.BankObservation == nil || exact.BankObservation.CompletedReportedAt == nil || exact.BankObservation.RejectedReportedAt == nil) {
				t.Fatalf("exact conflicting bank proof missing: %+v", exact)
			}
		}
		ev := FinanceEvidencePayload{EvidenceKind: "SETTLEMENT_EXECUTED", SettlementInstructionID: instructionID,
			ProviderReference: "bank/settled", GrossAmountMinor: 20000, Currency: "RUB"}
		if _, err := record("bank-settlement", ev); err != nil {
			t.Fatal(err)
		}
		allowed := true
		ev = FinanceEvidencePayload{EvidenceKind: "PAYOUT_ELIGIBILITY", SettlementInstructionID: instructionID,
			ProviderReference: "bank/eligible", PayoutEligible: &allowed, ComplianceEvidenceRef: "bank/kyc", Currency: "RUB"}
		if d, err := record("bank-eligibility", ev); err != nil || d.ReasonCode != "PAYOUT_INSTRUCTION_READY" {
			t.Fatalf("eligibility: %+v %v", d, err)
		}
		var decisionID, orderID, dealID string
		if err := tx.QueryRowContext(ctx, `SELECT id::text FROM finance_verified_payout_authorizations WHERE settlement_instruction_id=$1::uuid`, instructionID).Scan(&decisionID); err != nil {
			t.Fatal(err)
		}
		if err := tx.QueryRowContext(ctx, `SELECT payload->>'bank_order_id',payload->>'bank_deal_id' FROM outbox_events WHERE idempotency_key=$1`, "finance-payout-requested:"+instructionID).Scan(&orderID, &dealID); err != nil || orderID != decisionID || dealID != "456" {
			t.Fatalf("outbox bank identity %s/%s: %v", orderID, dealID, err)
		}
		progress("INSTRUCTED", "PAYOUT_INSTRUCTION_READY")
		beforeAcceptance, err := financePayoutReviewTx(ctx, tx, "")
		if err != nil || len(beforeAcceptance.Items) != 1 || beforeAcceptance.Items[0].BankObservation != nil {
			t.Fatalf("operator must not see an invented bank payout ID: %+v %v", beforeAcceptance, err)
		}
		reject := func(event string, ev FinanceEvidencePayload) {
			withSavepointExpectError(t, tx, func() error {
				_, err := record(event, ev)
				if !errors.Is(err, ErrFinanceEvidenceInvalid) {
					t.Fatalf("%s wanted evidence invalid, got %v", event, err)
				}
				return err
			})
		}
		accepted := FinanceEvidencePayload{EvidenceKind: "PAYOUT_ACCEPTED", SettlementInstructionID: instructionID,
			ProviderReference: "789", GrossAmountMinor: 18000, Currency: "RUB", BankPayoutDecisionID: decisionID,
			BankDealID: dealID, BankOrderID: orderID, BankPaymentID: "789", BankStatus: "CHECKED", BankObservationSource: "INIT"}
		final := accepted
		final.EvidenceKind, final.BankStatus, final.BankObservationSource = "PAYOUT_EXECUTED", "COMPLETED", "GET_STATE"
		reject("bank-final-without-acceptance", final)
		untyped := FinanceEvidencePayload{EvidenceKind: "PAYOUT_EXECUTED", SettlementInstructionID: instructionID, ProviderReference: "789", GrossAmountMinor: 18000, Currency: "RUB"}
		reject("bank-untyped-paid", untyped)
		wrong := accepted
		wrong.BankPaymentID, wrong.ProviderReference = "123", "123"
		reject("bank-incoming-id", wrong)
		wrong = accepted
		wrong.BankDealID = "999"
		reject("bank-wrong-deal", wrong)
		if _, err := record("bank-accepted", accepted); err != nil {
			t.Fatal(err)
		}
		progress("INSTRUCTED", "PAYOUT_BANK_READBACK_PENDING")
		review, err := financePayoutReviewTx(ctx, tx, "")
		if err != nil || len(review.Items) != 1 || review.Items[0].InstructionID != instructionID || review.Items[0].Reason != "PAYOUT_BANK_READBACK_PENDING" {
			t.Fatalf("admin cannot distinguish bank acceptance from payment: %+v %v", review, err)
		}
		bank := review.Items[0].BankObservation
		if bank == nil || bank.PaymentID != "789" || bank.OrderID != decisionID || bank.DealID != "456" ||
			bank.InitStatus != "CHECKED" || bank.InitReportedAt.IsZero() || bank.CompletedReportedAt != nil || bank.RejectedReportedAt != nil {
			t.Fatalf("verified outgoing reference is missing or falsely final: %+v", bank)
		}
		wrong = accepted
		wrong.BankPaymentID, wrong.ProviderReference = "790", "790"
		reject("bank-second-outgoing-id", wrong)
		wrong = final
		wrong.BankPaymentID, wrong.ProviderReference = "790", "790"
		reject("bank-final-other-id", wrong)
		wrong = final
		wrong.BankObservationSource = "INIT"
		reject("bank-final-init-only", wrong)
		wrong = final
		wrong.BankStatus = "CHECKED"
		reject("bank-final-not-completed", wrong)
		wrong = final
		wrong.GrossAmountMinor = 17999
		reject("bank-final-amount", wrong)
		progress("INSTRUCTED", "PAYOUT_BANK_READBACK_PENDING")
		// The reverse delivery order is equally contradictory. Roll back
		// this synthetic branch, including its provider stream cursor.
		beforeFinal := sequence
		withSavepoint(t, tx, func() {
			rejection := final
			rejection.EvidenceKind, rejection.BankStatus = "PAYOUT_FAILED", "REJECTED"
			if _, err := record("bank-rejected-first", rejection); err != nil {
				t.Fatal(err)
			}
			progress("BLOCKED", "PAYOUT_PROVIDER_REJECTED")
			if d, err := record("bank-completed-after-rejection", final); err != nil || d.ReasonCode != "PAYOUT_BANK_FINAL_STATUS_CONFLICT" {
				t.Fatalf("reverse conflicting final: %+v %v", d, err)
			}
			progress("BLOCKED", "PAYOUT_BANK_FINAL_STATUS_CONFLICT")
		})
		sequence = beforeFinal
		if _, err := record("bank-final", final); err != nil {
			t.Fatal(err)
		}
		progress("PROVIDER_PAID_OUT", "")
		review, err = financePayoutReviewTx(ctx, tx, "")
		if err != nil || len(review.Items) != 0 {
			t.Fatalf("confirmed payout still in operator queue: %+v %v", review, err)
		}
		// Repeated compatible readbacks are not conflicts. A later signed
		// contradictory final state must invalidate the current paid projection,
		// not overwrite or erase either immutable bank observation.
		if _, err := record("bank-final-repeat", final); err != nil {
			t.Fatal(err)
		}
		progress("PROVIDER_PAID_OUT", "")
		statement := FinanceEvidencePayload{EvidenceKind: "STATEMENT_LINE", SettlementInstructionID: instructionID,
			ProviderReference: "bank/statement", GrossAmountMinor: 20000, Currency: "RUB"}
		if _, err := record("bank-statement", statement); err != nil {
			t.Fatal(err)
		}
		verifiedAt := time.Now().UTC()
		bankReport, err := reconcileProviderTx(ctx, tx, financeTestProviderB, now.Add(-time.Hour), verifiedAt.Add(time.Hour), verifiedAt)
		if err != nil || bankReport.Matched != 1 {
			t.Fatalf("bank payout did not reconcile: %+v %v", bankReport, err)
		}
		failed := final
		failed.EvidenceKind, failed.BankStatus = "PAYOUT_FAILED", "REJECTED"
		if admitted, err := record("bank-conflicting-final", failed); err != nil || !admitted.Accepted || admitted.ReasonCode != "PAYOUT_BANK_FINAL_STATUS_CONFLICT" {
			t.Fatalf("signed contradictory result must be accepted as evidence, not proof: %+v %v", admitted, err)
		}
		progress("BLOCKED", "PAYOUT_BANK_FINAL_STATUS_CONFLICT")
		status, err := readFinanceOrderStatusTx(ctx, tx, financeTestOrderID, financeTestSpecialistID)
		if err != nil || status.ReconciliationOutcome != "NOT_RECONCILED" {
			t.Fatalf("a conflicted bank payout still appears reconciled: %+v %v", status, err)
		}
		review, err = financePayoutReviewTx(ctx, tx, "")
		if err != nil || len(review.Items) != 1 || review.Items[0].Reason != "PAYOUT_BANK_FINAL_STATUS_CONFLICT" {
			t.Fatalf("conflicting payout not returned for operator review: %+v %v", review, err)
		}
		bank = review.Items[0].BankObservation
		if bank == nil || bank.PaymentID != "789" || bank.OrderID != decisionID || bank.CompletedReportedAt == nil || bank.RejectedReportedAt == nil {
			t.Fatalf("operator cannot reconcile the two final reports on the same payment: %+v", bank)
		}
		if _, err := record("bank-final-third", final); err != nil {
			t.Fatal(err)
		}
		progress("BLOCKED", "PAYOUT_BANK_FINAL_STATUS_CONFLICT")
		var observations, priorResults int
		if err := tx.QueryRowContext(ctx, `SELECT
		 (SELECT count(*) FROM finance_provider_evidence WHERE settlement_instruction_id=$1::uuid AND bank_observation_source='GET_STATE'),
		 (SELECT count(*) FROM finance_reconciliation_results WHERE settlement_instruction_id=$1::uuid)`, instructionID).Scan(&observations, &priorResults); err != nil || observations != 4 || priorResults < 1 {
			t.Fatalf("immutable evidence or reconciliation history lost: %d/%d %v", observations, priorResults, err)
		}
	})
	// A zero beneficiary share is a complete settlement, not a failed
	// receipt or an instruction waiting to be sent to a bank.
	withSavepoint(t, tx, func() {
		zeroFixture := strings.Replace(string(fixture), "'RUB',2000,'pricing-r2-ci-v1'", "'RUB',20000,'pricing-r2-ci-v1'", 1)
		mustExec(t, tx, zeroFixture)
		mustExec(t, tx, strings.Replace(financeTestCommissionRule, ",1000,", ",10000,", 1))
		mustExec(t, tx, financeTestProviderProfile)
		result, err := settleOrderTx(ctx, tx, financeTestOrderID, now)
		if err != nil || result.Status != "INSTRUCTED" {
			t.Fatalf("zero-beneficiary settlement: %+v %v", result, err)
		}
		allowed := true
		receipt := now.Add(time.Second)
		settled := FinanceEvidencePayload{
			EvidenceKind: "SETTLEMENT_EXECUTED", SettlementInstructionID: result.SettlementInstructionID,
			ProviderReference: "ci-b/zero-settlement", GrossAmountMinor: 20000, Currency: "RUB",
		}
		if _, err := recordFinanceEvidenceTx(ctx, tx, financeTestProviderB, "zero-settled", "sha256:"+strings.Repeat("a", 64), settled, receipt, receipt); err != nil {
			t.Fatal(err)
		}
		eligible := FinanceEvidencePayload{
			EvidenceKind: "PAYOUT_ELIGIBILITY", SettlementInstructionID: result.SettlementInstructionID,
			ProviderReference: "ci-b/zero-eligible", PayoutEligible: &allowed, ComplianceEvidenceRef: "ci-b/kyc", Currency: "RUB",
		}
		decision, err := recordFinanceEvidenceTx(ctx, tx, financeTestProviderB, "zero-eligible", "sha256:"+strings.Repeat("b", 64), eligible, receipt, receipt)
		if err != nil || !decision.Accepted || decision.ReasonCode != "PAYOUT_ZERO_BENEFICIARY" {
			t.Fatalf("zero allocation discarded a valid provider receipt: %+v %v", decision, err)
		}
		status, err := readFinanceOrderStatusTx(ctx, tx, financeTestOrderID, financeTestSpecialistID)
		if err != nil || status == nil || status.SettlementStatus != "PROVIDER_SETTLED" ||
			status.PayoutStatus != "BLOCKED" || status.PayoutReasonCode != "PAYOUT_ZERO_BENEFICIARY" ||
			status.BeneficiaryAmountMinor == nil || *status.BeneficiaryAmountMinor != 0 {
			t.Fatalf("specialist did not see a settled order with no payable share: %+v %v", status, err)
		}
		withSavepointExpectError(t, tx, func() error {
			_, err := tx.ExecContext(ctx, `
INSERT INTO finance_payout_decisions
 (id,idempotency_key,settlement_instruction_id,eligibility_evidence_id,settlement_evidence_id,decision,
  reason_code,execution_owner,beneficiary_ref,amount_minor,currency,decided_at)
SELECT '00000000-0000-0000-0000-0000000f46f6','payout:zero-direct',s.id,$2::uuid,e.id,
       'ALLOW','PAYOUT_INSTRUCTION_READY','EXTERNAL_PROVIDER',s.beneficiary_ref,0,s.currency,now()
FROM finance_settlement_instructions s
JOIN finance_verified_settlement_evidence e ON e.settlement_instruction_id=s.id
WHERE s.id=$1::uuid
`, result.SettlementInstructionID, decision.EvidenceID)
			var pgErr *pgconn.PgError
			if !errors.As(err, &pgErr) || pgErr.ConstraintName != "finance_payout_positive_authorization" {
				t.Fatalf("zero authorization was not rejected by the database: %v", err)
			}
			return err
		})
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM outbox_events WHERE idempotency_key=$1`,
			"finance-payout-requested:"+result.SettlementInstructionID).Scan(&n); err != nil || n != 0 {
			t.Fatalf("zero allocation produced an outgoing instruction: %d %v", n, err)
		}
	})
	mustExec(t, tx, string(fixture))

	adminCounts := func() (int, int) {
		t.Helper()
		var raw []byte
		var cursorValid bool
		if err := tx.QueryRowContext(ctx, platformAdminFinanceSQL, 7, financeTestSpecialistID, "").Scan(&raw, &cursorValid); err != nil || !cursorValid {
			t.Fatal(err)
		}
		var panel struct {
			Reconciliation struct {
				Matched      int  `json:"matched_results"`
				NeedsRecheck *int `json:"needs_recheck"`
			} `json:"reconciliation"`
		}
		if err := json.Unmarshal(raw, &panel); err != nil || panel.Reconciliation.NeedsRecheck == nil {
			t.Fatalf("missing recheck count in admin finance report: %s (%v)", raw, err)
		}
		return panel.Reconciliation.Matched, *panel.Reconciliation.NeedsRecheck
	}

	// 1. Fail closed: no commission rule, then no provider execution profile.
	withSavepoint(t, tx, func() {
		outcome, err := settleOrderTx(ctx, tx, financeTestOrderID, now)
		if err != nil || outcome.Status != "HELD" || outcome.ReasonCode != "POLICY_NOT_CONFIGURED" {
			t.Fatalf("missing policy must hold settlement: %+v %v", outcome, err)
		}
	})
	mustExec(t, tx, financeTestCommissionRule)
	withSavepoint(t, tx, func() {
		outcome, err := settleOrderTx(ctx, tx, financeTestOrderID, now)
		if err != nil || outcome.Status != "HELD" || outcome.ReasonCode != "PROVIDER_PROFILE_MISSING" {
			t.Fatalf("missing provider profile must hold settlement: %+v %v", outcome, err)
		}
	})
	mustExec(t, tx, financeTestProviderProfile)

	// Retry scheduling never alters the immutable holds or authorizes a payout.
	claimed, err := deferSettlementAttemptTx(ctx, tx, financeTestOrderID)
	if err != nil || !claimed {
		t.Fatalf("first retry claim: %v %v", claimed, err)
	}
	claimed, err = deferSettlementAttemptTx(ctx, tx, financeTestOrderID)
	if err != nil || claimed {
		t.Fatalf("duplicate retry claim: %v %v", claimed, err)
	}

	// 2. Settlement instruction exactly once, on the original provider.
	outcome, err := settleOrderTx(ctx, tx, financeTestOrderID, now)
	if err != nil || outcome.Status != "INSTRUCTED" {
		t.Fatalf("settlement not instructed: %+v %v", outcome, err)
	}
	instructionID := outcome.SettlementInstructionID
	replay, err := settleOrderTx(ctx, tx, financeTestOrderID, now)
	if err != nil || replay.Status != "ALREADY_INSTRUCTED" || replay.SettlementInstructionID != instructionID {
		t.Fatalf("settlement replay not idempotent: %+v %v", replay, err)
	}
	var fee, beneficiary int64
	if err := tx.QueryRowContext(ctx, `SELECT platform_fee_minor, beneficiary_amount_minor FROM finance_settlement_instructions WHERE id=$1::uuid`, instructionID).Scan(&fee, &beneficiary); err != nil {
		t.Fatal(err)
	}
	if fee != 2000 || beneficiary != 18000 {
		t.Fatalf("allocation does not converge with order snapshot: fee=%d beneficiary=%d", fee, beneficiary)
	}
	assertOutbox(t, tx, "finance-settlement-requested:"+instructionID)
	assertFinanceGatewayReceipt(t, tx, "finance-settlement-requested:"+instructionID)
	// User-visible finance status must never anticipate provider execution.
	if pending, err := readFinanceOrderStatusTx(ctx, tx, financeTestOrderID, financeTestClientID); err != nil ||
		pending == nil || pending.SettlementStatus != "INSTRUCTED" ||
		pending.PayoutStatus != "AWAITING_PROVIDER_ELIGIBILITY" ||
		pending.ReconciliationOutcome != "NOT_RECONCILED" {
		t.Fatalf("premature financial completion before provider evidence: %+v %v", pending, err)
	}

	ev := func(kind string, gross, feeMinor int64) FinanceEvidencePayload {
		return FinanceEvidencePayload{EvidenceKind: kind, SettlementInstructionID: instructionID,
			ProviderReference: "ci-b/" + strings.ToLower(kind), GrossAmountMinor: gross,
			ProviderFeeMinor: feeMinor, Currency: "RUB"}
	}
	record := func(instance, eventID, digest string, payload FinanceEvidencePayload) (FinanceEvidenceDecision, error) {
		return recordFinanceEvidenceTx(ctx, tx, instance, eventID, digest, payload, time.Now().UTC(), time.Now().UTC())
	}
	digest := func(seed string) string { return "sha256:" + strings.Repeat(seed, 64)[:64] }

	// 3. Cross-provider evidence is rejected (no APGIC money bridge).
	withSavepointExpectError(t, tx, func() error {
		_, err := record(financeTestProviderA, "a-settled", digest("a"), ev("SETTLEMENT_EXECUTED", 20000, 300))
		return err
	})

	// 4. Provider stream sequencing is durable: exact replay is idempotent,
	// gaps and stale events are rejected before any financial fact is written.
	streamPayload := ev("PAYOUT_FAILED", 0, 0)
	if d, err := recordSequencedFinanceEvidenceTx(ctx, tx, financeTestProviderB, "b-stream-1", "ci-stream", 1, digest("a"), streamPayload, now, now); err != nil || !d.Accepted {
		t.Fatalf("sequence 1 not accepted: %+v %v", d, err)
	}
	if d, err := recordSequencedFinanceEvidenceTx(ctx, tx, financeTestProviderB, "b-stream-1", "ci-stream", 1, digest("a"), streamPayload, now, now); err != nil || d.Accepted || d.ReasonCode != "FINANCE_EVIDENCE_DUPLICATE" {
		t.Fatalf("same sequenced event not idempotent: %+v %v", d, err)
	}
	if _, err := recordSequencedFinanceEvidenceTx(ctx, tx, financeTestProviderB, "b-stream-3", "ci-stream", 3, digest("c"), streamPayload, now, now); !errors.Is(err, finance.ErrProviderEventSequenceGap) {
		t.Fatalf("sequence gap must be deferred: %v", err)
	}
	if d, err := recordSequencedFinanceEvidenceTx(ctx, tx, financeTestProviderB, "b-stream-2", "ci-stream", 2, digest("b"), streamPayload, now, now); err != nil || !d.Accepted {
		t.Fatalf("sequence 2 not accepted after gap: %+v %v", d, err)
	}
	if _, err := recordSequencedFinanceEvidenceTx(ctx, tx, financeTestProviderB, "b-stream-stale", "ci-stream", 1, digest("d"), streamPayload, now, now); !errors.Is(err, finance.ErrProviderEventSequenceStale) {
		t.Fatalf("stale sequence must be rejected: %v", err)
	}

	// The bank cannot have executed an authorization before the pinned
	// settlement and compliance receipts actually reached the platform.
	withSavepoint(t, tx, func() {
		receipt := time.Now().UTC()
		if _, err := tx.ExecContext(ctx, `INSERT INTO finance_provider_evidence
 (id,provider_instance_id,external_event_id,payload_sha256,evidence_kind,settlement_instruction_id,
  provider_reference,gross_amount_minor,provider_fee_minor,currency,occurred_at,received_at,payout_eligible,compliance_evidence_ref)
 SELECT '00000000-0000-0000-0000-0000000f46e1'::uuid,p.provider_instance_id,'historic-pinned-settlement','sha256:'||repeat('a',64),
  'SETTLEMENT_EXECUTED',s.id,'bank/chronology-settlement',s.total_amount_minor,0,s.currency,clock_timestamp()-interval '2 minutes',clock_timestamp(),NULL,NULL
 FROM finance_settlement_instructions s JOIN payment_provider_config_versions p ON p.id=s.provider_config_id
 WHERE s.id=$1::uuid
 UNION ALL
 SELECT '00000000-0000-0000-0000-0000000f46e2'::uuid,p.provider_instance_id,'historic-pinned-eligibility','sha256:'||repeat('b',64),
  'PAYOUT_ELIGIBILITY',s.id,'bank/chronology-eligibility',0,0,s.currency,clock_timestamp()-interval '2 minutes',clock_timestamp(),true,'kyc/chronology'
 FROM finance_settlement_instructions s JOIN payment_provider_config_versions p ON p.id=s.provider_config_id
 WHERE s.id=$1::uuid`, instructionID); err != nil {
			t.Fatal(err)
		}
		insertBackdated := func() error {
			_, err := tx.ExecContext(ctx, `INSERT INTO finance_payout_decisions
 (id,idempotency_key,settlement_instruction_id,eligibility_evidence_id,settlement_evidence_id,decision,
  reason_code,execution_owner,beneficiary_ref,amount_minor,currency,decided_at)
 SELECT '00000000-0000-0000-0000-0000000f46e3','historic-backdated-allow',s.id,
 '00000000-0000-0000-0000-0000000f46e2','00000000-0000-0000-0000-0000000f46e1','ALLOW',
 'PAYOUT_INSTRUCTION_READY','EXTERNAL_PROVIDER',s.beneficiary_ref,s.beneficiary_amount_minor,s.currency,$2
 FROM finance_settlement_instructions s WHERE s.id=$1::uuid`, instructionID, receipt.Add(-time.Minute))
			return err
		}
		withSavepointExpectError(t, tx, func() error {
			err := insertBackdated()
			var pgErr *pgconn.PgError
			if !errors.As(err, &pgErr) || pgErr.ConstraintName != "finance_payout_authorization_chronology" {
				t.Fatalf("backdated ALLOW was not rejected by chronology guard: %v", err)
			}
			return err
		})
		// Simulate a row that was written before the corrected insert guard.
		mustExec(t, tx, "ALTER TABLE finance_payout_decisions DISABLE TRIGGER finance_payout_decisions_guard")
		if err := insertBackdated(); err != nil {
			t.Fatal(err)
		}
		mustExec(t, tx, "ALTER TABLE finance_payout_decisions ENABLE TRIGGER finance_payout_decisions_guard")
		status, err := readFinanceOrderStatusTx(ctx, tx, financeTestOrderID, financeTestSpecialistID)
		if err != nil || status == nil || status.PayoutStatus != "BLOCKED" {
			t.Fatalf("backdated authorization was exposed as ready: %+v %v", status, err)
		}
		if _, err := recordFinanceEvidenceTx(ctx, tx, financeTestProviderB, "backdated-execution", digest("c"),
			ev("PAYOUT_EXECUTED", 18000, 0), receipt.Add(-30*time.Second), time.Now().UTC()); !errors.Is(err, ErrFinanceEvidenceInvalid) {
			t.Fatalf("execution before both receipts were observed was accepted: %v", err)
		}
	})

	// Eligibility may arrive before settlement, including after a restart.
	// Keep the initial blocked decision and create exactly one later ALLOW.
	withSavepoint(t, tx, func() {
		eligible := true
		early := ev("PAYOUT_ELIGIBILITY", 0, 0)
		early.PayoutEligible = &eligible
		early.ComplianceEvidenceRef = "provider-kyc/early"
		if d, err := record(financeTestProviderB, "early-eligibility", digest("a"), early); err != nil || d.ReasonCode != "PAYOUT_SETTLEMENT_EVIDENCE_MISSING" {
			t.Fatalf("early eligibility: %+v %v", d, err)
		}
		if d, err := record(financeTestProviderB, "late-settlement", digest("b"), ev("SETTLEMENT_EXECUTED", 20000, 300)); err != nil || !d.Accepted {
			t.Fatalf("late settlement: %+v %v", d, err)
		}
		assertOutbox(t, tx, "finance-payout-requested:"+instructionID)
		var blocked, allowed int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FILTER (WHERE decision='BLOCKED'),count(*) FILTER (WHERE decision='ALLOW') FROM finance_payout_decisions WHERE settlement_instruction_id=$1::uuid`, instructionID).Scan(&blocked, &allowed); err != nil || blocked != 1 || allowed != 1 {
			t.Fatalf("payout decision history blocked=%d allowed=%d err=%v", blocked, allowed, err)
		}
	})

	// A pre-upgrade blocked decision can already have both proofs persisted.
	// Seed only the missing historical evidence, then exercise the exact
	// worker selection and canonical reevaluation without a new webhook.
	withSavepoint(t, tx, func() {
		eligible := true
		early := ev("PAYOUT_ELIGIBILITY", 0, 0)
		early.PayoutEligible = &eligible
		early.ComplianceEvidenceRef = "provider-kyc/recovery"
		if d, err := record(financeTestProviderB, "recover-eligibility", digest("a"), early); err != nil || d.ReasonCode != "PAYOUT_SETTLEMENT_EVIDENCE_MISSING" {
			t.Fatalf("recovery eligibility: %+v %v", d, err)
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO finance_provider_evidence
 (id,provider_instance_id,external_event_id,payload_sha256,evidence_kind,settlement_instruction_id,provider_reference,gross_amount_minor,provider_fee_minor,currency,occurred_at,received_at)
 VALUES ('00000000-0000-0000-0000-0000000f46ff',$1::uuid,'historical-settlement',$2,'SETTLEMENT_EXECUTED',$3::uuid,'ci-b/historical',20000,300,'RUB',now(),now())`, financeTestProviderB, digest("b"), instructionID)
		if err != nil {
			t.Fatal(err)
		}
		var candidate string
		if err := tx.QueryRowContext(ctx, financePayoutRecoverySQL, 1000).Scan(&candidate); err != nil || candidate != instructionID {
			t.Fatalf("recovery candidate: %s %v", candidate, err)
		}
		if reason, err := reevaluatePayoutTx(ctx, tx, candidate, now); err != nil || reason != "PAYOUT_INSTRUCTION_READY" {
			t.Fatalf("recovery decision: %s %v", reason, err)
		}
		assertOutbox(t, tx, "finance-payout-requested:"+instructionID)
		if reason, err := reevaluatePayoutTx(ctx, tx, candidate, now); err != nil || reason != "PAYOUT_ALREADY_INSTRUCTED" {
			t.Fatalf("recovery replay: %s %v", reason, err)
		}
		assertOutbox(t, tx, "finance-payout-requested:"+instructionID)
	})

	// Direct ingestion uses the same canonical settlement boundary.
	withSavepointExpectError(t, tx, func() error {
		_, err := tx.ExecContext(ctx, `INSERT INTO finance_provider_evidence
 (id,provider_instance_id,external_event_id,payload_sha256,evidence_kind,settlement_instruction_id,
 provider_reference,gross_amount_minor,provider_fee_minor,currency,occurred_at,received_at)
 VALUES ('00000000-0000-0000-0000-0000000f46ff',$1::uuid,'invalid-gross',$2,'SETTLEMENT_EXECUTED',$3::uuid,
 'ci-b/incorrect-gross',19999,300,'RUB',now(),now())`, financeTestProviderB, digest("b"), instructionID)
		return err
	})

	assertPayoutReview := func(wantStatus, wantReason string) {
		t.Helper()
		queue, err := financePayoutReviewTx(ctx, tx, "")
		if err != nil {
			t.Fatal(err)
		}
		for _, item := range queue.Items {
			if item.InstructionID != instructionID {
				continue
			}
			if wantStatus == "" || item.OrderID != financeTestOrderID || item.Status != wantStatus || item.Reason != wantReason || item.AmountMinor != "18000" || item.Currency != "RUB" {
				t.Fatalf("wrong payout review item: %+v, want %s/%s", item, wantStatus, wantReason)
			}
			return
		}
		if wantStatus != "" {
			t.Fatalf("payout missing from operator review: %+v", queue)
		}
	}
	assertPayoutReview("", "")
	// Settlement is the prerequisite to revealing or authorizing a payout.
	withSavepoint(t, tx, func() {
		eligible := true
		readiness := ev("PAYOUT_ELIGIBILITY", 0, 0)
		readiness.PayoutEligible, readiness.ComplianceEvidenceRef = &eligible, "provider-kyc/settlement-proof"
		if d, err := record(financeTestProviderB, "proof-eligibility", digest("a"), readiness); err != nil || d.ReasonCode != "PAYOUT_SETTLEMENT_EVIDENCE_MISSING" {
			t.Fatalf("eligibility without settlement: %+v %v", d, err)
		}
		assertPayoutReview("BLOCKED", "PAYOUT_SETTLEMENT_EVIDENCE_MISSING")
		queue, err := financePayoutReviewTx(ctx, tx, "")
		if err != nil || len(queue.Items) != 1 || queue.Items[0].DispatchStatus != "AUTHORIZATION_BLOCKED" ||
			queue.Items[0].DispatchAttempts != 0 || queue.Items[0].BankObservation != nil {
			t.Fatalf("blocked payout must be visible before any instruction or outgoing identity: %+v %v", queue, err)
		}
		if _, err := record(financeTestProviderB, "wrong-settlement-total", digest("b"), ev("SETTLEMENT_EXECUTED", 19999, 300)); !errors.Is(err, ErrFinanceEvidenceInvalid) {
			t.Fatalf("wrong settlement total accepted: %v", err)
		}
		receipt := time.Now().UTC()
		if _, err := recordFinanceEvidenceTx(ctx, tx, financeTestProviderB, "future-settlement", digest("b"),
			ev("SETTLEMENT_EXECUTED", 20000, 300), receipt.Add(time.Minute), receipt); !errors.Is(err, ErrFinanceEvidenceInvalid) {
			t.Fatalf("settlement future to receipt accepted: %v", err)
		}
		status, err := readFinanceOrderStatusTx(ctx, tx, financeTestOrderID, financeTestSpecialistID)
		if err != nil || status == nil || status.SettlementStatus != "INSTRUCTED" || status.PayoutStatus != "BLOCKED" {
			t.Fatalf("incorrect settlement promoted readiness: %+v %v", status, err)
		}
		if d, err := record(financeTestProviderB, "verified-settlement", digest("b"), ev("SETTLEMENT_EXECUTED", 20000, 300)); err != nil || !d.Accepted {
			t.Fatalf("correct settlement did not recover: %+v %v", d, err)
		}
		assertOutbox(t, tx, "finance-payout-requested:"+instructionID)
		status, err = readFinanceOrderStatusTx(ctx, tx, financeTestOrderID, financeTestSpecialistID)
		if err != nil || status == nil || status.SettlementStatus != "PROVIDER_SETTLED" || status.PayoutStatus != "INSTRUCTED" {
			t.Fatalf("verified settlement was not shown as awaiting the payout: %+v %v", status, err)
		}
	})

	// Future eligibility is neither current user permission nor recovery input.
	// Retain older historical rows for audit without authorizing an instruction.
	withSavepoint(t, tx, func() {
		if _, err := record(financeTestProviderB, "t-settled", digest("a"), ev("SETTLEMENT_EXECUTED", 20000, 300)); err != nil {
			t.Fatal(err)
		}
		allowed := true
		proof := ev("PAYOUT_ELIGIBILITY", 0, 0)
		proof.PayoutEligible, proof.ComplianceEvidenceRef = &allowed, "kyc/eligible"
		receipt := time.Now().UTC()
		if _, err := recordFinanceEvidenceTx(ctx, tx, financeTestProviderB, "t-future", digest("b"),
			proof, receipt.Add(time.Minute), receipt); !errors.Is(err, ErrFinanceEvidenceInvalid) {
			t.Fatalf("future eligibility could authorize an outgoing instruction: %v", err)
		}
		insertLegacy := func() error {
			_, err := tx.ExecContext(ctx, `
INSERT INTO finance_provider_evidence
 (id,provider_instance_id,external_event_id,payload_sha256,evidence_kind,settlement_instruction_id,
  provider_reference,gross_amount_minor,provider_fee_minor,currency,occurred_at,received_at,payout_eligible,compliance_evidence_ref)
 VALUES ('00000000-0000-0000-0000-0000000f46f8',$1::uuid,'t-future-legacy',$2,'PAYOUT_ELIGIBILITY',$3::uuid,
         'ci-b/t-future-legacy',0,0,'RUB',$4,$5,true,'kyc/future')
`, financeTestProviderB, digest("c"), instructionID, receipt.Add(time.Minute), receipt)
			return err
		}
		withSavepointExpectError(t, tx, insertLegacy)
		mustExec(t, tx, "ALTER TABLE finance_provider_evidence DROP CONSTRAINT finance_eligibility_receipt_chronology")
		if err := insertLegacy(); err != nil {
			t.Fatal(err)
		}
		if reason, err := reevaluatePayoutTx(ctx, tx, instructionID, receipt); err != nil || reason != "" {
			t.Fatalf("historical invalid eligibility was recovered as current: %q %v", reason, err)
		}
		status, err := readFinanceOrderStatusTx(ctx, tx, financeTestOrderID, financeTestSpecialistID)
		if err != nil || status == nil || status.PayoutStatus != "AWAITING_PROVIDER_ELIGIBILITY" {
			t.Fatalf("specialist saw a payout instruction without eligible evidence: %+v %v", status, err)
		}
		withSavepoint(t, tx, func() {
			if _, err := tx.ExecContext(ctx, `
INSERT INTO finance_payout_decisions
 (id,idempotency_key,settlement_instruction_id,eligibility_evidence_id,settlement_evidence_id,decision,
  reason_code,execution_owner,beneficiary_ref,amount_minor,currency,decided_at)
SELECT '00000000-0000-0000-0000-0000000f46f7','payout:t-future',s.id,'00000000-0000-0000-0000-0000000f46f8',
       e.id,'ALLOW','PAYOUT_INSTRUCTION_READY','EXTERNAL_PROVIDER',s.beneficiary_ref,s.beneficiary_amount_minor,s.currency,clock_timestamp()
FROM finance_settlement_instructions s
JOIN finance_verified_settlement_evidence e ON e.settlement_instruction_id=s.id
WHERE s.id=$1::uuid
`, instructionID); err != nil {
				t.Fatal(err)
			}
			status, err := readFinanceOrderStatusTx(ctx, tx, financeTestOrderID, financeTestSpecialistID)
			if err != nil || status == nil || status.SettlementStatus != "PROVIDER_SETTLED" || status.PayoutStatus != "BLOCKED" ||
				status.PayoutReasonCode != "PAYOUT_PROVIDER_ELIGIBILITY_NOT_CONFIRMED" {
				t.Fatalf("specialist saw the wrong reason for the invalid eligibility: %+v %v", status, err)
			}
		})
		// A genuine receipt still schedules the payout once, despite the old row.
		if d, err := record(financeTestProviderB, "t-actual", digest("d"), proof); err != nil || d.ReasonCode != "PAYOUT_INSTRUCTION_READY" {
			t.Fatalf("current eligibility did not recover: %+v %v", d, err)
		}
		assertOutbox(t, tx, "finance-payout-requested:"+instructionID)
	})

	// An authorization created before settlement verification is immutable,
	// but must not keep presenting an unproven payout as ready or paid.
	withSavepoint(t, tx, func() {
		mustExec(t, tx, "ALTER TABLE finance_provider_evidence DISABLE TRIGGER finance_provider_evidence_guard")
		if _, err := tx.ExecContext(ctx, `
INSERT INTO finance_provider_evidence
 (id,provider_instance_id,external_event_id,payload_sha256,evidence_kind,settlement_instruction_id,
  provider_reference,gross_amount_minor,provider_fee_minor,currency,occurred_at,received_at,payout_eligible,compliance_evidence_ref)
 VALUES ('00000000-0000-0000-0000-0000000f46fc',$1::uuid,'legacy-under-settled',$2,'SETTLEMENT_EXECUTED',$3::uuid,
         'ci-b/legacy-under-settled',19999,300,'RUB',now(),now(),NULL,NULL),
        ('00000000-0000-0000-0000-0000000f46fd',$1::uuid,'legacy-eligible',$2,'PAYOUT_ELIGIBILITY',$3::uuid,
         'ci-b/legacy-eligible',0,0,'RUB',now(),now(),true,'provider-kyc/legacy');
`, financeTestProviderB, digest("a"), instructionID); err != nil {
			t.Fatal(err)
		}
		if _, err := tx.ExecContext(ctx, `
INSERT INTO finance_payout_decisions
 (id,idempotency_key,settlement_instruction_id,eligibility_evidence_id,settlement_evidence_id,decision,
  reason_code,execution_owner,beneficiary_ref,amount_minor,currency,decided_at)
SELECT '00000000-0000-0000-0000-0000000f46fb','payout:legacy-bad',id,'00000000-0000-0000-0000-0000000f46fd',
       '00000000-0000-0000-0000-0000000f46fc','ALLOW','PAYOUT_INSTRUCTION_READY','EXTERNAL_PROVIDER',
       beneficiary_ref,beneficiary_amount_minor,currency,now()
FROM finance_settlement_instructions WHERE id=$1::uuid
`, instructionID); err != nil {
			t.Fatal(err)
		}
		if _, err := tx.ExecContext(ctx, `
INSERT INTO finance_provider_evidence
 (id,provider_instance_id,external_event_id,payload_sha256,evidence_kind,settlement_instruction_id,
  provider_reference,gross_amount_minor,provider_fee_minor,currency,occurred_at,received_at)
 VALUES ('00000000-0000-0000-0000-0000000f46fa',$1::uuid,'legacy-paid',$2,'PAYOUT_EXECUTED',$3::uuid,
         'ci-b/legacy-paid',18000,0,'RUB',now(),now())
`, financeTestProviderB, digest("b"), instructionID); err != nil {
			t.Fatal(err)
		}
		mustExec(t, tx, "ALTER TABLE finance_provider_evidence ENABLE TRIGGER finance_provider_evidence_guard")
		check := func() {
			t.Helper()
			status, err := readFinanceOrderStatusTx(ctx, tx, financeTestOrderID, financeTestSpecialistID)
			if err != nil || status == nil || status.PayoutStatus != "BLOCKED" ||
				status.PayoutReasonCode != "PAYOUT_SETTLEMENT_EVIDENCE_MISSING" || status.ReconciliationOutcome != "NOT_RECONCILED" {
				t.Fatalf("historic authorization without its own verified settlement was still effective: %+v %v", status, err)
			}
			assertPayoutReview("BLOCKED", "PAYOUT_SETTLEMENT_EVIDENCE_MISSING")
		}
		check()
		if _, err := record(financeTestProviderB, "verified-after-legacy", digest("c"), ev("SETTLEMENT_EXECUTED", 20000, 300)); err != nil {
			t.Fatal(err)
		}
		// New evidence cannot retroactively repair a different authorization
		// or silently send the same historical payout a second time.
		check()
		if _, err := record(financeTestProviderB, "paid-on-legacy", digest("d"), ev("PAYOUT_EXECUTED", 18000, 0)); !errors.Is(err, ErrFinanceEvidenceInvalid) {
			t.Fatalf("payout confirmation accepted on unsupported decision: %v", err)
		}
	})

	// 5. Idempotent provider intake.
	if d, err := record(financeTestProviderB, "b-settled-1", digest("1"), ev("SETTLEMENT_EXECUTED", 20000, 300)); err != nil || !d.Accepted {
		t.Fatalf("settlement evidence not accepted: %+v %v", d, err)
	}
	if d, err := record(financeTestProviderB, "b-settled-1", digest("1"), ev("SETTLEMENT_EXECUTED", 20000, 300)); err != nil || d.Accepted || d.ReasonCode != "FINANCE_EVIDENCE_DUPLICATE" {
		t.Fatalf("duplicate evidence created a second effect: %+v %v", d, err)
	}
	if _, err := record(financeTestProviderB, "b-settled-1", digest("2"), ev("SETTLEMENT_EXECUTED", 20000, 999)); !errors.Is(err, ErrFinanceEvidenceConflict) {
		t.Fatalf("conflicting replay must be rejected: %v", err)
	}

	// Provider-executed settlement is not proof of a payout.
	if settled, err := readFinanceOrderStatusTx(ctx, tx, financeTestOrderID, financeTestClientID); err != nil ||
		settled == nil || settled.SettlementStatus != "PROVIDER_SETTLED" ||
		settled.PayoutStatus == "PROVIDER_PAID_OUT" {
		t.Fatalf("settlement evidence prematurely marked payout complete: %+v %v", settled, err)
	}

	// A signed payout notification alone is not authorization to pay.
	// Reject premature confirmations, unexpected amounts and other providers.
	if _, err := record(financeTestProviderB, "b-premature-paid", digest("e"), ev("PAYOUT_EXECUTED", 18000, 0)); !errors.Is(err, ErrFinanceEvidenceInvalid) {
		t.Fatalf("payout without authorized instruction accepted: %v", err)
	}
	// 5. Payout blocked without provider eligibility, then instructed once.
	notEligible, eligible := false, true
	blocked := ev("PAYOUT_ELIGIBILITY", 0, 0)
	blocked.PayoutEligible = &notEligible
	if d, err := record(financeTestProviderB, "b-elig-1", digest("3"), blocked); err != nil || d.ReasonCode != "PAYOUT_PROVIDER_ELIGIBILITY_NOT_CONFIRMED" {
		t.Fatalf("payout must stay blocked: %+v %v", d, err)
	}
	assertPayoutReview("BLOCKED", "PAYOUT_PROVIDER_ELIGIBILITY_NOT_CONFIRMED")
	blockedQueue, err := financePayoutReviewTx(ctx, tx, "")
	if err != nil || len(blockedQueue.Items) != 1 || blockedQueue.Items[0].DispatchStatus != "AUTHORIZATION_BLOCKED" || blockedQueue.Items[0].DispatchAttempts != 0 {
		t.Fatalf("operator did not receive preauthorization blocker: %+v %v", blockedQueue, err)
	}
	allowed := ev("PAYOUT_ELIGIBILITY", 0, 0)
	allowed.PayoutEligible, allowed.ComplianceEvidenceRef = &eligible, "provider-kyc/ci-b/specialist-r4"
	if d, err := record(financeTestProviderB, "b-elig-2", digest("4"), allowed); err != nil || d.ReasonCode != "PAYOUT_INSTRUCTION_READY" {
		t.Fatalf("payout not instructed: %+v %v", d, err)
	}
	if d, err := record(financeTestProviderB, "b-elig-3", digest("5"), allowed); err != nil || d.ReasonCode != "PAYOUT_ALREADY_INSTRUCTED" {
		t.Fatalf("second payout instruction issued: %+v %v", d, err)
	}
	assertOutbox(t, tx, "finance-payout-requested:"+instructionID)
	assertDispatch := func(want string, attempts int) {
		t.Helper()
		queue, err := financePayoutReviewTx(ctx, tx, "")
		if err != nil {
			t.Fatal(err)
		}
		for _, item := range queue.Items {
			if item.InstructionID == instructionID {
				if item.Status != "INSTRUCTED" || item.DispatchStatus != want || item.DispatchAttempts != attempts {
					t.Fatalf("wrong payout dispatch review: %+v, want %s/%d without bank confirmation", item, want, attempts)
				}
				return
			}
		}
		t.Fatal("instructed payout missing from operator queue")
	}
	key := "finance-payout-requested:" + instructionID
	setDispatch := func(statement string) {
		t.Helper()
		if _, err := tx.Exec(statement, key); err != nil {
			t.Fatal(err)
		}
	}
	assertDispatch("DELIVERY_PENDING", 0)
	withSavepoint(t, tx, func() {
		setDispatch("UPDATE outbox_events SET attempts=1 WHERE idempotency_key=$1")
		assertDispatch("DELIVERY_RETRY_PENDING", 1)
		setDispatch("UPDATE outbox_events SET delivery_status='DELIVERED',delivered_at=now() WHERE idempotency_key=$1")
		assertDispatch("DELIVERY_RECEIPT_MISSING", 1)
	})
	assertFinanceGatewayReceipt(t, tx, key)
	assertDispatch("GATEWAY_RECEIPT_PENDING_ACK", 0)
	withSavepoint(t, tx, func() {
		setDispatch("UPDATE outbox_events SET delivery_status='DELIVERED',delivered_at=now(),attempts=1 WHERE idempotency_key=$1")
		assertDispatch("GATEWAY_RECEIPT_CONFIRMED", 1)
	})
	if awaiting, err := readFinanceOrderStatusTx(ctx, tx, financeTestOrderID, financeTestClientID); err != nil ||
		awaiting == nil || awaiting.PayoutStatus != "INSTRUCTED" ||
		awaiting.ReconciliationOutcome != "NOT_RECONCILED" {
		t.Fatalf("payout instruction presented as completed payout: %+v %v", awaiting, err)
	}
	assertPayoutReview("INSTRUCTED", "PAYOUT_INSTRUCTION_READY")
	// A stable cursor never repeats an instruction; invalid or missing
	// cursors must not masquerade as an empty successful review.
	assertAfterInstruction := func() {
		t.Helper()
		page, err := financePayoutReviewTx(ctx, tx, instructionID)
		if err != nil {
			t.Fatal(err)
		}
		for _, row := range page.Items {
			if row.InstructionID == instructionID {
				t.Fatal("payout cursor repeated the boundary")
			}
		}
	}
	assertAfterInstruction()
	// Prove the actual SQL page boundary with 21 independent paid and
	// fulfilled consultations, not mock rows from a second financial model.
	withSavepoint(t, tx, func() {
		for i := 1; i <= 20; i++ {
			prefix := fmt.Sprintf("00000%03x", 0x900+i)
			copyFixture := strings.ReplaceAll(string(fixture), "0000000f", prefix)
			copyFixture = strings.Replace(copyFixture, "interval '1 hour'", fmt.Sprintf("interval '%d hours'", 1+3*i), 1)
			copyFixture = strings.Replace(copyFixture, "interval '2 hours'", fmt.Sprintf("interval '%d hours'", 2+3*i), 1)
			for _, ref := range []string{"pay-attempt-r4", "ci-b/attempt-r4", "ci-b-r4-captured", "provider-event-r4-captured",
				"ci-r4-capture", "corr-r4-finance-ci", "room/r4-ci", "provider-evidence/r4-", "r4-fact-"} {
				copyFixture = strings.ReplaceAll(copyFixture, ref, fmt.Sprintf("%s-%d", ref, i))
			}
			mustExec(t, tx, copyFixture)
			order := strings.ReplaceAll(financeTestOrderID, "0000000f", prefix)
			settle, err := settleOrderTx(ctx, tx, order, now)
			if err != nil || settle.Status != "INSTRUCTED" {
				t.Fatalf("page fixture settlement %d: %+v %v", i, settle, err)
			}
			p := FinanceEvidencePayload{EvidenceKind: "SETTLEMENT_EXECUTED", SettlementInstructionID: settle.SettlementInstructionID,
				ProviderReference: fmt.Sprintf("ci-page-%d-settled", i), GrossAmountMinor: 20000, ProviderFeeMinor: 300, Currency: "RUB"}
			if _, err := record(financeTestProviderB, p.ProviderReference, fmt.Sprintf("sha256:%064x", 1000+i), p); err != nil {
				t.Fatal(err)
			}
			p = FinanceEvidencePayload{EvidenceKind: "PAYOUT_ELIGIBILITY", SettlementInstructionID: settle.SettlementInstructionID,
				ProviderReference: fmt.Sprintf("ci-page-%d-eligible", i), PayoutEligible: &eligible,
				ComplianceEvidenceRef: fmt.Sprintf("ci-page-%d-kyc", i), Currency: "RUB"}
			if d, err := record(financeTestProviderB, p.ProviderReference, fmt.Sprintf("sha256:%064x", 2000+i), p); err != nil || d.ReasonCode != "PAYOUT_INSTRUCTION_READY" {
				t.Fatalf("page fixture payout %d: %+v %v", i, d, err)
			}
		}
		first, err := financePayoutReviewTx(ctx, tx, "")
		if err != nil || first.ObservedCandidates != 21 || len(first.Items) != 20 || first.NextCursor == "" {
			t.Fatalf("first payout page: %+v %v", first, err)
		}
		second, err := financePayoutReviewTx(ctx, tx, first.NextCursor)
		if err != nil || second.ObservedCandidates != 1 || len(second.Items) != 1 || second.NextCursor != "" {
			t.Fatalf("second payout page: %+v %v", second, err)
		}
		for _, row := range first.Items {
			if row.InstructionID == second.Items[0].InstructionID {
				t.Fatal("payout review repeated a row across pages")
			}
		}
		// One provider's outgoing receipt must never pay a second order,
		// even when both orders have valid decisions and the same amount.
		other := second.Items[0]
		if other.InstructionID == instructionID {
			other = first.Items[0]
		}
		proof := ev("PAYOUT_EXECUTED", 18000, 0)
		proof.ProviderReference = "ci-b/unique-outgoing-payout"
		if _, err := record(financeTestProviderB, "receipt-first", digest("a"), proof); err != nil {
			t.Fatal(err)
		}
		if _, err := record(financeTestProviderB, "receipt-repeat", digest("b"), proof); err != nil {
			t.Fatalf("same settlement observation must remain admissible: %v", err)
		}
		proof.SettlementInstructionID = other.InstructionID
		withSavepointExpectError(t, tx, func() error {
			_, err := record(financeTestProviderB, "receipt-other-order", digest("c"), proof)
			if !errors.Is(err, ErrFinanceEvidenceConflict) {
				t.Fatalf("cross-order receipt did not fail as provider evidence conflict: %v", err)
			}
			return err
		})
		var confirmed int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM finance_authorized_payout_evidence WHERE settlement_instruction_id=$1::uuid`, other.InstructionID).Scan(&confirmed); err != nil || confirmed != 0 {
			t.Fatalf("other settlement incorrectly presented paid: %d %v", confirmed, err)
		}
		proof.ProviderReference = "ci-b/different-outgoing-payout"
		if _, err := record(financeTestProviderB, "receipt-other-real", digest("d"), proof); err != nil {
			t.Fatalf("independent receipt must be admissible: %v", err)
		}
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM finance_authorized_payout_evidence WHERE settlement_instruction_id=$1::uuid`, other.InstructionID).Scan(&confirmed); err != nil || confirmed != 1 {
			t.Fatalf("genuine other payout not recognized: %d %v", confirmed, err)
		}
	})
	// An authentic incoming payment identifier is not an outgoing payout receipt.
	// The signed provider ingestion path and direct SQL constraint both fail closed.
	incoming := ev("PAYOUT_EXECUTED", 18000, 0)
	incoming.ProviderReference = " ci-b/attempt-r4 "
	withSavepointExpectError(t, tx, func() error {
		_, err := record(financeTestProviderB, "capture-is-not-payout", digest("f"), incoming)
		if !errors.Is(err, ErrFinanceEvidenceInvalid) {
			t.Fatalf("incoming capture accepted as a payout: %v", err)
		}
		return err
	})
	withSavepoint(t, tx, func() {
		// Simulate data from before migration 178 in this rolled-back fixture.
		// No existing production evidence is edited or deleted by the migration.
		mustExec(t, tx, "ALTER TABLE finance_provider_evidence DISABLE TRIGGER finance_payout_incoming_reference")
		if _, err := record(financeTestProviderB, "historical-capture-is-not-payout", digest("f"), incoming); err != nil {
			t.Fatal(err)
		}
		mustExec(t, tx, "ALTER TABLE finance_provider_evidence ENABLE TRIGGER finance_payout_incoming_reference")
		status, err := readFinanceOrderStatusTx(ctx, tx, financeTestOrderID, financeTestSpecialistID)
		if err != nil || status == nil || status.PayoutStatus != "BLOCKED" || status.PayoutReasonCode != "PAYOUT_INCOMING_REFERENCE_REUSED" {
			t.Fatalf("historical incoming reference shown as paid: %+v %v", status, err)
		}
		var confirmed int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM finance_authorized_payout_evidence WHERE settlement_instruction_id=$1::uuid`, instructionID).Scan(&confirmed); err != nil || confirmed != 0 {
			t.Fatalf("incoming proof remained in reconciliation evidence: %d %v", confirmed, err)
		}
	})
	for _, bad := range []string{"not-a-cursor", "00000000-0000-0000-0000-00000000ffff"} {
		if _, err := financePayoutReviewTx(ctx, tx, bad); err == nil {
			t.Fatal("invalid payout cursor returned a successful review")
		}
	}
	if _, err := record(financeTestProviderB, "b-wrong-paid", digest("e"), ev("PAYOUT_EXECUTED", 17999, 0)); !errors.Is(err, ErrFinanceEvidenceInvalid) {
		t.Fatalf("mismatched external payout amount accepted: %v", err)
	}
	if _, err := record(financeTestProviderA, "a-wrong-paid", digest("e"), ev("PAYOUT_EXECUTED", 18000, 0)); !errors.Is(err, ErrFinanceEvidenceInvalid) {
		t.Fatalf("other provider's payout accepted: %v", err)
	}
	if _, err := record(financeTestProviderB, "b-wrong-currency", digest("e"), FinanceEvidencePayload{
		EvidenceKind: "PAYOUT_EXECUTED", SettlementInstructionID: instructionID,
		ProviderReference: "bank/foreign-currency", GrossAmountMinor: 18000, Currency: "USD",
	}); !errors.Is(err, ErrFinanceEvidenceInvalid) {
		t.Fatalf("wrong payout currency accepted: %v", err)
	}
	// A receipt cannot attest to a payout that has not happened yet, even
	// when the provider, amount and payout authorization all match.
	received := time.Now().UTC()
	if _, err := recordFinanceEvidenceTx(ctx, tx, financeTestProviderB, "b-future-payout", digest("f"),
		ev("PAYOUT_EXECUTED", 18000, 0), received.Add(time.Minute), received); !errors.Is(err, ErrFinanceEvidenceInvalid) {
		t.Fatalf("future-dated payout confirmation accepted: %v", err)
	}

	// The same rule protects direct ingestion. The view must also hide any
	// older invalid evidence without mutating its append-only source row.
	insertFuturePayout := func() error {
		_, err := tx.ExecContext(ctx, `
INSERT INTO finance_provider_evidence
 (id, provider_instance_id, external_event_id, payload_sha256, evidence_kind, settlement_instruction_id,
  provider_reference, gross_amount_minor, provider_fee_minor, currency, occurred_at, received_at)
VALUES ('00000000-0000-0000-0000-0000000f46fe', $1::uuid, 'b-legacy-future-payout', $2,
        'PAYOUT_EXECUTED', $3::uuid, 'ci-b/legacy-future-payout', 18000, 0, 'RUB', $4, $5)`,
			financeTestProviderB, digest("f"), instructionID, received.Add(time.Minute), received)
		return err
	}
	withSavepointExpectError(t, tx, func() error {
		err := insertFuturePayout()
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != "23514" || pgErr.ConstraintName != "finance_payout_receipt_chronology" {
			t.Fatalf("direct insertion did not enforce payout chronology: %v", err)
		}
		return err
	})
	withSavepoint(t, tx, func() {
		// Model an invalid row carried forward by the NOT VALID migration.
		// Rolling back the savepoint restores both the constraint and fixtures.
		mustExec(t, tx, "ALTER TABLE finance_provider_evidence DROP CONSTRAINT finance_payout_receipt_chronology")
		if err := insertFuturePayout(); err != nil {
			t.Fatal(err)
		}
		status, err := readFinanceOrderStatusTx(ctx, tx, financeTestOrderID, financeTestSpecialistID)
		if err != nil || status == nil || status.PayoutStatus != "INSTRUCTED" {
			t.Fatalf("future payout already in the ledger was shown as paid: %+v %v", status, err)
		}
		if _, err := record(financeTestProviderB, "b-future-statement", digest("f"), ev("STATEMENT_LINE", 20000, 300)); err != nil {
			t.Fatal(err)
		}
		report, err := reconcileProviderTx(ctx, tx, financeTestProviderB, now.Add(-time.Hour), now.Add(time.Hour), time.Now().UTC())
		if err != nil || report.Pending != 1 || report.Matched != 0 {
			t.Fatalf("future payout already in the ledger was reconciled: %+v %v", report, err)
		}
		migration := func(name string) {
			t.Helper()
			data, err := os.ReadFile(filepath.Join("..", "..", "migrations", name))
			if err != nil {
				t.Fatal(err)
			}
			mustExec(t, tx, string(data))
		}
		// First create the immutable result as the old worker would have
		// done, then upgrade and retry the same reconciliation period.
		migration("000169_finance_payout_occurrence_boundary.sql")
		baseline, baselineRecheck := adminCounts()
		start, end := now.Add(-time.Hour), now.Add(time.Hour)
		oldRun, err := reconcileProviderTx(ctx, tx, financeTestProviderB, start, end, time.Now().UTC())
		if err != nil || oldRun.Matched != 1 {
			t.Fatalf("failed to reproduce the old matched result: %+v %v", oldRun, err)
		}
		if matched, recheck := adminCounts(); matched != baseline+1 || recheck != baselineRecheck {
			t.Fatalf("historically accepted payout was not visible in admin report: matched=%d recheck=%d", matched, recheck)
		}
		migration("000170_finance_payout_receipt_chronology.sql")
		if matched, recheck := adminCounts(); matched != baseline || recheck != baselineRecheck+1 {
			t.Fatalf("admin report did not move invalid evidence to recheck: matched=%d recheck=%d", matched, recheck)
		}
		currentRun, err := reconcileProviderTx(ctx, tx, financeTestProviderB, start, end, time.Now().UTC())
		if err != nil || currentRun.RunID != oldRun.RunID || currentRun.Matched != 0 || currentRun.Mismatched != 0 || currentRun.Pending != 1 {
			t.Fatalf("retry treated an invalid historical result as finished: %+v %v", currentRun, err)
		}
		// Even outside the new reporting window, the old result cannot
		// suppress reconciliation of the authorized payout.
		if _, err := recordFinanceEvidenceTx(ctx, tx, financeTestProviderB, "b-corrected-payout", digest("f"),
			ev("PAYOUT_EXECUTED", 18000, 0), received, received); err != nil {
			t.Fatal(err)
		}
		newRun, err := reconcileProviderTx(ctx, tx, financeTestProviderB, now.Add(time.Minute), end, time.Now().UTC())
		if err != nil || newRun.RunID == oldRun.RunID || newRun.Matched != 1 || newRun.Pending != 0 {
			t.Fatalf("next period did not recover against valid proof: %+v %v", newRun, err)
		}
		if matched, recheck := adminCounts(); matched != baseline+1 || recheck != baselineRecheck {
			t.Fatalf("admin report did not clear recheck after valid proof: matched=%d recheck=%d", matched, recheck)
		}
	})

	// Historical evidence can predate the authorization even if its amount
	// matches. A later ALLOW must not promote it to a confirmed payout.
	historical := now.Add(-time.Minute)
	if _, err := recordFinanceEvidenceTx(ctx, tx, financeTestProviderB, "b-historical-payout", digest("e"),
		ev("PAYOUT_EXECUTED", 18000, 0), historical, historical); err != nil {
		t.Fatal(err)
	}
	// A delayed delivery does not turn a pre-authorization payout into a
	// current payout, even when provider, amount and currency all match.
	if _, err := recordFinanceEvidenceTx(ctx, tx, financeTestProviderB, "b-delayed-payout", digest("f"),
		ev("PAYOUT_EXECUTED", 18000, 0), historical, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	if status, err := readFinanceOrderStatusTx(ctx, tx, financeTestOrderID, financeTestSpecialistID); err != nil ||
		status == nil || status.PayoutStatus != "INSTRUCTED" {
		t.Fatalf("historical payout was shown as authorized: %+v %v", status, err)
	}

	withSavepoint(t, tx, func() {
		if _, err := record(financeTestProviderB, "b-historical-statement", digest("f"), ev("STATEMENT_LINE", 20000, 300)); err != nil {
			t.Fatal(err)
		}
		report, err := reconcileProviderTx(ctx, tx, financeTestProviderB, now.Add(-time.Hour), now.Add(time.Hour), now)
		if err != nil || report.Pending != 1 || report.Matched != 0 {
			t.Fatalf("historical payout was reconciled: %+v %v", report, err)
		}
	})
	withSavepoint(t, tx, func() {
		if _, err := recordFinanceEvidenceTx(ctx, tx, financeTestProviderB, "b-old-rejection", digest("f"),
			ev("PAYOUT_FAILED", 18000, 0), historical, time.Now().UTC()); err != nil {
			t.Fatal(err)
		}
		if _, err := record(financeTestProviderB, "b-other-amount-rejection", digest("f"), ev("PAYOUT_FAILED", 17999, 0)); err != nil {
			t.Fatal(err)
		}
		status, err := readFinanceOrderStatusTx(ctx, tx, financeTestOrderID, financeTestSpecialistID)
		if err != nil || status == nil || status.PayoutStatus != "INSTRUCTED" {
			t.Fatalf("unmatched rejection changed payout status: %+v %v", status, err)
		}
		if _, err := record(financeTestProviderB, "b-matched-rejection", digest("f"), ev("PAYOUT_FAILED", 18000, 0)); err != nil {
			t.Fatal(err)
		}
		status, err = readFinanceOrderStatusTx(ctx, tx, financeTestOrderID, financeTestSpecialistID)
		if err != nil || status == nil || status.PayoutStatus != "BLOCKED" || status.PayoutReasonCode != "PAYOUT_PROVIDER_REJECTED" {
			t.Fatalf("specialist did not see the provider rejection: %+v %v", status, err)
		}
		assertPayoutReview("BLOCKED", "PAYOUT_PROVIDER_REJECTED")
	})
	withSavepoint(t, tx, func() {
		audit := func(wantStatus, wantReason string) {
			t.Helper()
			view, err := readFinanceOrderStatusTx(ctx, tx, financeTestOrderID, financeTestSpecialistID)
			if err != nil || view == nil || view.PayoutStatus != wantStatus || view.PayoutReasonCode != wantReason {
				t.Fatalf("latest eligibility/payout projection: want %s/%s; got %+v (%v)", wantStatus, wantReason, view, err)
			}
			assertOutbox(t, tx, "finance-payout-requested:"+instructionID)
			if wantStatus == "PROVIDER_PAID_OUT" {
				assertPayoutReview("", "")
			} else {
				assertPayoutReview(wantStatus, wantReason)
			}
		}
		if _, err := recordFinanceEvidenceTx(ctx, tx, financeTestProviderB, "b-delayed-old-ineligible", digest("f"),
			blocked, now, time.Now().UTC()); err != nil {
			t.Fatal(err)
		}
		audit("INSTRUCTED", "PAYOUT_INSTRUCTION_READY")

		// The provider reports a current loss of eligibility, not a failed
		// payout. A previously formed instruction is not current evidence.
		paidAt := time.Now().UTC()
		if _, err := record(financeTestProviderB, "b-current-ineligible", digest("f"), blocked); err != nil {
			t.Fatal(err)
		}
		audit("BLOCKED", "PAYOUT_PROVIDER_ELIGIBILITY_REVOKED")

		// Restored eligibility does not submit a second payout instruction.
		if d, err := record(financeTestProviderB, "b-restored-eligibility", digest("f"), allowed); err != nil || d.ReasonCode != "PAYOUT_ALREADY_INSTRUCTED" {
			t.Fatalf("restored eligibility reissued payout: %+v %v", d, err)
		}
		audit("INSTRUCTED", "PAYOUT_INSTRUCTION_READY")
		if _, err := record(financeTestProviderB, "b-current-ineligible-again", digest("f"), blocked); err != nil {
			t.Fatal(err)
		}
		audit("BLOCKED", "PAYOUT_PROVIDER_ELIGIBILITY_REVOKED")

		// A genuine bank receipt of prior execution can arrive after a
		// newer eligibility update. Show the receipt, not the current hold.
		if _, err := recordFinanceEvidenceTx(ctx, tx, financeTestProviderB, "b-delayed-actual-payment", digest("f"),
			ev("PAYOUT_EXECUTED", 18000, 0), paidAt, time.Now().UTC()); err != nil {
			t.Fatal(err)
		}
		audit("PROVIDER_PAID_OUT", "PAYOUT_INSTRUCTION_READY")
	})
	if _, err := record(financeTestProviderB, "b-paid-1", digest("6"), ev("PAYOUT_EXECUTED", 18000, 0)); err != nil {
		t.Fatal(err)
	}

	if _, err := record(financeTestProviderB, "b-late-rejection", digest("f"), ev("PAYOUT_FAILED", 18000, 0)); err != nil {
		t.Fatal(err)
	}

	// Payout confirmation alone cannot claim matched bank reconciliation.
	if paid, err := readFinanceOrderStatusTx(ctx, tx, financeTestOrderID, financeTestClientID); err != nil ||
		paid == nil || paid.PayoutStatus != "PROVIDER_PAID_OUT" ||
		paid.ReconciliationOutcome != "NOT_RECONCILED" {
		t.Fatalf("payout status did not preserve missing statement boundary: %+v %v", paid, err)
	}

	assertPayoutReview("", "")
	assertAfterInstruction() // a now-confirmed row is still a valid cursor

	// 6. Missing evidence survives a retry of the same durable run.
	start, end := now.Add(-time.Hour), now.Add(time.Hour)
	pendingReport, err := reconcileProviderTx(ctx, tx, financeTestProviderB, start, end, now)
	if err != nil || pendingReport.Pending != 1 || pendingReport.Matched != 0 {
		t.Fatalf("missing statement was not pending: %+v %v", pendingReport, err)
	}
	pendingAgain, err := reconcileProviderTx(ctx, tx, financeTestProviderB, start, end, now)
	if err != nil || pendingAgain.RunID != pendingReport.RunID || pendingAgain.Pending != 1 {
		t.Fatalf("pending reconciliation disappeared on replay: %+v %v", pendingAgain, err)
	}
	// A future-dated bank statement cannot confirm a completed payout's
	// reconciliation or hide a later real statement that arrives in order.
	statementReceived := time.Now().UTC()
	futureStatement := statementReceived.Add(time.Hour)
	if _, err := recordFinanceEvidenceTx(ctx, tx, financeTestProviderB, "b-future-statement",
		digest("f"), ev("STATEMENT_LINE", 20000, 300), futureStatement, statementReceived); !errors.Is(err, ErrFinanceEvidenceInvalid) {
		t.Fatalf("statement dated after receipt was accepted: %v", err)
	}
	withSavepoint(t, tx, func() {
		// Model an audited row carried over from before the NOT VALID check.
		mustExec(t, tx, "ALTER TABLE finance_provider_evidence DROP CONSTRAINT finance_statement_receipt_chronology")
		if _, err := tx.ExecContext(ctx, `
INSERT INTO finance_provider_evidence (id,provider_instance_id,external_event_id,payload_sha256,
  evidence_kind,settlement_instruction_id,provider_reference,gross_amount_minor,provider_fee_minor,currency,occurred_at,received_at)
VALUES ('00000000-0000-0000-0000-0000000f46fb',$1::uuid,'legacy-future-statement',$2,
        'STATEMENT_LINE',$3::uuid,'ci-b/legacy-future-statement',20000,999,'RUB',$4,$5)`,
			financeTestProviderB, digest("f"), instructionID, futureStatement, statementReceived); err != nil {
			t.Fatal(err)
		}
		wait, err := reconcileProviderTx(ctx, tx, financeTestProviderB, start, end, now)
		if err != nil || wait.Pending != 1 || wait.Matched+wait.Mismatched != 0 {
			t.Fatalf("legacy statement changed reconciliation without proof: %+v %v", wait, err)
		}
		if _, err := record(financeTestProviderB, "b-valid-after-legacy", digest("7"), ev("STATEMENT_LINE", 20000, 300)); err != nil {
			t.Fatal(err)
		}
		real, err := reconcileProviderTx(ctx, tx, financeTestProviderB, start, end, time.Now().UTC())
		if err != nil || real.Matched != 1 || real.Pending+real.Mismatched != 0 {
			t.Fatalf("a real statement did not finish reconciliation: %+v %v", real, err)
		}
		status, err := readFinanceOrderStatusTx(ctx, tx, financeTestOrderID, financeTestSpecialistID)
		if err != nil || status == nil || status.PayoutStatus != "PROVIDER_PAID_OUT" || status.ReconciliationOutcome != "MATCHED" {
			t.Fatalf("specialist did not see reconciled confirmed payout: %+v %v", status, err)
		}
	})
	if _, err := record(financeTestProviderB, "b-statement-1", digest("7"), ev("STATEMENT_LINE", 20000, 300)); err != nil {
		t.Fatal(err)
	}
	report, err := reconcileProviderTx(ctx, tx, financeTestProviderB, start, end, now)
	if err != nil || report.RunID != pendingReport.RunID || report.Matched != 1 || report.Mismatched != 0 || report.Pending != 0 {
		t.Fatalf("reconciliation did not match: %+v %v", report, err)
	}
	again, err := reconcileProviderTx(ctx, tx, financeTestProviderB, start, end, now)
	if err != nil || again.RunID != report.RunID || again.Matched != 1 {
		t.Fatalf("reconciliation replay rewrote history: %+v %v", again, err)
	}
	status, err := readFinanceOrderStatusTx(ctx, tx, financeTestOrderID, financeTestClientID)
	if err != nil || status == nil || status.RevenueAssurance != "PASS" || status.PayoutStatus != "PROVIDER_PAID_OUT" {
		t.Fatalf("revenue chain did not converge: %+v %v", status, err)
	}
	if s, err := readFinanceOrderStatusTx(ctx, tx, financeTestOrderID, financeTestSpecialistID); err != nil || s == nil {
		t.Fatalf("specialist cannot read own payout status: %v", err)
	}
	if s, err := readFinanceOrderStatusTx(ctx, tx, financeTestOrderID, "00000000-0000-0000-0000-00000000ffff"); err != nil || s != nil {
		t.Fatalf("finance status leaked to unrelated identity: %+v %v", s, err)
	}

	// The receipt time can precede an earlier reconciliation decision
	// even when the new statement became visible only after that decision
	// (for example, provider ingestion and reconciliation overlap).
	withSavepoint(t, tx, func() {
		oldDecision := now.Add(5 * time.Minute)
		oldRun, err := reconcileProviderTx(ctx, tx, financeTestProviderB, start, end.Add(time.Second), oldDecision)
		if err != nil || oldRun.Matched != 1 {
			t.Fatalf("initial decision not recorded: %+v %v", oldRun, err)
		}
		corrected, err := record(financeTestProviderB, "b-visible-after-tick", digest("e"), ev("STATEMENT_LINE", 20000, 310))
		if err != nil || !corrected.Accepted {
			t.Fatalf("corrected statement not recorded: %+v %v", corrected, err)
		}
		var received time.Time
		if err := tx.QueryRowContext(ctx, `SELECT received_at FROM finance_verified_statement_evidence WHERE id=$1::uuid`, corrected.EvidenceID).Scan(&received); err != nil || !received.Before(oldDecision) {
			t.Fatalf("fixture correction must have a receipt older than the prior decision: %v %v", received, err)
		}
		if status, err := readFinanceOrderStatusTx(ctx, tx, financeTestOrderID, financeTestSpecialistID); err != nil ||
			status == nil || status.ReconciliationOutcome != "NOT_RECONCILED" || status.PayoutStatus != "PROVIDER_PAID_OUT" {
			t.Fatalf("older receipt should invalidate the match, but not the payout: %+v %v", status, err)
		}
		nextStart, nextEnd := now.Add(time.Minute), end.Add(time.Hour)
		rechecked, err := reconcileProviderTx(ctx, tx, financeTestProviderB, nextStart, nextEnd, oldDecision.Add(time.Minute))
		if err != nil || rechecked.Mismatched != 1 || rechecked.Pending+rechecked.Matched != 0 {
			t.Fatalf("next period skipped proved newer statement with older receipt: %+v %v", rechecked, err)
		}
		var used string
		if err := tx.QueryRowContext(ctx, `SELECT statement_evidence_id::text FROM finance_reconciliation_results
			WHERE run_id=$1::uuid AND settlement_instruction_id=$2::uuid`, rechecked.RunID, instructionID).Scan(&used); err != nil || used != corrected.EvidenceID {
			t.Fatalf("recheck used the wrong statement: %q %v", used, err)
		}
		if status, err := readFinanceOrderStatusTx(ctx, tx, financeTestOrderID, financeTestSpecialistID); err != nil ||
			status == nil || status.ReconciliationOutcome != "MISMATCH" || status.PayoutStatus != "PROVIDER_PAID_OUT" {
			t.Fatalf("specialist did not see reconciled discrepancy: %+v %v", status, err)
		}
		quiet, err := reconcileProviderTx(ctx, tx, financeTestProviderB, nextEnd, nextEnd.Add(time.Hour), oldDecision.Add(2*time.Minute))
		if err != nil || quiet.Pending+quiet.Matched+quiet.Mismatched != 0 {
			t.Fatalf("next period recreated an unchanged reconciliation: %+v %v", quiet, err)
		}
	})

	// The initial statement has no explicit fee payer. It cannot authorize closure.
	var contributionReady bool
	if err := tx.QueryRowContext(ctx, `SELECT ready FROM finance_contribution_sources WHERE order_id=$1::uuid`, financeTestOrderID).Scan(&contributionReady); err != nil || contributionReady {
		t.Fatalf("unknown fee payer must block closure: %v %v", contributionReady, err)
	}

	// 7. Provider statement mismatch becomes a typed discrepancy, not drift.
	time.Sleep(2 * time.Millisecond)
	priorMatches, priorRecheck := adminCounts()
	if _, err := record(financeTestProviderB, "b-statement-2", digest("8"), ev("STATEMENT_LINE", 20000, 350)); err != nil {
		t.Fatal(err)
	}
	// Marketplace and operations consume the same projection. Keep the
	// settlement in their denominator, but never count the stale match.
	var pendingCount, staleMatches int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FILTER (WHERE reconciliation_id IS NULL),
       count(*) FILTER (WHERE outcome='MATCHED')
  FROM finance_current_settlement_reconciliation WHERE settlement_id=$1::uuid`, instructionID).
		Scan(&pendingCount, &staleMatches); err != nil || pendingCount != 1 || staleMatches != 0 {
		t.Fatalf("new statement not pending across readers: pending=%d stale=%d err=%v", pendingCount, staleMatches, err)
	}
	if matches, recheck := adminCounts(); matches != priorMatches-1 || recheck != priorRecheck+1 {
		t.Fatalf("admin counted both a stale match and a recheck: matches=%d (was %d), recheck=%d (was %d)", matches, priorMatches, recheck, priorRecheck)
	}
	// A newer statement invalidates the displayed match before the next
	// reconciliation run. This must not revoke the proved payout.
	if fresh, err := readFinanceOrderStatusTx(ctx, tx, financeTestOrderID, financeTestSpecialistID); err != nil ||
		fresh == nil || fresh.PayoutStatus != "PROVIDER_PAID_OUT" || fresh.ReconciliationOutcome != "NOT_RECONCILED" ||
		fresh.RevenueAssurance == "PASS" {
		t.Fatalf("new statement left a misleading payout reconciliation: %+v %v", fresh, err)
	}
	mismatch, err := reconcileProviderTx(ctx, tx, financeTestProviderB, start, end.Add(time.Minute), now.Add(time.Minute))
	if err != nil || mismatch.Mismatched != 1 {
		t.Fatalf("mismatch not typed: %+v %v", mismatch, err)
	}
	if status, err := readFinanceOrderStatusTx(ctx, tx, financeTestOrderID, financeTestClientID); err != nil || status.RevenueAssurance != "PASS_WITH_EXCEPTION" {
		t.Fatalf("typed mismatch not surfaced: %+v %v", status, err)
	}

	// The finance status and marketplace consume the same latest-result view.
	var projectedOutcome string
	var projectedCount int
	if err := tx.QueryRowContext(ctx, `SELECT count(*),max(outcome)
  FROM finance_current_settlement_reconciliation WHERE settlement_id=$1::uuid`, instructionID).
		Scan(&projectedCount, &projectedOutcome); err != nil || projectedCount != 1 || projectedOutcome != "MISMATCH" {
		t.Fatalf("latest reconciliation projection: count=%d outcome=%s err=%v", projectedCount, projectedOutcome, err)
	}

	// 7b. Discrepancy resolution is typed, operator-granted and append-only.
	var discrepancyID string
	if err := tx.QueryRowContext(ctx, `
SELECT d.id::text FROM finance_reconciliation_discrepancies d
  JOIN finance_reconciliation_results r ON r.id = d.result_id
 WHERE r.settlement_instruction_id = $1::uuid`, instructionID).Scan(&discrepancyID); err != nil {
		t.Fatal(err)
	}
	if open, err := listOpenFinanceDiscrepanciesTx(ctx, tx, 10); err != nil || len(open) != 1 || open[0].DiscrepancyID != discrepancyID || open[0].ProviderFeeMinor != 350 {
		t.Fatalf("open discrepancy queue wrong: %+v %v", open, err)
	}
	if exact, err := readFinanceDiscrepancy(ctx, tx, discrepancyID); err != nil || exact.DiscrepancyID != discrepancyID || exact.State != "OPEN" {
		t.Fatalf("exact open readback: %+v %v", exact, err)
	}
	if _, err := readFinanceDiscrepancy(ctx, tx, "00000000-0000-0000-0000-000000000001"); !errors.Is(err, finance.ErrDiscrepancyNotFound) {
		t.Fatalf("missing discrepancy was inferred as resolved: %v", err)
	}
	const operatorID = "00000000-0000-0000-0000-0000000f4800"
	resolveAt := now.Add(3 * time.Minute)
	request := func(key, kind string) FinanceDiscrepancyResolutionRequest {
		return FinanceDiscrepancyResolutionRequest{DiscrepancyID: discrepancyID, IdempotencyKey: key, Kind: kind,
			Reason: "provider re-issued statement line", EvidenceRefs: []string{"ticket/fin-ops-1"},
			OperatorID: operatorID, StepUpSessionRef: "session:ci-ops", AuditRef: "audit/ci-ops-1", ResolvedAt: resolveAt}
	}
	mustExec(t, tx, `INSERT INTO identities (id) VALUES ('`+operatorID+`')`)
	if _, err := resolveFinanceDiscrepancyTx(ctx, tx, request("k-0", "OPERATIONAL_EXCEPTION_ACCEPTED")); !errors.Is(err, ErrFinanceOperatorNotGranted) {
		t.Fatalf("ungranted operator resolved discrepancy: %v", err)
	}
	mustExec(t, tx, `INSERT INTO finance_operator_grants VALUES ('00000000-0000-0000-0000-0000000f4801','`+operatorID+`',
  'FINANCE_DISCREPANCY_RESOLVE','ci-ops','ci://grant', now() - interval '1 day')`)
	if _, err := resolveFinanceDiscrepancyTx(ctx, tx, request("k-1", "WRITE_OFF")); !errors.Is(err, ErrFinanceResolutionInvalid) {
		t.Fatalf("untyped resolution accepted: %v", err)
	}
	if _, err := resolveFinanceDiscrepancyTx(ctx, tx, request("k-1", "PROVIDER_CORRECTION_CONFIRMED")); !errors.Is(err, ErrFinanceResolutionInvalid) {
		t.Fatalf("provider correction without evidence accepted: %v", err)
	}
	withSavepoint(t, tx, func() {
		mustExec(t, tx, `INSERT INTO finance_operator_grant_revocations VALUES ('00000000-0000-0000-0000-0000000f4802',
  '00000000-0000-0000-0000-0000000f4801','ci-ops','rotation', now())`)
		if _, err := resolveFinanceDiscrepancyTx(ctx, tx, request("k-r", "OPERATIONAL_EXCEPTION_ACCEPTED")); !errors.Is(err, ErrFinanceOperatorNotGranted) {
			t.Fatalf("revoked operator resolved discrepancy: %v", err)
		}
	})
	correction, err := record(financeTestProviderB, "b-statement-3", digest("c"), ev("STATEMENT_LINE", 20000, 300))
	if err != nil {
		t.Fatal(err)
	}
	stale := request("k-2", "PROVIDER_CORRECTION_CONFIRMED")
	var mismatchStatementID string
	if err := tx.QueryRowContext(ctx, `SELECT r.statement_evidence_id::text FROM finance_reconciliation_results r
  JOIN finance_reconciliation_discrepancies d ON d.result_id = r.id WHERE d.id=$1::uuid`, discrepancyID).Scan(&mismatchStatementID); err != nil {
		t.Fatal(err)
	}
	stale.ProviderEvidenceID = mismatchStatementID
	if _, err := resolveFinanceDiscrepancyTx(ctx, tx, stale); !errors.Is(err, ErrFinanceResolutionInvalid) {
		t.Fatalf("correction reusing mismatching statement accepted: %v", err)
	}
	withSavepoint(t, tx, func() {
		rerun, err := reconcileProviderTx(ctx, tx, financeTestProviderB, start, end.Add(2*time.Minute), now.Add(2*time.Minute))
		if err != nil || rerun.Matched != 1 {
			t.Fatalf("corrected statement did not reconcile: %+v %v", rerun, err)
		}
		var matchedID string
		if err := tx.QueryRowContext(ctx, `SELECT id::text FROM finance_reconciliation_results WHERE run_id=$1::uuid`, rerun.RunID).Scan(&matchedID); err != nil {
			t.Fatal(err)
		}
		superseded := request("k-s", "SUPERSEDED_BY_MATCHED_RECONCILIATION")
		superseded.SupersedingResultID = matchedID
		if r, err := resolveFinanceDiscrepancyTx(ctx, tx, superseded); err != nil || r.Kind != "SUPERSEDED_BY_MATCHED_RECONCILIATION" {
			t.Fatalf("supersession not recorded: %+v %v", r, err)
		}
	})
	fixed := request("k-3", "PROVIDER_CORRECTION_CONFIRMED")
	fixed.ProviderEvidenceID = correction.EvidenceID
	resolution, err := resolveFinanceDiscrepancyTx(ctx, tx, fixed)
	if err != nil || resolution.Replayed || resolution.ResolvedBy != operatorID {
		t.Fatalf("provider correction not recorded: %+v %v", resolution, err)
	}
	if again, err := resolveFinanceDiscrepancyTx(ctx, tx, fixed); err != nil || !again.Replayed || again.ResolutionID != resolution.ResolutionID {
		t.Fatalf("resolution replay not idempotent: %+v %v", again, err)
	}
	// Replays of the same economic decision may have a fresh authorization
	// audit/step-up session, but may never silently change stored evidence.
	freshAudit := fixed
	freshAudit.AuditRef = "audit/ci-ops-retry"
	freshAudit.StepUpSessionRef = "session:ci-ops-retry"
	if replay, err := resolveFinanceDiscrepancyTx(ctx, tx, freshAudit); err != nil || !replay.Replayed {
		t.Fatalf("authenticated repeat with fresh audit was not idempotent: %+v %v", replay, err)
	}
	for name, mutate := range map[string]func(*FinanceDiscrepancyResolutionRequest){
		"reason":         func(r *FinanceDiscrepancyResolutionRequest) { r.Reason = "different provider correction rationale" },
		"evidence":       func(r *FinanceDiscrepancyResolutionRequest) { r.EvidenceRefs = []string{"ticket/other-review"} },
		"evidence-added": func(r *FinanceDiscrepancyResolutionRequest) { r.EvidenceRefs = append(r.EvidenceRefs, "ticket/extra") },
		"evidence-order": func(r *FinanceDiscrepancyResolutionRequest) {
			r.EvidenceRefs = []string{"ticket/extra", "ticket/fin-ops-1"}
		},
	} {
		conflicting := fixed
		mutate(&conflicting)
		if _, err := resolveFinanceDiscrepancyTx(ctx, tx, conflicting); !errors.Is(err, ErrFinanceResolutionConflict) {
			t.Fatalf("idempotency replay changed %s without conflict: %v", name, err)
		}
	}
	if _, err := resolveFinanceDiscrepancyTx(ctx, tx, request("k-4", "OPERATIONAL_EXCEPTION_ACCEPTED")); !errors.Is(err, ErrFinanceDiscrepancyAlreadyResolved) {
		t.Fatalf("second resolution accepted: %v", err)
	}
	conflict := fixed
	conflict.Kind, conflict.ProviderEvidenceID = "OPERATIONAL_EXCEPTION_ACCEPTED", ""
	if _, err := resolveFinanceDiscrepancyTx(ctx, tx, conflict); !errors.Is(err, ErrFinanceResolutionConflict) {
		t.Fatalf("idempotency key reuse with new content accepted: %v", err)
	}
	withSavepointExpectError(t, tx, func() error {
		_, err := tx.ExecContext(ctx, `UPDATE finance_discrepancy_resolutions SET kind='OPERATIONAL_EXCEPTION_ACCEPTED'`)
		return err
	})
	assertOutbox(t, tx, "finance-discrepancy-resolved:"+discrepancyID)
	assertFinanceGatewayReceipt(t, tx, "finance-discrepancy-opened:"+discrepancyID)
	assertFinanceGatewayReceipt(t, tx, "finance-discrepancy-resolved:"+discrepancyID)
	if status, err := readFinanceOrderStatusTx(ctx, tx, financeTestOrderID, financeTestClientID); err != nil ||
		status.DiscrepancyStatus != "RESOLVED" || status.DiscrepancyResolution != "PROVIDER_CORRECTION_CONFIRMED" {
		t.Fatalf("resolution not surfaced in status: %+v %v", status, err)
	}
	if open, err := listOpenFinanceDiscrepanciesTx(ctx, tx, 10); err != nil || len(open) != 0 {
		t.Fatalf("resolved discrepancy still queued: %+v %v", open, err)
	}

	if exact, err := readFinanceDiscrepancy(ctx, tx, discrepancyID); err != nil || exact.State != "RESOLVED" {
		t.Fatalf("exact resolved readback after append: %+v %v", exact, err)
	}

	// 8. Chargeback is a linked, append-only effect bounded by the settled amount.
	if d, err := record(financeTestProviderB, "b-chargeback-1", digest("9"), ev("DISPUTE_CHARGEBACK", 5000, 0)); err != nil || d.ReasonCode != "FINANCE_DISPUTE_RECORDED" {
		t.Fatalf("chargeback not recorded: %+v %v", d, err)
	}
	withSavepointExpectError(t, tx, func() error {
		_, err := record(financeTestProviderB, "b-chargeback-2", digest("b"), ev("DISPUTE_CHARGEBACK", 20000, 0))
		return err
	})
	withSavepointExpectError(t, tx, func() error {
		_, err := tx.ExecContext(ctx, `UPDATE finance_settlement_instructions SET platform_fee_minor = 0 WHERE id=$1::uuid`, instructionID)
		return err
	})
	var originalCapture int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM payment_effects WHERE attempt_id='00000000-0000-0000-0000-0000000f4470' AND effect_kind='CAPTURED'`).Scan(&originalCapture); err != nil || originalCapture != 1 {
		t.Fatalf("dispute rewrote original payment facts: %d %v", originalCapture, err)
	}

	// 9. Non-custodial schema: no balance/wallet/custody columns in finance tables.
	var custodial int
	if err := tx.QueryRowContext(ctx, `
SELECT count(*) FROM information_schema.columns
 WHERE table_name LIKE 'finance\_%' AND column_name ~ '(balance|wallet|custody|escrow)'`).Scan(&custodial); err != nil || custodial != 0 {
		t.Fatalf("finance schema contains custodial columns: %d %v", custodial, err)
	}
}

func mustExec(t *testing.T, tx *sql.Tx, statement string) {
	t.Helper()
	if _, err := tx.Exec(statement); err != nil {
		t.Fatal(err)
	}
}

func withSavepoint(t *testing.T, tx *sql.Tx, body func()) {
	t.Helper()
	mustExec(t, tx, "SAVEPOINT finance_probe")
	body()
	mustExec(t, tx, "ROLLBACK TO SAVEPOINT finance_probe")
	mustExec(t, tx, "RELEASE SAVEPOINT finance_probe")
}

func withSavepointExpectError(t *testing.T, tx *sql.Tx, body func() error) {
	t.Helper()
	mustExec(t, tx, "SAVEPOINT finance_probe")
	if err := body(); err == nil {
		t.Fatal("finance invariant violation was accepted")
	}
	mustExec(t, tx, "ROLLBACK TO SAVEPOINT finance_probe")
	mustExec(t, tx, "RELEASE SAVEPOINT finance_probe")
}

func assertOutbox(t *testing.T, tx *sql.Tx, key string) {
	t.Helper()
	var count int
	if err := tx.QueryRow(`SELECT count(*) FROM outbox_events WHERE idempotency_key=$1 AND delivery_status='PENDING'`, key).Scan(&count); err != nil || count != 1 {
		t.Fatalf("outbox event %s missing: %d %v", key, count, err)
	}
}

// Exercise the migrated gateway constraint using actual Finance outbox rows.
// The following status assertions still require separate provider evidence.
// This tests the database boundary, not the gateway's HTTP authentication.
func assertFinanceGatewayReceipt(t *testing.T, tx *sql.Tx, key string) {
	t.Helper()
	result, err := tx.Exec(`INSERT INTO event_gateway_receipts
 (event_id,idempotency_key,event_type,aggregate_ref,payload_digest)
 SELECT event_id,idempotency_key,event_type,aggregate_ref,repeat('a',64)
 FROM outbox_events WHERE idempotency_key=$1 AND producer='finance-r4'`, key)
	if err != nil {
		t.Fatal(err)
	}
	if n, err := result.RowsAffected(); err != nil || n != 1 {
		t.Fatalf("Finance gateway receipt for %s: rows=%d err=%v", key, n, err)
	}
}
