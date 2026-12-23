package runtimepostgres

// R4 Financial Completion runtime (non-custodial).
//
// APGIC derives commission/allocation from the immutable Order economic
// snapshot, emits provider-executed settlement/payout instructions through the
// transactional outbox (delivered by the existing outbox worker / connector
// gateway), records signed provider evidence idempotently, reconciles provider
// statements against ledger-backed facts and records disputes as linked,
// append-only effects. No method here holds, moves or nets funds.

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/connector"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/eventspine"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/finance"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/persistentid"
)

const (
	financeTimeout = 5 * time.Second

	// Demand attribution is not yet modelled on Orders (R10 growth lane), so
	// marketplace-intermediary orders are attributed to the organic source.
	// Any other platform role has no configured source and fails closed.
	financeOrganicDemandSource = "MARKETPLACE_ORGANIC"
	financeConsultationProduct = "consultation_booking"
)

var financeBankDealPattern = regexp.MustCompile(`^[0-9]{1,32}$`)
var financeUUIDPattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

var (
	ErrFinanceEvidenceInvalid  = errors.New("finance provider evidence is invalid")
	ErrFinanceEvidenceConflict = errors.New("finance provider event id reused with different content")
	ErrFinanceNotFound         = errors.New("finance record not found")
)

// Academy sales must never be interpreted as completed consultations.
// The R4 settlement/payout path is consultation-only until a governed
// course-specific Finance reconciliation and provider capability exist.
var ErrFinanceAcademySettlementBlocked = errors.New("academy sale cannot use consultation settlement")

type FinanceSettlementOutcome struct {
	OrderID                 string `json:"order_id"`
	Status                  string `json:"status"` // INSTRUCTED, ALREADY_INSTRUCTED, HELD
	ReasonCode              string `json:"reason_code,omitempty"`
	SettlementInstructionID string `json:"settlement_instruction_id,omitempty"`
}

type FinanceEvidencePayload struct {
	EvidenceKind            string `json:"evidence_kind"`
	SettlementInstructionID string `json:"settlement_instruction_id"`
	ProviderReference       string `json:"provider_reference"`
	GrossAmountMinor        int64  `json:"gross_amount_minor"`
	ProviderFeeMinor        int64  `json:"provider_fee_minor"`
	Currency                string `json:"currency"`
	PayoutEligible          *bool  `json:"payout_eligible,omitempty"`
	ComplianceEvidenceRef   string `json:"compliance_evidence_ref,omitempty"`
	CostCategory            string `json:"cost_category,omitempty"`
	PlatformPaidFeeMinor    *int64 `json:"platform_paid_fee_minor,omitempty"`
	BankPayoutDecisionID    string `json:"bank_payout_decision_id,omitempty"`
	BankDealID              string `json:"bank_deal_id,omitempty"`
	BankOrderID             string `json:"bank_order_id,omitempty"`
	BankPaymentID           string `json:"bank_payment_id,omitempty"`
	BankStatus              string `json:"bank_status,omitempty"`
	BankObservationSource   string `json:"bank_observation_source,omitempty"`
}

type FinanceEvidenceDecision = finance.EvidenceDecision

type FinanceReconciliationReport struct {
	RunID      string `json:"run_id"`
	Matched    int    `json:"matched"`
	Mismatched int    `json:"mismatched"`
	Pending    int    `json:"pending"`
}

type FinanceOrderStatus = finance.OrderStatus

// ---------------------------------------------------------------- settlement

// SettleCompletedConsultations is the orchestration entrypoint: every Order
// whose consultation is COMPLETED and whose payment is captured with a ledger
// fact, and that has no instruction, is reconsidered on a bounded cadence.
func (c *Checker) SettleCompletedConsultations(ctx context.Context, limit int) ([]FinanceSettlementOutcome, error) {
	if c == nil || c.db == nil {
		return nil, errors.New("postgres checker is not initialized")
	}
	if limit <= 0 || limit > 1000 {
		return nil, errors.New("finance settlement batch must be within 1..1000")
	}
	ids, err := c.financeSettlementCandidates(ctx, limit)
	if err != nil {
		return nil, err
	}
	outcomes := make([]FinanceSettlementOutcome, 0, len(ids))
	var cycleErr error
	for _, orderID := range ids {
		if ctx.Err() != nil {
			return outcomes, errors.Join(cycleErr, ctx.Err())
		}
		claimed, err := c.deferSettlementAttempt(ctx, orderID)
		if err != nil {
			cycleErr = errors.Join(cycleErr, fmt.Errorf("schedule settlement %s: %w", orderID, err))
			continue
		}
		if !claimed {
			continue
		}
		outcome, err := c.SettleOrder(ctx, orderID)
		if err != nil {
			cycleErr = errors.Join(cycleErr, fmt.Errorf("settlement %s: %w", orderID, err))
			continue
		}
		outcomes = append(outcomes, outcome)
	}
	return outcomes, cycleErr
}

func (c *Checker) financeSettlementCandidates(ctx context.Context, limit int) ([]string, error) {
	queryCtx, cancel := context.WithTimeout(ctx, financeTimeout)
	defer cancel()
	rows, err := c.db.QueryContext(queryCtx, financeCandidateSQL, limit)
	if err != nil {
		return nil, fmt.Errorf("query finance settlement candidates: %w", err)
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

const financeCandidateSQL = `
SELECT o.id::text
  FROM orders o
  LEFT JOIN finance_settlement_retry_schedule retry ON retry.order_id = o.id
 WHERE EXISTS (SELECT 1 FROM consultation_sessions s WHERE s.booking_id = o.booking_id AND s.state = 'COMPLETED')
   AND EXISTS (SELECT 1 FROM payment_attempts a JOIN payment_effects e ON e.attempt_id = a.id AND e.effect_kind = 'CAPTURED'
               WHERE a.order_id = o.id AND a.state = 'SUCCEEDED')
   AND NOT EXISTS (SELECT 1 FROM academy_courses ac WHERE ac.product_id = o.product_id)
   AND NOT EXISTS (SELECT 1 FROM finance_settlement_instructions i WHERE i.order_id = o.id)
   AND NOT EXISTS (SELECT 1 FROM finance_settlement_holds h WHERE h.order_id = o.id AND h.reason_code = 'REFUNDED_BEFORE_SETTLEMENT')
   AND (retry.retry_after IS NULL OR retry.retry_after <= clock_timestamp())
 ORDER BY retry.retry_after NULLS FIRST, o.captured_at, o.id
 LIMIT $1`

// A durable scheduling claim is not permission to move money. The canonical
// settlement transaction still checks all financial and provider invariants.
func (c *Checker) deferSettlementAttempt(ctx context.Context, orderID string) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, financeTimeout)
	defer cancel()
	return deferSettlementAttemptTx(ctx, c.db, orderID)
}

type settlementScheduler interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

func deferSettlementAttemptTx(ctx context.Context, db settlementScheduler, orderID string) (bool, error) {
	result, err := db.ExecContext(ctx, `INSERT INTO finance_settlement_retry_schedule(order_id, retry_after)
VALUES ($1::uuid, clock_timestamp()+interval '5 minutes')
ON CONFLICT(order_id) DO UPDATE SET retry_after=EXCLUDED.retry_after
WHERE finance_settlement_retry_schedule.retry_after<=clock_timestamp()`, orderID)
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n == 1, err
}

func (c *Checker) SettleOrder(ctx context.Context, orderID string) (FinanceSettlementOutcome, error) {
	txCtx, cancel := context.WithTimeout(ctx, financeTimeout)
	defer cancel()
	tx, err := c.db.BeginTx(txCtx, nil)
	if err != nil {
		return FinanceSettlementOutcome{}, fmt.Errorf("begin finance settlement: %w", err)
	}
	defer tx.Rollback()
	outcome, err := settleOrderTx(txCtx, tx, orderID, time.Now().UTC())
	if err != nil {
		return FinanceSettlementOutcome{}, err
	}
	if err := tx.Commit(); err != nil {
		return FinanceSettlementOutcome{}, fmt.Errorf("commit finance settlement: %w", err)
	}
	return outcome, nil
}

type financeOrderFacts struct {
	OrderID, BookingID, Currency, CommissionPolicyVersion, PlatformRole, BeneficiaryRef string
	AmountMinor, CommissionMinor                                                        int64
	SessionID, CompletionEvidenceRef                                                    string
	AttemptID, EffectID, LedgerEntryID, CaptureEvidenceRef                              string
	ProviderConfigID, ProviderInstanceID, Jurisdiction                                  string
}

func loadFinanceOrderFactsTx(ctx context.Context, tx *sql.Tx, orderID string) (financeOrderFacts, error) {
	var f financeOrderFacts
	var completion sql.NullString
	err := tx.QueryRowContext(ctx, `
SELECT o.id::text, o.booking_id::text, o.currency, o.commission_policy_version, o.platform_role,
       o.payout_beneficiary_ref, o.amount_minor, o.commission_minor,
       s.id::text,
       (SELECT f.evidence_ref FROM consultation_lifecycle_facts f
         WHERE f.session_id = s.id AND f.fact_type = 'ENDED'
         ORDER BY f.occurred_at DESC, f.id DESC LIMIT 1),
       a.id::text, e.id::text, e.ledger_entry_id::text, e.provider_evidence_ref,
       d.provider_config_id::text, p.provider_instance_id::text, d.jurisdiction_code
  FROM orders o
  JOIN consultation_sessions s ON s.booking_id = o.booking_id AND s.state = 'COMPLETED'
  JOIN payment_attempts a ON a.order_id = o.id AND a.state = 'SUCCEEDED'
  JOIN payment_effects e ON e.attempt_id = a.id AND e.effect_kind = 'CAPTURED'
  JOIN payment_routing_decisions d ON d.id = a.routing_decision_id
  JOIN payment_provider_config_versions p ON p.id = d.provider_config_id
 WHERE o.id = $1::uuid
   AND NOT EXISTS (SELECT 1 FROM academy_courses ac WHERE ac.product_id=o.product_id)`, orderID).Scan(
		&f.OrderID, &f.BookingID, &f.Currency, &f.CommissionPolicyVersion, &f.PlatformRole,
		&f.BeneficiaryRef, &f.AmountMinor, &f.CommissionMinor,
		&f.SessionID, &completion,
		&f.AttemptID, &f.EffectID, &f.LedgerEntryID, &f.CaptureEvidenceRef,
		&f.ProviderConfigID, &f.ProviderInstanceID, &f.Jurisdiction,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return f, ErrFinanceNotFound
	}
	if err != nil {
		return f, fmt.Errorf("load finance order facts: %w", err)
	}
	f.CompletionEvidenceRef = completion.String
	return f, nil
}

func settleOrderTx(ctx context.Context, tx *sql.Tx, orderID string, now time.Time) (FinanceSettlementOutcome, error) {
	if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtext('finance-settle:' || $1))`, orderID); err != nil {
		return FinanceSettlementOutcome{}, fmt.Errorf("lock finance settlement: %w", err)
	}
	outcome := FinanceSettlementOutcome{OrderID: orderID}
	// Direct SettleOrder calls and replays must not bypass the batch filter.
	// Even a pre-existing instruction cannot authorize another payout attempt
	// through consultation Finance for a product now bound to Academy.
	var academySale bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS (
 SELECT 1 FROM orders o JOIN academy_courses c ON c.product_id=o.product_id
 WHERE o.id=$1::uuid)`, orderID).Scan(&academySale); err != nil {
		return outcome, fmt.Errorf("classify finance order: %w", err)
	}
	if academySale {
		return outcome, ErrFinanceAcademySettlementBlocked
	}
	var existing string
	err := tx.QueryRowContext(ctx, `SELECT id::text FROM finance_settlement_instructions WHERE order_id = $1::uuid`, orderID).Scan(&existing)
	if err == nil {
		outcome.Status, outcome.SettlementInstructionID = "ALREADY_INSTRUCTED", existing
		return outcome, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return outcome, fmt.Errorf("read settlement instruction: %w", err)
	}

	facts, err := loadFinanceOrderFactsTx(ctx, tx, orderID)
	if err != nil {
		return outcome, err
	}
	hold := func(reason string) (FinanceSettlementOutcome, error) {
		id, err := persistentid.FromRef("finance-settlement-hold", orderID+"/"+reason)
		if err != nil {
			return outcome, err
		}
		if _, err := tx.ExecContext(ctx, `
INSERT INTO finance_settlement_holds (id, order_id, reason_code, observed_at)
VALUES ($1::uuid, $2::uuid, $3, $4) ON CONFLICT (order_id, reason_code) DO NOTHING`,
			id, orderID, reason, now); err != nil {
			return outcome, fmt.Errorf("record settlement hold: %w", err)
		}
		outcome.Status, outcome.ReasonCode = "HELD", reason
		return outcome, nil
	}

	// Serialize with refund admission, which locks the original payment attempt.
	if _, err := tx.ExecContext(ctx, `SELECT id FROM payment_attempts WHERE id=$1::uuid FOR UPDATE`, facts.AttemptID); err != nil {
		return outcome, err
	}
	var refunded, refundPending bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM refund_requests WHERE order_id = $1::uuid AND state = 'SUCCEEDED'),
		EXISTS (SELECT 1 FROM refund_requests WHERE order_id=$1::uuid AND state IN ('REQUESTED','SENT','PENDING','AMBIGUOUS'))`, orderID).Scan(&refunded, &refundPending); err != nil {
		return outcome, fmt.Errorf("read refund state: %w", err)
	}
	if refunded {
		return hold("REFUNDED_BEFORE_SETTLEMENT")
	}
	if refundPending {
		return hold("REFUND_PENDING")
	}

	demandSource := ""
	if facts.PlatformRole == "MARKETPLACE_INTERMEDIARY" {
		demandSource = financeOrganicDemandSource
	}
	rules, ruleIDs, err := financeCommissionRulesTx(ctx, tx, facts.CommissionPolicyVersion, facts.Currency)
	if err != nil {
		return outcome, err
	}
	snapshot, err := finance.CalculateCommission(finance.CommissionContext{
		OrderID:      orderID,
		DemandSource: demandSource,
		ProductRef:   financeConsultationProduct,
		Jurisdiction: facts.Jurisdiction,
		AmountMinor:  facts.AmountMinor,
		Currency:     facts.Currency,
	}, rules)
	if errors.Is(err, finance.ErrCommissionPolicyNotConfigured) || (err != nil && demandSource == "") {
		return hold("POLICY_NOT_CONFIGURED")
	}
	if err != nil {
		return hold("POLICY_SNAPSHOT_MISMATCH")
	}
	if snapshot.CommissionMinor != facts.CommissionMinor {
		return hold("POLICY_SNAPSHOT_MISMATCH")
	}

	profile, profileID, err := financeProviderProfileTx(ctx, tx, facts.ProviderConfigID, now)
	if errors.Is(err, ErrFinanceNotFound) {
		return hold("PROVIDER_PROFILE_MISSING")
	}
	if err != nil {
		return outcome, err
	}
	if strings.TrimSpace(facts.CompletionEvidenceRef) == "" {
		return outcome, errors.New("completed consultation lacks provider completion evidence")
	}

	instructionID, err := persistentid.FromRef("finance-settlement", orderID)
	if err != nil {
		return outcome, err
	}
	instruction, err := finance.BuildSettlementInstruction(finance.SettlementContext{
		InstructionID:              instructionID,
		IdempotencyKey:             "settlement:" + orderID,
		OrderID:                    orderID,
		PaymentAttemptID:           facts.AttemptID,
		OriginalProviderID:         facts.ProviderConfigID,
		AmountMinor:                facts.AmountMinor,
		Currency:                   facts.Currency,
		CaptureLedgerEntryRef:      facts.LedgerEntryID,
		CaptureProviderEvidenceRef: facts.CaptureEvidenceRef,
		CompletionEvidenceRef:      facts.CompletionEvidenceRef,
		PayoutBeneficiaryRef:       facts.BeneficiaryRef,
		Commission:                 snapshot,
	}, profile)
	switch {
	case errors.Is(err, finance.ErrProviderCapability):
		return hold("PROVIDER_CAPABILITY_MISSING")
	case errors.Is(err, finance.ErrProviderAffinity):
		return hold("PROVIDER_AFFINITY_VIOLATION")
	case err != nil:
		return outcome, err
	}

	snapshotID, err := persistentid.FromRef("finance-commission", orderID)
	if err != nil {
		return outcome, err
	}
	ruleID := ruleIDs[snapshot.PolicyVersion+"|"+snapshot.DemandSource+"|"+snapshot.ProductRef+"|"+snapshot.Jurisdiction]
	if _, err := tx.ExecContext(ctx, `
INSERT INTO finance_commission_snapshots (id, order_id, rule_id, policy_version, demand_source, product_ref,
  jurisdiction, basis_points, rounding_mode, basis_amount_minor, commission_minor, currency,
  platform_fee_recipient_ref, created_at)
VALUES ($1::uuid,$2::uuid,$3::uuid,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14)`,
		snapshotID, orderID, ruleID, snapshot.PolicyVersion, snapshot.DemandSource, snapshot.ProductRef,
		snapshot.Jurisdiction, snapshot.BasisPoints, snapshot.RoundingMode, snapshot.BasisAmountMinor,
		snapshot.CommissionMinor, snapshot.Currency, snapshot.PlatformFeeRecipientRef, now); err != nil {
		return outcome, fmt.Errorf("persist commission snapshot: %w", err)
	}

	var beneficiaryMinor, feeMinor int64
	for _, allocation := range instruction.Allocations {
		switch allocation.Kind {
		case "SERVICE_BENEFICIARY":
			beneficiaryMinor = allocation.AmountMinor
		case "PLATFORM_FEE":
			feeMinor = allocation.AmountMinor
		}
	}
	if _, err := tx.ExecContext(ctx, `
INSERT INTO finance_settlement_instructions (id, idempotency_key, order_id, commission_snapshot_id,
  payment_attempt_id, capture_payment_effect_id, capture_ledger_entry_id, provider_config_id,
  provider_profile_id, execution_owner, consultation_session_id, completion_evidence_ref, currency,
  total_amount_minor, beneficiary_ref, beneficiary_amount_minor, platform_fee_recipient_ref,
  platform_fee_minor, created_at)
VALUES ($1::uuid,$2,$3::uuid,$4::uuid,$5::uuid,$6::uuid,$7::uuid,$8::uuid,$9::uuid,$10,$11::uuid,$12,$13,
        $14,$15,$16,$17,$18,$19)`,
		instruction.InstructionID, instruction.IdempotencyKey, orderID, snapshotID, facts.AttemptID,
		facts.EffectID, facts.LedgerEntryID, facts.ProviderConfigID, profileID, instruction.ExecutionOwner,
		facts.SessionID, facts.CompletionEvidenceRef, instruction.Currency, instruction.TotalAmountMinor,
		facts.BeneficiaryRef, beneficiaryMinor, snapshot.PlatformFeeRecipientRef, feeMinor, now); err != nil {
		return outcome, fmt.Errorf("persist settlement instruction: %w", err)
	}

	if err := ensureOutboxEventTx(ctx, tx, financeOutboxEvent(
		"finance-settlement-requested", instruction.InstructionID,
		"finance.settlement_instruction.requested", "settlement/"+instruction.InstructionID,
		facts.CaptureEvidenceRef, now,
		map[string]any{
			"settlement_instruction_id": instruction.InstructionID,
			"idempotency_key":           instruction.IdempotencyKey,
			"order_id":                  orderID,
			"provider_instance_id":      facts.ProviderInstanceID,
			"execution_owner":           instruction.ExecutionOwner,
			"currency":                  instruction.Currency,
			"total_amount_minor":        instruction.TotalAmountMinor,
			"allocations":               instruction.Allocations,
			"policy_version":            instruction.PolicyVersion,
		})); err != nil {
		return outcome, err
	}
	outcome.Status, outcome.SettlementInstructionID = "INSTRUCTED", instruction.InstructionID
	return outcome, nil
}

func financeCommissionRulesTx(ctx context.Context, tx *sql.Tx, policyVersion, currency string) ([]finance.CommissionRule, map[string]string, error) {
	rows, err := tx.QueryContext(ctx, `
SELECT id::text, policy_version, demand_source, product_ref, jurisdiction, basis_points, rounding_mode,
       platform_fee_recipient_ref
  FROM finance_commission_rules
 WHERE policy_version = $1 AND currency = $2`, policyVersion, currency)
	if err != nil {
		return nil, nil, fmt.Errorf("query commission rules: %w", err)
	}
	defer rows.Close()
	var rules []finance.CommissionRule
	ids := map[string]string{}
	for rows.Next() {
		var id string
		var rule finance.CommissionRule
		if err := rows.Scan(&id, &rule.PolicyVersion, &rule.DemandSource, &rule.ProductRef, &rule.Jurisdiction,
			&rule.BasisPoints, &rule.RoundingMode, &rule.PlatformFeeRecipientRef); err != nil {
			return nil, nil, err
		}
		rules = append(rules, rule)
		ids[rule.PolicyVersion+"|"+rule.DemandSource+"|"+rule.ProductRef+"|"+rule.Jurisdiction] = id
	}
	return rules, ids, rows.Err()
}

func financeProviderProfileTx(ctx context.Context, tx *sql.Tx, providerConfigID string, now time.Time) (finance.ProviderExecutionProfile, string, error) {
	var profile finance.ProviderExecutionProfile
	var id, capabilities string
	err := tx.QueryRowContext(ctx, `
SELECT id::text, provider_config_id::text, execution_owner, array_to_string(capabilities, ',')
  FROM finance_provider_execution_profiles
 WHERE provider_config_id = $1::uuid AND effective_from <= $2
 ORDER BY effective_from DESC LIMIT 1`, providerConfigID, now).Scan(&id, &profile.ProviderID, &profile.ExecutionOwner, &capabilities)
	if errors.Is(err, sql.ErrNoRows) {
		return profile, "", ErrFinanceNotFound
	}
	if err != nil {
		return profile, "", fmt.Errorf("read provider execution profile: %w", err)
	}
	profile.Capabilities = strings.Split(capabilities, ",")
	return profile, id, nil
}

func financeOutboxEvent(scope, ref, eventType, aggregateRef, causation string, at time.Time, payload map[string]any) eventspine.EventEnvelope {
	eventID, _ := persistentid.FromRef("outbox-"+scope, ref)
	body, _ := json.Marshal(payload)
	return eventspine.EventEnvelope{
		EventID:          eventID,
		IdempotencyKey:   scope + ":" + ref,
		EventType:        eventType,
		SchemaVersion:    "1",
		AggregateRef:     aggregateRef,
		AggregateVersion: 1,
		OccurredAt:       at,
		ProducedAt:       at,
		Producer:         "finance-r4",
		CorrelationID:    "finance/" + ref,
		CausationID:      causation,
		PayloadJSON:      body,
	}
}

// ------------------------------------------------------- provider evidence

// ApplyFinanceProviderWebhook verifies the provider signature before any
// mutation and then records the evidence exactly once.
func (c *Checker) ApplyFinanceProviderWebhook(ctx context.Context, envelope connector.WebhookEnvelope, keys connector.WebhookPublicKeyResolver) (FinanceEvidenceDecision, error) {
	if c == nil || c.db == nil {
		return FinanceEvidenceDecision{}, errors.New("postgres checker is not initialized")
	}
	if err := connector.VerifyWebhook(envelope, keys); err != nil {
		return FinanceEvidenceDecision{}, err
	}
	payload, err := decodeFinanceProviderPayload(envelope.Payload)
	if err != nil {
		return FinanceEvidenceDecision{}, err
	}
	digest := sha256.Sum256(envelope.Payload)
	txCtx, cancel := context.WithTimeout(ctx, financeTimeout)
	defer cancel()
	tx, err := c.db.BeginTx(txCtx, nil)
	if err != nil {
		return FinanceEvidenceDecision{}, fmt.Errorf("begin finance evidence: %w", err)
	}
	defer tx.Rollback()
	decision, err := recordSequencedFinanceEvidenceTx(txCtx, tx, envelope.ConnectorInstanceID,
		envelope.ExternalEventID, envelope.StreamID, envelope.Sequence,
		"sha256:"+hex.EncodeToString(digest[:]), payload, envelope.OccurredAt.UTC(), time.Now().UTC())
	if err != nil {
		return FinanceEvidenceDecision{}, err
	}
	if err := tx.Commit(); err != nil {
		return FinanceEvidenceDecision{}, fmt.Errorf("commit finance evidence: %w", err)
	}
	return decision, nil
}

func decodeFinanceProviderPayload(raw json.RawMessage) (FinanceEvidencePayload, error) {
	var payload FinanceEvidencePayload
	if err := connector.DecodeWebhookObject(raw, &payload); err != nil {
		return FinanceEvidencePayload{}, ErrFinanceEvidenceInvalid
	}
	// A signed null or empty object must never become a financial event.
	if strings.TrimSpace(payload.EvidenceKind) == "" {
		return FinanceEvidencePayload{}, ErrFinanceEvidenceInvalid
	}
	return payload, nil
}

var financeEvidenceKinds = map[string]bool{
	"SETTLEMENT_EXECUTED": true, "PAYOUT_ELIGIBILITY": true, "PAYOUT_ACCEPTED": true, "PAYOUT_EXECUTED": true,
	"PAYOUT_FAILED": true, "STATEMENT_LINE": true,
	"DISPUTE_CHARGEBACK": true, "DISPUTE_REFUND": true, "DISPUTE_REVERSAL": true,
	"VARIABLE_COST": true,
}

func recordFinanceEvidenceTx(ctx context.Context, tx *sql.Tx, providerInstanceID, externalEventID, digest string, payload FinanceEvidencePayload, occurredAt, now time.Time) (FinanceEvidenceDecision, error) {
	// Repository-level tests and internal backfills have no provider stream
	// envelope. Isolate each such event in a deterministic legacy stream; the
	// externally callable webhook path always uses sequenced evidence below.
	return recordFinanceEvidenceInStreamTx(ctx, tx, providerInstanceID, externalEventID,
		"legacy/"+externalEventID, 1, digest, payload, occurredAt, now)
}

func recordSequencedFinanceEvidenceTx(ctx context.Context, tx *sql.Tx, providerInstanceID, externalEventID, streamID string, sequence uint64, digest string, payload FinanceEvidencePayload, occurredAt, now time.Time) (FinanceEvidenceDecision, error) {
	if strings.TrimSpace(streamID) == "" || sequence == 0 || sequence > uint64(1<<63-1) {
		return FinanceEvidenceDecision{}, ErrFinanceEvidenceInvalid
	}
	if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtext('finance-stream:' || $1 || ':' || $2))`, providerInstanceID, streamID); err != nil {
		return FinanceEvidenceDecision{}, fmt.Errorf("lock finance provider stream: %w", err)
	}
	var storedDigest, storedStream string
	var storedSequence int64
	err := tx.QueryRowContext(ctx, `SELECT payload_sha256, COALESCE(stream_id,''), COALESCE(stream_sequence,0)
		FROM finance_provider_evidence WHERE provider_instance_id=$1::uuid AND external_event_id=$2`,
		providerInstanceID, externalEventID).Scan(&storedDigest, &storedStream, &storedSequence)
	if err == nil {
		if storedDigest != digest {
			return FinanceEvidenceDecision{}, ErrFinanceEvidenceConflict
		}
		// Pre-sequencing evidence is immutable legacy history. A byte-identical
		// replay remains idempotent; it cannot be retroactively assigned a stream.
		if storedStream != "" && (storedStream != streamID || storedSequence != int64(sequence)) {
			return FinanceEvidenceDecision{}, ErrFinanceEvidenceConflict
		}
		id, idErr := persistentid.FromRef("finance-evidence", providerInstanceID+"/"+externalEventID)
		if idErr != nil {
			return FinanceEvidenceDecision{}, idErr
		}
		return FinanceEvidenceDecision{EvidenceID: id, Accepted: false, ReasonCode: "FINANCE_EVIDENCE_DUPLICATE"}, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return FinanceEvidenceDecision{}, fmt.Errorf("read finance provider event: %w", err)
	}
	var lastSequence int64
	err = tx.QueryRowContext(ctx, `SELECT last_sequence FROM finance_provider_stream_cursors
		WHERE provider_instance_id=$1::uuid AND stream_id=$2 FOR UPDATE`, providerInstanceID, streamID).Scan(&lastSequence)
	if errors.Is(err, sql.ErrNoRows) {
		lastSequence = 0
	} else if err != nil {
		return FinanceEvidenceDecision{}, fmt.Errorf("read finance provider stream cursor: %w", err)
	}
	switch {
	case int64(sequence) <= lastSequence:
		return FinanceEvidenceDecision{}, finance.ErrProviderEventSequenceStale
	case int64(sequence) != lastSequence+1:
		return FinanceEvidenceDecision{}, finance.ErrProviderEventSequenceGap
	}
	decision, err := recordFinanceEvidenceInStreamTx(ctx, tx, providerInstanceID, externalEventID,
		streamID, sequence, digest, payload, occurredAt, now)
	if err != nil {
		return FinanceEvidenceDecision{}, err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO finance_provider_stream_cursors
		(provider_instance_id, stream_id, last_sequence, last_external_event_id, updated_at)
		VALUES ($1::uuid,$2,$3,$4,$5)
		ON CONFLICT (provider_instance_id, stream_id) DO UPDATE
		SET last_sequence=EXCLUDED.last_sequence,
		    last_external_event_id=EXCLUDED.last_external_event_id,
		    updated_at=EXCLUDED.updated_at`,
		providerInstanceID, streamID, int64(sequence), externalEventID, now)
	if err != nil {
		return FinanceEvidenceDecision{}, fmt.Errorf("advance finance provider stream cursor: %w", err)
	}
	return decision, nil
}

func recordFinanceEvidenceInStreamTx(ctx context.Context, tx *sql.Tx, providerInstanceID, externalEventID, streamID string, sequence uint64, digest string, payload FinanceEvidencePayload, occurredAt, now time.Time) (FinanceEvidenceDecision, error) {
	payload.Currency = strings.ToUpper(strings.TrimSpace(payload.Currency))
	if !financeEvidenceKinds[payload.EvidenceKind] ||
		strings.TrimSpace(providerInstanceID) == "" ||
		strings.TrimSpace(externalEventID) == "" ||
		strings.TrimSpace(streamID) == "" || sequence == 0 || sequence > uint64(1<<63-1) ||
		strings.TrimSpace(payload.SettlementInstructionID) == "" ||
		strings.TrimSpace(payload.ProviderReference) == "" ||
		payload.GrossAmountMinor < 0 || payload.ProviderFeeMinor < 0 ||
		len(payload.Currency) != 3 ||
		(payload.EvidenceKind == "PAYOUT_ELIGIBILITY") != (payload.PayoutEligible != nil) ||
		occurredAt.IsZero() {
		return FinanceEvidenceDecision{}, ErrFinanceEvidenceInvalid
	}
	if payload.PlatformPaidFeeMinor != nil &&
		(payload.EvidenceKind != "STATEMENT_LINE" || *payload.PlatformPaidFeeMinor < 0 ||
			*payload.PlatformPaidFeeMinor > payload.ProviderFeeMinor || occurredAt.After(now)) {
		return FinanceEvidenceDecision{}, ErrFinanceEvidenceInvalid
	}
	if payload.EvidenceKind == "VARIABLE_COST" {
		if payload.GrossAmountMinor <= 0 || payload.ProviderFeeMinor != 0 ||
			occurredAt.After(now) || payload.ComplianceEvidenceRef != "" ||
			!validFinanceCostCategory(payload.CostCategory) {
			return FinanceEvidenceDecision{}, ErrFinanceEvidenceInvalid
		}
	} else if payload.CostCategory != "" {
		return FinanceEvidenceDecision{}, ErrFinanceEvidenceInvalid
	}
	if payload.BankPayoutDecisionID != "" || payload.BankDealID != "" || payload.BankOrderID != "" ||
		payload.BankPaymentID != "" || payload.BankStatus != "" || payload.BankObservationSource != "" || payload.EvidenceKind == "PAYOUT_ACCEPTED" {
		id, err := strconv.ParseUint(payload.BankPaymentID, 10, 64)
		if err != nil || id == 0 || strconv.FormatUint(id, 10) != payload.BankPaymentID ||
			!financeUUIDPattern.MatchString(payload.BankPayoutDecisionID) || payload.BankOrderID != payload.BankPayoutDecisionID ||
			!financeBankDealPattern.MatchString(payload.BankDealID) || payload.ProviderReference != payload.BankPaymentID ||
			payload.BankStatus == "" || payload.BankObservationSource == "" ||
			(payload.EvidenceKind != "PAYOUT_ACCEPTED" && payload.EvidenceKind != "PAYOUT_EXECUTED" && payload.EvidenceKind != "PAYOUT_FAILED") {
			return FinanceEvidenceDecision{}, ErrFinanceEvidenceInvalid
		}
	}
	// Serialize evidence before inserting FK-backed rows: concurrent streams
	// must not upgrade shared row locks after both have inserted evidence.
	if _, err := tx.ExecContext(ctx, `SELECT id FROM finance_settlement_instructions WHERE id=$1::uuid FOR NO KEY UPDATE`, payload.SettlementInstructionID); err != nil {
		return FinanceEvidenceDecision{}, err
	}
	if (payload.EvidenceKind == "PAYOUT_ELIGIBILITY" || payload.EvidenceKind == "STATEMENT_LINE") && occurredAt.After(now) {
		return FinanceEvidenceDecision{}, ErrFinanceEvidenceInvalid
	}
	// Settlement is a proof of the captured gross, not the net payout,
	// and cannot have occurred after the provider receipt.
	if payload.EvidenceKind == "SETTLEMENT_EXECUTED" {
		instruction, err := loadInstructionTx(ctx, tx, payload.SettlementInstructionID)
		if err != nil {
			return FinanceEvidenceDecision{}, err
		}
		if occurredAt.After(now) || instruction.ProviderInstanceID != providerInstanceID ||
			instruction.Currency != payload.Currency || instruction.TotalMinor != payload.GrossAmountMinor {
			return FinanceEvidenceDecision{}, ErrFinanceEvidenceInvalid
		}
	}
	// An unsolicited "paid out" notice must not advance the customer-facing
	// financial status before our authorized provider payout instruction exists.
	// The bank executes the payment; APGIC only validates the evidence chain.
	if payload.EvidenceKind == "PAYOUT_EXECUTED" || payload.EvidenceKind == "PAYOUT_ACCEPTED" {
		if occurredAt.After(now) {
			return FinanceEvidenceDecision{}, ErrFinanceEvidenceInvalid
		}
		instruction, err := loadInstructionTx(ctx, tx, payload.SettlementInstructionID)
		if err != nil {
			return FinanceEvidenceDecision{}, err
		}
		if instruction.ProviderInstanceID != providerInstanceID || instruction.Currency != payload.Currency {
			return FinanceEvidenceDecision{}, ErrFinanceEvidenceInvalid
		}
		var authorized bool
		if err := tx.QueryRowContext(ctx, `SELECT apgic_finance_payout_confirmation_allowed($1::uuid, $2::bigint)`,
			instruction.ID, payload.GrossAmountMinor).Scan(&authorized); err != nil {
			return FinanceEvidenceDecision{}, err
		}
		if !authorized {
			return FinanceEvidenceDecision{}, ErrFinanceEvidenceInvalid
		}
	}
	evidenceID, err := persistentid.FromRef("finance-evidence", providerInstanceID+"/"+externalEventID)
	if err != nil {
		return FinanceEvidenceDecision{}, err
	}
	var compliance any
	if strings.TrimSpace(payload.ComplianceEvidenceRef) != "" {
		compliance = payload.ComplianceEvidenceRef
	}
	var eligible any
	if payload.PayoutEligible != nil {
		eligible = *payload.PayoutEligible
	}
	result, err := tx.ExecContext(ctx, `
INSERT INTO finance_provider_evidence (id, provider_instance_id, external_event_id, stream_id, stream_sequence, payload_sha256,
  evidence_kind, settlement_instruction_id, provider_reference, gross_amount_minor, provider_fee_minor,
  currency, payout_eligible, compliance_evidence_ref, occurred_at, received_at, cost_category, platform_paid_fee_minor,
  bank_payout_decision_id,bank_deal_id,bank_order_id,bank_payment_id,bank_status,bank_observation_source)
VALUES ($1::uuid,$2::uuid,$3,$4,$5,$6,$7,$8::uuid,$9,$10,$11,$12,$13,$14,$15,$16,NULLIF($17,''),$18,
        NULLIF($19,'')::uuid,NULLIF($20,''),NULLIF($21,''),NULLIF($22,''),NULLIF($23,''),NULLIF($24,''))
ON CONFLICT (provider_instance_id, external_event_id) DO NOTHING`,
		evidenceID, providerInstanceID, externalEventID, streamID, int64(sequence), digest, payload.EvidenceKind,
		payload.SettlementInstructionID, payload.ProviderReference, payload.GrossAmountMinor,
		payload.ProviderFeeMinor, payload.Currency, eligible, compliance, occurredAt, now, payload.CostCategory, payload.PlatformPaidFeeMinor,
		payload.BankPayoutDecisionID, payload.BankDealID, payload.BankOrderID, payload.BankPaymentID, payload.BankStatus, payload.BankObservationSource)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) {
			switch pgErr.ConstraintName {
			case "finance_payout_receipt_affinity":
				return FinanceEvidenceDecision{}, ErrFinanceEvidenceConflict
			case "finance_payout_incoming_reference", "finance_bank_payout_observation":
				return FinanceEvidenceDecision{}, ErrFinanceEvidenceInvalid
			}
		}
		return FinanceEvidenceDecision{}, fmt.Errorf("persist finance evidence: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return FinanceEvidenceDecision{}, err
	}
	if affected == 0 {
		var storedDigest, storedStream string
		var storedSequence int64
		if err := tx.QueryRowContext(ctx, `SELECT payload_sha256, COALESCE(stream_id,''), COALESCE(stream_sequence,0) FROM finance_provider_evidence WHERE id = $1::uuid`, evidenceID).Scan(&storedDigest, &storedStream, &storedSequence); err != nil {
			return FinanceEvidenceDecision{}, fmt.Errorf("read duplicate finance evidence: %w", err)
		}
		if storedDigest != digest {
			return FinanceEvidenceDecision{}, ErrFinanceEvidenceConflict
		}
		if storedStream != "" && (storedStream != streamID || storedSequence != int64(sequence)) {
			return FinanceEvidenceDecision{}, ErrFinanceEvidenceConflict
		}
		return FinanceEvidenceDecision{EvidenceID: evidenceID, Accepted: false, ReasonCode: "FINANCE_EVIDENCE_DUPLICATE"}, nil
	}

	decision := FinanceEvidenceDecision{EvidenceID: evidenceID, Accepted: true, ReasonCode: "FINANCE_EVIDENCE_ACCEPTED"}
	switch payload.EvidenceKind {
	case "PAYOUT_EXECUTED", "PAYOUT_FAILED":
		if payload.BankObservationSource == "GET_STATE" {
			var conflict bool
			if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM finance_conflicted_bank_payout_observations WHERE settlement_instruction_id=$1::uuid)`,
				payload.SettlementInstructionID).Scan(&conflict); err != nil {
				return FinanceEvidenceDecision{}, err
			}
			if conflict {
				// Record both contradictory signed results and advance the
				// provider stream; do not imply that either is confirmed.
				decision.ReasonCode = "PAYOUT_BANK_FINAL_STATUS_CONFLICT"
			}
		}
	case "VARIABLE_COST":
		if err := recordProviderVariableCostTx(ctx, tx, evidenceID, providerInstanceID, payload, occurredAt); err != nil {
			return FinanceEvidenceDecision{}, err
		}
		decision.ReasonCode = "FINANCE_VARIABLE_COST_RECORDED"
	case "SETTLEMENT_EXECUTED", "PAYOUT_ELIGIBILITY":
		reason, err := reevaluatePayoutTx(ctx, tx, payload.SettlementInstructionID, now)
		if err != nil {
			return FinanceEvidenceDecision{}, err
		}
		if reason != "" && payload.EvidenceKind == "PAYOUT_ELIGIBILITY" {
			decision.ReasonCode = reason
		}
	case "DISPUTE_CHARGEBACK", "DISPUTE_REFUND", "DISPUTE_REVERSAL":
		if err := recordDisputeTx(ctx, tx, evidenceID, providerInstanceID, payload, occurredAt); err != nil {
			return FinanceEvidenceDecision{}, err
		}
		decision.ReasonCode = "FINANCE_DISPUTE_RECORDED"
	}
	return decision, nil
}

type financeInstruction struct {
	ID, OrderID, ProviderConfigID, ProviderInstanceID, Currency, BeneficiaryRef, ProfileID, CaptureLedgerEntryID string
	TotalMinor, BeneficiaryMinor                                                                                 int64
	BankDealID                                                                                                   string
}

func loadInstructionTx(ctx context.Context, tx *sql.Tx, id string) (financeInstruction, error) {
	var i financeInstruction
	err := tx.QueryRowContext(ctx, `
SELECT i.id::text, i.order_id::text, i.provider_config_id::text, p.provider_instance_id::text, i.currency,
       i.beneficiary_ref, i.provider_profile_id::text, i.capture_ledger_entry_id::text,
       i.total_amount_minor, i.beneficiary_amount_minor, COALESCE(d.deal_id,'')
  FROM finance_settlement_instructions i
  JOIN payment_provider_config_versions p ON p.id = i.provider_config_id
  LEFT JOIN bank_deal_bindings d ON d.payment_attempt_id=i.payment_attempt_id AND d.provider_config_id=i.provider_config_id
 WHERE i.id = $1::uuid`, id).Scan(&i.ID, &i.OrderID, &i.ProviderConfigID, &i.ProviderInstanceID, &i.Currency,
		&i.BeneficiaryRef, &i.ProfileID, &i.CaptureLedgerEntryID, &i.TotalMinor, &i.BeneficiaryMinor, &i.BankDealID)
	if errors.Is(err, sql.ErrNoRows) {
		return i, ErrFinanceNotFound
	}
	return i, err
}

func latestEvidenceTx(ctx context.Context, tx *sql.Tx, instructionID, kind string) (id, ref string, gross, fee int64, found bool, err error) {
	err = tx.QueryRowContext(ctx, `
SELECT id::text, provider_reference, gross_amount_minor, provider_fee_minor
  FROM finance_provider_evidence e
 WHERE settlement_instruction_id = $1::uuid AND evidence_kind = $2
   AND ($2 <> 'PAYOUT_EXECUTED' OR EXISTS (SELECT 1 FROM finance_authorized_payout_evidence p WHERE p.id=e.id))
   AND ($2 <> 'SETTLEMENT_EXECUTED' OR EXISTS (SELECT 1 FROM finance_verified_settlement_evidence s WHERE s.id=e.id))
   AND ($2 <> 'STATEMENT_LINE' OR EXISTS (SELECT 1 FROM finance_verified_statement_evidence s WHERE s.id=e.id))
 ORDER BY occurred_at DESC, received_at DESC, id DESC LIMIT 1`, instructionID, kind).Scan(&id, &ref, &gross, &fee)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", 0, 0, false, nil
	}
	if err != nil {
		return "", "", 0, 0, false, fmt.Errorf("read finance evidence: %w", err)
	}
	return id, ref, gross, fee, true, nil
}

// RecoverFinancePayouts resumes previously blocked decisions from durable
// evidence. It does not send money or create a second execution path.
func (c *Checker) RecoverFinancePayouts(ctx context.Context, limit int) (int, error) {
	if c == nil || c.db == nil || ctx == nil || limit < 1 || limit > 1000 {
		return 0, errors.New("invalid finance payout recovery batch")
	}
	cycle, stop := context.WithTimeout(ctx, 2*time.Minute)
	defer stop()
	rows, err := c.db.QueryContext(cycle, financePayoutRecoverySQL, limit)
	if err != nil {
		return 0, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return 0, err
		}
		ids = append(ids, id)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return 0, err
	}
	var count int
	var cycleErr error
	for _, id := range ids {
		if cycle.Err() != nil {
			return count, errors.Join(cycleErr, cycle.Err())
		}
		attempt, cancel := context.WithTimeout(cycle, financeTimeout)
		reason, err := c.recoverFinancePayout(attempt, id)
		cancel()
		if err != nil {
			cycleErr = errors.Join(cycleErr, err)
			continue
		}
		if reason == "PAYOUT_INSTRUCTION_READY" {
			count++
		}
	}
	return count, cycleErr
}

const financePayoutRecoverySQL = `SELECT i.id::text FROM finance_settlement_instructions i
 JOIN LATERAL (SELECT id,payout_eligible,compliance_evidence_ref FROM finance_verified_payout_eligibility
 WHERE settlement_instruction_id=i.id
 ORDER BY occurred_at DESC,received_at DESC,id DESC LIMIT 1) e ON true
 WHERE e.payout_eligible IS TRUE AND e.compliance_evidence_ref IS NOT NULL
 AND i.beneficiary_amount_minor>0
 AND EXISTS (SELECT 1 FROM finance_provider_execution_profiles p WHERE p.id=i.provider_profile_id AND p.capabilities @> ARRAY['PAYOUT_EXECUTION']::text[])
 AND EXISTS (SELECT 1 FROM finance_verified_settlement_evidence s WHERE s.settlement_instruction_id=i.id)
 AND NOT EXISTS (SELECT 1 FROM finance_payout_decisions d WHERE d.settlement_instruction_id=i.id AND d.decision='ALLOW')
 AND NOT EXISTS (SELECT 1 FROM refund_requests r WHERE r.order_id=i.order_id AND r.state<>'FAILED_TERMINAL')
 ORDER BY i.created_at,i.id LIMIT $1`

func (c *Checker) recoverFinancePayout(ctx context.Context, id string) (string, error) {
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	reason, err := reevaluatePayoutTx(ctx, tx, id, time.Now().UTC())
	if err != nil {
		return "", err
	}
	return reason, tx.Commit()
}

// Reevaluate from the latest persisted eligibility, not arrival order.
func reevaluatePayoutTx(ctx context.Context, tx *sql.Tx, instructionID string, now time.Time) (string, error) {
	if _, err := tx.ExecContext(ctx, `SELECT id FROM finance_settlement_instructions WHERE id=$1::uuid FOR UPDATE`, instructionID); err != nil {
		return "", err
	}
	var id string
	var eligible bool
	var compliance string
	err := tx.QueryRowContext(ctx, `SELECT id::text,payout_eligible,COALESCE(compliance_evidence_ref,'')
		FROM finance_verified_payout_eligibility WHERE settlement_instruction_id=$1::uuid
		ORDER BY occurred_at DESC,received_at DESC,id DESC LIMIT 1`, instructionID).Scan(&id, &eligible, &compliance)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return decidePayoutTx(ctx, tx, id, FinanceEvidencePayload{
		SettlementInstructionID: instructionID, PayoutEligible: &eligible, ComplianceEvidenceRef: compliance,
	}, now)
}

func decidePayoutTx(ctx context.Context, tx *sql.Tx, eligibilityID string, payload FinanceEvidencePayload, now time.Time) (string, error) {
	instruction, err := loadInstructionTx(ctx, tx, payload.SettlementInstructionID)
	if err != nil {
		return "", err
	}
	var alreadyAllowed bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM finance_payout_decisions WHERE settlement_instruction_id = $1::uuid AND decision = 'ALLOW')`, instruction.ID).Scan(&alreadyAllowed); err != nil {
		return "", err
	}
	if alreadyAllowed {
		return "PAYOUT_ALREADY_INSTRUCTED", nil
	}
	settlementID, settlementRef, _, _, settled, err := latestEvidenceTx(ctx, tx, instruction.ID, "SETTLEMENT_EXECUTED")
	if err != nil {
		return "", err
	}
	var capabilities string
	if err := tx.QueryRowContext(ctx, `SELECT array_to_string(capabilities, ',') FROM finance_provider_execution_profiles WHERE id = $1::uuid`, instruction.ProfileID).Scan(&capabilities); err != nil {
		return "", err
	}
	profile := finance.ProviderExecutionProfile{
		ProviderID: instruction.ProviderConfigID, ExecutionOwner: finance.ExternalExecutionOwner,
		Capabilities: strings.Split(capabilities, ","),
	}
	var refundBlocked bool
	if _, err := tx.ExecContext(ctx, `SELECT id FROM payment_attempts WHERE id=(SELECT payment_attempt_id FROM finance_settlement_instructions WHERE id=$1::uuid) FOR UPDATE`, instruction.ID); err != nil {
		return "", err
	}
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM refund_requests WHERE order_id=$1::uuid AND state<>'FAILED_TERMINAL')`, instruction.OrderID).Scan(&refundBlocked); err != nil {
		return "", err
	}
	reasonKey := eligibilityID
	if settled {
		reasonKey += "/" + settlementID
	}
	if refundBlocked {
		reasonKey += "/refund-blocked"
	}
	decisionID, err := persistentid.FromRef("finance-payout-decision", reasonKey)
	if err != nil {
		return "", err
	}
	reason := "PAYOUT_INSTRUCTION_READY"
	var payout finance.PayoutInstruction
	if instruction.BeneficiaryMinor == 0 {
		reason = "PAYOUT_ZERO_BENEFICIARY"
	} else if refundBlocked {
		reason = "PAYOUT_REFUND_BLOCKED"
	} else if !settled {
		reason = "PAYOUT_SETTLEMENT_EVIDENCE_MISSING"
	} else {
		payout, err = finance.BuildPayoutInstruction(finance.PayoutEligibility{
			DecisionID:               decisionID,
			SettlementInstructionID:  instruction.ID,
			OriginalProviderID:       instruction.ProviderConfigID,
			BeneficiaryRef:           instruction.BeneficiaryRef,
			AmountMinor:              instruction.BeneficiaryMinor,
			Currency:                 instruction.Currency,
			ProviderReportedEligible: payload.PayoutEligible != nil && *payload.PayoutEligible,
			ComplianceEvidenceRef:    payload.ComplianceEvidenceRef,
			IdempotencyKey:           "payout:" + instruction.ID,
		}, finance.SettlementEvidence{
			SettlementInstructionID: instruction.ID,
			ProviderID:              instruction.ProviderConfigID,
			ProviderSettlementRef:   settlementRef,
			ProviderEvidenceRef:     "finance-evidence/" + settlementID,
			LedgerEvidenceRef:       instruction.CaptureLedgerEntryID,
		}, profile)
		switch {
		case errors.Is(err, finance.ErrPayoutBlocked):
			reason = "PAYOUT_PROVIDER_ELIGIBILITY_NOT_CONFIRMED"
		case errors.Is(err, finance.ErrProviderCapability):
			reason = "PAYOUT_PROVIDER_CAPABILITY_MISSING"
		case err != nil:
			return "", err
		}
	}
	decision := "BLOCKED"
	var settlementEvidence any
	if settled {
		settlementEvidence = settlementID
	}
	idempotency := "payout-decision:" + reasonKey
	if reason == "PAYOUT_INSTRUCTION_READY" {
		decision = "ALLOW"
		idempotency = payout.IdempotencyKey
		// The worker's timestamp can precede evidence received while it was
		// waiting for locks. Timestamp authorization at the actual DB decision.
		if err := tx.QueryRowContext(ctx, `SELECT clock_timestamp()`).Scan(&now); err != nil {
			return "", fmt.Errorf("read payout authorization time: %w", err)
		}
	}
	if _, err := tx.ExecContext(ctx, `
INSERT INTO finance_payout_decisions (id, idempotency_key, settlement_instruction_id, eligibility_evidence_id,
  settlement_evidence_id, decision, reason_code, execution_owner, beneficiary_ref, amount_minor, currency, decided_at)
VALUES ($1::uuid,$2,$3::uuid,$4::uuid,$5,$6,$7,'EXTERNAL_PROVIDER',$8,$9,$10,$11) ON CONFLICT (id) DO NOTHING`,
		decisionID, idempotency, instruction.ID, eligibilityID, settlementEvidence, decision, reason,
		instruction.BeneficiaryRef, instruction.BeneficiaryMinor, instruction.Currency, now); err != nil {
		return "", fmt.Errorf("persist payout decision: %w", err)
	}
	if decision == "ALLOW" {
		body := map[string]any{
			"payout_decision_id": decisionID, "settlement_instruction_id": instruction.ID,
			"idempotency_key": payout.IdempotencyKey, "provider_instance_id": instruction.ProviderInstanceID,
			"execution_owner": payout.ExecutionOwner, "beneficiary_ref": payout.BeneficiaryRef,
			"amount_minor": payout.AmountMinor, "currency": payout.Currency,
			"compliance_evidence_ref": payout.ComplianceEvidenceRef,
		}
		if instruction.BankDealID != "" {
			body["bank_deal_id"], body["bank_order_id"] = instruction.BankDealID, decisionID
		}
		if err := ensureOutboxEventTx(ctx, tx, financeOutboxEvent(
			"finance-payout-requested", instruction.ID, "finance.payout_instruction.requested",
			"settlement/"+instruction.ID, "finance-evidence/"+eligibilityID, now, body)); err != nil {
			return "", err
		}
	}
	return reason, nil
}

func recordDisputeTx(ctx context.Context, tx *sql.Tx, evidenceID, providerInstanceID string, payload FinanceEvidencePayload, occurredAt time.Time) error {
	instruction, err := loadInstructionTx(ctx, tx, payload.SettlementInstructionID)
	if err != nil {
		return err
	}
	kind := strings.TrimPrefix(payload.EvidenceKind, "DISPUTE_")
	ledgerID, err := persistentid.FromRef("finance-dispute-ledger", evidenceID)
	if err != nil {
		return err
	}
	effectID, err := persistentid.FromRef("finance-dispute", evidenceID)
	if err != nil {
		return err
	}
	effect, err := finance.NewDisputeEffect(finance.DisputeEffect{
		EffectID:            effectID,
		EconomicRef:         "settlement/" + instruction.ID,
		OriginalProviderID:  instruction.ProviderInstanceID,
		ProviderID:          providerInstanceID,
		Kind:                finance.DisputeKind(kind),
		AmountMinor:         payload.GrossAmountMinor,
		Currency:            payload.Currency,
		ProviderEvidenceRef: "finance-evidence/" + evidenceID,
		LedgerEvidenceRef:   ledgerID,
		AuditEvidenceRef:    "provider/" + providerInstanceID + "/" + payload.ProviderReference,
		ExecutionOwner:      finance.ExternalExecutionOwner,
	})
	if err != nil {
		return err
	}
	// The provider executes the monetary reversal; APGIC records the
	// mirrored non-custodial economic fact with a new, linked ledger entry.
	if _, err := tx.ExecContext(ctx, `
INSERT INTO ledger_entries (id, debit_account_ref, credit_account_ref, amount_minor, currency,
  provider_evidence_ref, economic_event_ref, correlation_id, occurred_at)
VALUES ($1::uuid, $2, $3, $4, $5, $6, $7, $8, $9)`,
		ledgerID, instruction.BeneficiaryRef, "external-provider/"+providerInstanceID+"/payer",
		effect.AmountMinor, effect.Currency, effect.ProviderEvidenceRef,
		"finance-dispute/"+evidenceID, "finance/"+instruction.ID, occurredAt); err != nil {
		return fmt.Errorf("persist dispute ledger fact: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
INSERT INTO finance_dispute_effects (id, idempotency_key, settlement_instruction_id, provider_evidence_id, kind,
  amount_minor, currency, ledger_entry_id, audit_ref, execution_owner, occurred_at)
VALUES ($1::uuid,$2,$3::uuid,$4::uuid,$5,$6,$7,$8::uuid,$9,$10,$11)`,
		effect.EffectID, "dispute:"+evidenceID, instruction.ID, evidenceID, string(effect.Kind),
		effect.AmountMinor, effect.Currency, ledgerID, effect.AuditEvidenceRef, effect.ExecutionOwner, occurredAt); err != nil {
		return fmt.Errorf("persist dispute effect: %w", err)
	}
	return ensureOutboxEventTx(ctx, tx, financeOutboxEvent(
		"finance-dispute-recorded", evidenceID, "finance.dispute_effect.recorded",
		"settlement/"+instruction.ID, effect.ProviderEvidenceRef, occurredAt,
		map[string]any{
			"dispute_effect_id":         effect.EffectID,
			"settlement_instruction_id": instruction.ID,
			"kind":                      string(effect.Kind),
			"amount_minor":              effect.AmountMinor,
			"currency":                  effect.Currency,
			"execution_owner":           effect.ExecutionOwner,
		}))
}

// ----------------------------------------------------------- reconciliation

func (c *Checker) ReconcileFinanceProvider(ctx context.Context, providerInstanceID string, periodStart, periodEnd time.Time) (FinanceReconciliationReport, error) {
	if c == nil || c.db == nil {
		return FinanceReconciliationReport{}, errors.New("postgres checker is not initialized")
	}
	txCtx, cancel := context.WithTimeout(ctx, 4*financeTimeout)
	defer cancel()
	tx, err := c.db.BeginTx(txCtx, nil)
	if err != nil {
		return FinanceReconciliationReport{}, fmt.Errorf("begin reconciliation: %w", err)
	}
	defer tx.Rollback()
	report, err := reconcileProviderTx(txCtx, tx, providerInstanceID, periodStart.UTC(), periodEnd.UTC(), time.Now().UTC())
	if err != nil {
		return FinanceReconciliationReport{}, err
	}
	if err := tx.Commit(); err != nil {
		return FinanceReconciliationReport{}, fmt.Errorf("commit reconciliation: %w", err)
	}
	return report, nil
}

func reconcileProviderTx(ctx context.Context, tx *sql.Tx, providerInstanceID string, periodStart, periodEnd, now time.Time) (FinanceReconciliationReport, error) {
	if !periodEnd.After(periodStart) {
		return FinanceReconciliationReport{}, finance.ErrInvalidReconciliation
	}
	runID, err := persistentid.FromRef("finance-reconciliation-run",
		providerInstanceID+"/"+strconv.FormatInt(periodStart.UnixNano(), 10)+"/"+strconv.FormatInt(periodEnd.UnixNano(), 10))
	if err != nil {
		return FinanceReconciliationReport{}, err
	}
	report := FinanceReconciliationReport{RunID: runID}
	// Serialize the same period across worker retries and manual invocations.
	if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtext('finance-reconcile:' || $1))`, runID); err != nil {
		return report, fmt.Errorf("lock reconciliation run: %w", err)
	}
	_, err = tx.ExecContext(ctx, `
INSERT INTO finance_reconciliation_runs (id, provider_instance_id, period_start, period_end, started_at)
VALUES ($1::uuid,$2::uuid,$3,$4,$5) ON CONFLICT (id) DO NOTHING`, runID, providerInstanceID, periodStart, periodEnd, now)
	if err != nil {
		return report, fmt.Errorf("persist reconciliation run: %w", err)
	}
	// Historical results are immutable. If the referenced payout no longer
	// proves settlement, leave this period pending; a later period can
	// reconcile the instruction with valid evidence.
	if err := tx.QueryRowContext(ctx, `
SELECT count(*) FILTER (WHERE proof.id IS NOT NULL AND settled.id IS NOT NULL AND stmt.id IS NOT NULL AND r.outcome = 'MATCHED'),
       count(*) FILTER (WHERE proof.id IS NOT NULL AND settled.id IS NOT NULL AND stmt.id IS NOT NULL AND r.outcome = 'MISMATCH'),
       count(*) FILTER (WHERE proof.id IS NULL OR settled.id IS NULL OR stmt.id IS NULL)
  FROM finance_reconciliation_results r
  LEFT JOIN finance_authorized_payout_evidence proof
    ON proof.id=r.payout_evidence_id AND proof.settlement_instruction_id=r.settlement_instruction_id
  LEFT JOIN finance_verified_settlement_evidence settled ON settled.id=r.settlement_evidence_id
  LEFT JOIN finance_verified_statement_evidence stmt
    ON stmt.id=r.statement_evidence_id AND stmt.settlement_instruction_id=r.settlement_instruction_id
 WHERE r.run_id = $1::uuid`, runID).Scan(&report.Matched, &report.Mismatched, &report.Pending); err != nil {
		return report, err
	}

	// The same projection shown to the specialist owns currentness. Receipt
	// time alone misses a committed statement that was invisible to an earlier
	// read, and a previously recorded payout can change its eligibility.
	rows, err := tx.QueryContext(ctx, `
SELECT i.id::text
  FROM finance_settlement_instructions i
  JOIN payment_provider_config_versions p ON p.id = i.provider_config_id
 WHERE p.provider_instance_id = $1::uuid AND i.created_at < $3
   AND (i.created_at >= $2 OR NOT EXISTS (
     SELECT 1 FROM finance_current_settlement_reconciliation current_result
     WHERE current_result.settlement_id = i.id AND current_result.reconciliation_id IS NOT NULL))
   AND NOT EXISTS (
     SELECT 1 FROM finance_reconciliation_results done
      WHERE done.run_id = $4::uuid AND done.settlement_instruction_id = i.id)
 ORDER BY i.created_at, i.id`, providerInstanceID, periodStart, periodEnd, runID)
	if err != nil {
		return report, fmt.Errorf("query reconciliation scope: %w", err)
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return report, err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return report, err
	}

	for _, instructionID := range ids {
		instruction, err := loadInstructionTx(ctx, tx, instructionID)
		if err != nil {
			return report, err
		}
		statementID, _, statementGross, statementFee, hasStatement, err := latestEvidenceTx(ctx, tx, instructionID, "STATEMENT_LINE")
		if err != nil {
			return report, err
		}
		settlementID, _, _, settlementFee, hasSettlement, err := latestEvidenceTx(ctx, tx, instructionID, "SETTLEMENT_EXECUTED")
		if err != nil {
			return report, err
		}
		payoutID, _, _, _, hasPayout, err := latestEvidenceTx(ctx, tx, instructionID, "PAYOUT_EXECUTED")
		if err != nil {
			return report, err
		}
		if !hasStatement || !hasSettlement || !hasPayout {
			report.Pending++
			continue
		}
		var statementCurrency string
		if err := tx.QueryRowContext(ctx, `SELECT currency FROM finance_provider_evidence WHERE id = $1::uuid`, statementID).Scan(&statementCurrency); err != nil {
			return report, err
		}
		outcome, err := finance.Reconcile(finance.ExpectedFinancialState{
			EconomicRef:           "settlement/" + instructionID,
			OriginalProviderID:    instruction.ProviderInstanceID,
			GrossMinor:            instruction.TotalMinor,
			ProviderFeeMinor:      settlementFee,
			Currency:              instruction.Currency,
			LedgerEvidenceRef:     "ledger/" + instruction.CaptureLedgerEntryID,
			SettlementEvidenceRef: "finance-evidence/" + settlementID,
			PayoutEvidenceRef:     "finance-evidence/" + payoutID,
		}, finance.ProviderStatementFact{
			ProviderID:           providerInstanceID,
			EconomicRef:          "settlement/" + instructionID,
			GrossMinor:           statementGross,
			ProviderFeeMinor:     statementFee,
			Currency:             statementCurrency,
			StatementEvidenceRef: "finance-evidence/" + statementID,
		})
		if err != nil {
			return report, err
		}
		resultID, err := persistentid.FromRef("finance-reconciliation-result", runID+"/"+instructionID)
		if err != nil {
			return report, err
		}
		if _, err := tx.ExecContext(ctx, `
INSERT INTO finance_reconciliation_results (id, run_id, settlement_instruction_id, statement_evidence_id,
  settlement_evidence_id, payout_evidence_id, outcome, expected_gross_minor, provider_gross_minor,
  expected_fee_minor, provider_fee_minor, currency, decided_at)
VALUES ($1::uuid,$2::uuid,$3::uuid,$4::uuid,$5::uuid,$6::uuid,$7,$8,$9,$10,$11,$12,$13)`,
			resultID, runID, instructionID, statementID, settlementID, payoutID, string(outcome.Outcome),
			instruction.TotalMinor, statementGross, settlementFee, statementFee, instruction.Currency, now); err != nil {
			return report, fmt.Errorf("persist reconciliation result: %w", err)
		}
		if outcome.Discrepancy == nil {
			report.Matched++
			continue
		}
		report.Mismatched++
		discrepancyID, err := persistentid.FromRef("finance-discrepancy", resultID)
		if err != nil {
			return report, err
		}
		if _, err := tx.ExecContext(ctx, `
INSERT INTO finance_reconciliation_discrepancies (id, result_id, kind, owner, status, evidence_refs, created_at)
VALUES ($1::uuid,$2::uuid,$3,$4,$5,$6,$7)`,
			discrepancyID, resultID, outcome.Discrepancy.Kind, outcome.Discrepancy.Owner,
			string(outcome.Discrepancy.Status), "{"+strings.Join(quoteArray(outcome.Discrepancy.EvidenceRefs), ",")+"}", now); err != nil {
			return report, fmt.Errorf("persist reconciliation discrepancy: %w", err)
		}
		if err := ensureOutboxEventTx(ctx, tx, financeOutboxEvent(
			"finance-discrepancy-opened", discrepancyID, "finance.reconciliation_discrepancy.opened",
			"settlement/"+instructionID, "finance-evidence/"+statementID, now,
			map[string]any{
				"discrepancy_id":            discrepancyID,
				"settlement_instruction_id": instructionID,
				"kind":                      outcome.Discrepancy.Kind,
				"owner":                     outcome.Discrepancy.Owner,
			})); err != nil {
			return report, err
		}
	}
	return report, nil
}

func quoteArray(values []string) []string {
	quoted := make([]string, len(values))
	for i, value := range values {
		quoted[i] = `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(value) + `"`
	}
	return quoted
}

// FinanceProviderInstances lists provider instances with settlement history,
// i.e. the scope the reconciliation worker must cover.
func (c *Checker) FinanceProviderInstances(ctx context.Context) ([]string, error) {
	queryCtx, cancel := context.WithTimeout(ctx, financeTimeout)
	defer cancel()
	rows, err := c.db.QueryContext(queryCtx, `
SELECT DISTINCT p.provider_instance_id::text
  FROM finance_settlement_instructions i
  JOIN payment_provider_config_versions p ON p.id = i.provider_config_id
 ORDER BY 1`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// ----------------------------------------------------------------- read API

// ReadFinanceOrderStatus returns the owner-scoped financial status. Only the
// booking client or the booked specialist may read it; others get not-found.
func (c *Checker) ReadFinanceOrderStatus(ctx context.Context, orderID, identityID string) (*FinanceOrderStatus, error) {
	if c == nil || c.db == nil {
		return nil, errors.New("postgres checker is not initialized")
	}
	txCtx, cancel := context.WithTimeout(ctx, financeTimeout)
	defer cancel()
	// Settlement, payout and reconciliation are separate reads. A worker
	// committing between them must not produce a contradictory response.
	tx, err := c.db.BeginTx(txCtx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	return readFinanceOrderStatusTx(txCtx, tx, orderID, identityID)
}

func readFinanceOrderStatusTx(ctx context.Context, tx *sql.Tx, orderID, identityID string) (*FinanceOrderStatus, error) {
	if !financeUUIDPattern.MatchString(orderID) || !financeUUIDPattern.MatchString(identityID) {
		return nil, nil
	}
	status := &FinanceOrderStatus{OrderID: orderID, ExecutionOwner: finance.ExternalExecutionOwner, DiscrepancyStatus: "NONE"}
	err := tx.QueryRowContext(ctx, `
SELECT o.currency, o.amount_minor
  FROM orders o
  JOIN bookings b ON b.id = o.booking_id
  JOIN booking_slots s ON s.id = b.slot_id
 WHERE o.id = $1::uuid AND (b.client_identity_id = $2::uuid OR s.specialist_identity_id = $2::uuid)`,
		orderID, identityID).Scan(&status.Currency, &status.TotalAmountMinor)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read finance order: %w", err)
	}

	revenue := finance.RevenueEvidence{}
	var paymentRef, ledgerRef sql.NullString
	if err := tx.QueryRowContext(ctx, `
SELECT e.provider_evidence_ref, e.ledger_entry_id::text
  FROM payment_attempts a JOIN payment_effects e ON e.attempt_id = a.id AND e.effect_kind = 'CAPTURED'
 WHERE a.order_id = $1::uuid LIMIT 1`, orderID).Scan(&paymentRef, &ledgerRef); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	revenue.PaymentEvidenceRef, revenue.LedgerEvidenceRef = paymentRef.String, ledgerRef.String

	var instructionID, completionRef, policyVersion, snapshotID string
	var fee, beneficiary int64
	err = tx.QueryRowContext(ctx, `
SELECT i.id::text, i.completion_evidence_ref, c.policy_version, c.id::text, i.platform_fee_minor, i.beneficiary_amount_minor
  FROM finance_settlement_instructions i JOIN finance_commission_snapshots c ON c.id = i.commission_snapshot_id
 WHERE i.order_id = $1::uuid`, orderID).Scan(&instructionID, &completionRef, &policyVersion, &snapshotID, &fee, &beneficiary)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		status.SettlementStatus, status.PayoutStatus, status.ReconciliationOutcome = "NOT_INSTRUCTED", "NOT_ELIGIBLE", "NOT_RECONCILED"
		rows, err := tx.QueryContext(ctx, `SELECT reason_code FROM finance_settlement_holds WHERE order_id = $1::uuid ORDER BY reason_code`, orderID)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var reason string
			if err := rows.Scan(&reason); err != nil {
				rows.Close()
				return nil, err
			}
			status.SettlementHoldReasons = append(status.SettlementHoldReasons, reason)
		}
		// Propagate iteration errors instead of losing settlement holds.
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, err
		}
		rows.Close()
		if len(status.SettlementHoldReasons) > 0 {
			status.SettlementStatus = "HELD"
		}
		result, _ := finance.EvaluateRevenueAssurance(revenue)
		status.RevenueAssurance, status.RevenueReasonCode = result.Outcome, result.ReasonCode
		return status, nil
	case err != nil:
		return nil, err
	}
	status.CommissionPolicyVersion = policyVersion
	status.PlatformFeeMinor, status.BeneficiaryAmountMinor = &fee, &beneficiary
	revenue.FulfillmentEvidenceRef = completionRef
	revenue.CommissionEvidenceRef = "commission/" + snapshotID

	status.SettlementStatus = "INSTRUCTED"
	settlementEvidenceID, _, _, _, settled, err := latestEvidenceTx(ctx, tx, instructionID, "SETTLEMENT_EXECUTED")
	if err != nil {
		return nil, err
	}
	if settled {
		status.SettlementStatus = "PROVIDER_SETTLED"
		revenue.SettlementEvidenceRef = "finance-evidence/" + settlementEvidenceID
	}

	status.PayoutStatus = "AWAITING_PROVIDER_ELIGIBILITY"
	var decision, reason string
	var verifiedAuthorization, pinnedSettlement, eligibilityRevoked bool
	err = tx.QueryRowContext(ctx, `
SELECT d.decision,d.reason_code,v.id IS NOT NULL,proof.id IS NOT NULL,latest.payout_eligible IS FALSE
 FROM finance_payout_decisions d
 LEFT JOIN finance_verified_payout_authorizations v ON v.id=d.id
 LEFT JOIN finance_verified_settlement_evidence proof ON proof.id=d.settlement_evidence_id
   AND proof.settlement_instruction_id=d.settlement_instruction_id
 LEFT JOIN LATERAL (
   SELECT e.payout_eligible FROM finance_verified_payout_eligibility e
    WHERE e.settlement_instruction_id=d.settlement_instruction_id
    ORDER BY e.occurred_at DESC,e.received_at DESC,e.id DESC LIMIT 1
 ) latest ON true
 WHERE d.settlement_instruction_id = $1::uuid
 ORDER BY (d.decision = 'ALLOW') DESC, d.decided_at DESC LIMIT 1`, instructionID).Scan(&decision, &reason, &verifiedAuthorization, &pinnedSettlement, &eligibilityRevoked)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	if err == nil {
		status.PayoutReasonCode = reason
		switch {
		case verifiedAuthorization:
			status.PayoutStatus = "INSTRUCTED"
		case decision == "ALLOW":
			status.PayoutStatus, status.PayoutReasonCode = "BLOCKED", "PAYOUT_SETTLEMENT_EVIDENCE_MISSING"
			if pinnedSettlement {
				status.PayoutReasonCode = "PAYOUT_PROVIDER_ELIGIBILITY_NOT_CONFIRMED"
			}
		default:
			status.PayoutStatus = "BLOCKED"
		}
	}
	if beneficiary == 0 {
		status.PayoutStatus, status.PayoutReasonCode = "BLOCKED", "PAYOUT_ZERO_BENEFICIARY"
	}
	payoutEvidenceID, _, _, _, paid, err := latestEvidenceTx(ctx, tx, instructionID, "PAYOUT_EXECUTED")
	if err != nil {
		return nil, err
	}
	var bankFinalConflict bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM finance_conflicted_bank_payout_observations WHERE settlement_instruction_id=$1::uuid)`,
		instructionID).Scan(&bankFinalConflict); err != nil {
		return nil, err
	}
	if bankFinalConflict {
		// Check after the paid lookup as well: under READ COMMITTED a
		// contradictory signed observation may have arrived in between.
		status.PayoutStatus, status.PayoutReasonCode = "BLOCKED", "PAYOUT_BANK_FINAL_STATUS_CONFLICT"
	} else if paid {
		status.PayoutStatus = "PROVIDER_PAID_OUT"
		revenue.PayoutEvidenceRef = "finance-evidence/" + payoutEvidenceID
	}

	if !paid && status.PayoutStatus == "INSTRUCTED" {
		var conflict, incoming, unverified, bankAccepted bool
		if err := tx.QueryRowContext(ctx, `
SELECT EXISTS (SELECT 1 FROM finance_conflicted_payout_receipts WHERE settlement_instruction_id=$1::uuid),
       EXISTS (SELECT 1 FROM finance_incoming_payout_receipts WHERE settlement_instruction_id=$1::uuid),
       EXISTS (SELECT 1 FROM finance_unverified_bank_payout_receipts WHERE settlement_instruction_id=$1::uuid),
       EXISTS (SELECT 1 FROM finance_provider_evidence WHERE settlement_instruction_id=$1::uuid AND evidence_kind='PAYOUT_ACCEPTED')`,
			instructionID).Scan(&conflict, &incoming, &unverified, &bankAccepted); err != nil {
			return nil, err
		}
		if incoming {
			status.PayoutStatus, status.PayoutReasonCode = "BLOCKED", "PAYOUT_INCOMING_REFERENCE_REUSED"
		} else if conflict {
			status.PayoutStatus, status.PayoutReasonCode = "BLOCKED", "PAYOUT_RECEIPT_REFERENCE_CONFLICT"
		} else if unverified {
			status.PayoutStatus, status.PayoutReasonCode = "BLOCKED", "PAYOUT_BANK_READBACK_UNVERIFIED"
		} else if bankAccepted {
			status.PayoutReasonCode = "PAYOUT_BANK_READBACK_PENDING"
		}
	}

	// Only scoped, post-authorization rejection can replace the pending state.
	// A rejection never revokes already accepted proof of execution.
	if status.PayoutStatus == "INSTRUCTED" {
		var rejected bool
		err := tx.QueryRowContext(ctx, `
SELECT EXISTS (
  SELECT 1 FROM finance_provider_evidence e
  JOIN finance_settlement_instructions s ON s.id=e.settlement_instruction_id
  JOIN payment_provider_config_versions p ON p.id=s.provider_config_id
  JOIN finance_payout_decisions d ON d.settlement_instruction_id=s.id AND d.decision='ALLOW'
  WHERE s.id=$1::uuid AND e.evidence_kind='PAYOUT_FAILED'
    AND e.provider_instance_id=p.provider_instance_id AND e.currency=s.currency
    AND e.gross_amount_minor=s.beneficiary_amount_minor
    AND d.decided_at<=e.occurred_at AND e.occurred_at<=e.received_at
    AND e.received_at<=clock_timestamp()
    AND (NOT EXISTS(SELECT 1 FROM bank_deal_bindings b WHERE b.payment_attempt_id=s.payment_attempt_id AND b.provider_config_id=s.provider_config_id)
         OR EXISTS(SELECT 1 FROM finance_verified_bank_payout_observations v WHERE v.id=e.id))
)`, instructionID).Scan(&rejected)
		if err != nil {
			return nil, err
		}
		if rejected {
			status.PayoutStatus, status.PayoutReasonCode = "BLOCKED", "PAYOUT_PROVIDER_REJECTED"
		} else if eligibilityRevoked {
			// A current eligibility revocation is not a rejection of the
			// already-instructed payout. Keep the historical authorization
			// intact so it can still be matched to an authentic receipt.
			status.PayoutStatus, status.PayoutReasonCode = "BLOCKED", "PAYOUT_PROVIDER_ELIGIBILITY_REVOKED"
		}
	}

	status.ReconciliationOutcome = "NOT_RECONCILED"
	// The shared projection only returns a result covering the current inputs.
	var outcome string
	var discrepancyID sql.NullString
	err = tx.QueryRowContext(ctx, `
SELECT projection.outcome, d.id::text
  FROM finance_current_settlement_reconciliation projection
  LEFT JOIN finance_reconciliation_discrepancies d ON d.result_id=projection.reconciliation_id
 WHERE projection.settlement_id = $1::uuid AND projection.reconciliation_id IS NOT NULL`, instructionID).
		Scan(&outcome, &discrepancyID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	if err == nil && !bankFinalConflict {
		status.ReconciliationOutcome = outcome
		revenue.ReconciliationOutcome = finance.ReconciliationOutcome(outcome)
		if discrepancyID.Valid {
			revenue.DiscrepancyEvidenceRef = "discrepancy/" + discrepancyID.String
		}
	}

	if status.DiscrepancyStatus, status.DiscrepancyResolution, err = financeDiscrepancyStatusTx(ctx, tx, instructionID); err != nil {
		return nil, err
	}
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(sum(amount_minor), 0) FROM finance_dispute_effects WHERE settlement_instruction_id = $1::uuid`, instructionID).Scan(&status.DisputedAmountMinor); err != nil {
		return nil, err
	}
	result, _ := finance.EvaluateRevenueAssurance(revenue)
	status.RevenueAssurance, status.RevenueReasonCode = result.Outcome, result.ReasonCode
	return status, nil
}
