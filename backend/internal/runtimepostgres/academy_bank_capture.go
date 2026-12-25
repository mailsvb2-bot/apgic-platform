package runtimepostgres

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/academy"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/booking"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/ledger"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/payments"
)

// AcademyBankCaptureResult is the result of one committed canonical Commerce
// capture. Applied=false means a verified retry found the existing purchase.
type AcademyBankCaptureResult struct {
	OrderID          string
	PaymentAttemptID string
	EntitlementID    string
	RegistrationID   string
	RefundRequested  bool
	Applied          bool
	Active           bool
}

type academyBankCaptureBasis struct {
	AttemptID       string
	Reference       string
	BuyerID         string
	ProductID       string
	ProviderID      string
	Beneficiary     string
	AmountMinor     int64
	State           string
	BookingID       string
	LiveEventHoldID string
	ConfigID        string
}

// AcademyCommitBankCapture requires an authentic signed bank CONFIRMED webhook
// AND an independently fetched CONFIRMED GetState for exactly the durable
// OrderId/PaymentId/terminal/amount. Neither one alone mints paid access.
// It atomically commits the canonical webhook receipt, attempt transition,
// ledger, CAPTURED effect, verified transaction, entitlement and audit record.
// The bank request is outside the SQL transaction; the attempt is rechecked
// under FOR UPDATE before any economic write.
func (c *Checker) AcademyCommitBankCapture(ctx context.Context, orderID string,
	signedNotification []byte, bank *payments.TBankAcquiring) (AcademyBankCaptureResult, error) {
	if ctx == nil || !academyMediaUUID(orderID) || len(signedNotification) == 0 ||
		len(signedNotification) > 16384 || bank == nil {
		return AcademyBankCaptureResult{}, academy.ErrInvalid
	}
	if c == nil || c.db == nil {
		return AcademyBankCaptureResult{}, academy.ErrUnavailable
	}
	basis, err := c.academyBankCaptureBasis(ctx, orderID, false)
	if err != nil {
		return AcademyBankCaptureResult{}, err
	}
	terminal, paymentID, ok := academyParseTBankReference(basis.Reference)
	missingReference := basis.Reference == "" && basis.State == "SENT"
	if missingReference {
		var selector struct {
			Terminal string      `json:"TerminalKey"`
			Payment  json.Number `json:"PaymentId"`
		}
		if json.Unmarshal(signedNotification, &selector) != nil {
			return AcademyBankCaptureResult{}, academy.ErrDenied
		}
		terminal, paymentID = selector.Terminal, string(selector.Payment)
		_, _, ok = academyParseTBankReference("tbank/" + terminal + "/" + paymentID)
	}
	if !ok || terminal != bank.TerminalKey() {
		return AcademyBankCaptureResult{}, academy.ErrDenied
	}
	expected := payments.TBankCaptureExpectation{
		TerminalKey: terminal, OrderID: orderID, PaymentID: paymentID, AmountMinor: basis.AmountMinor,
	}
	proofCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if _, err := bank.VerifyCapturedNotification(signedNotification, expected); err != nil {
		return AcademyBankCaptureResult{}, academy.ErrDenied
	}
	// Save authenticated evidence before independent readback. The queue is
	// not a receipt and cannot authorize any economic effect.
	if basis.State != "SUCCEEDED" {
		if _, err = c.db.ExecContext(ctx, `INSERT INTO bank_capture_notification_recovery(attempt_id,signed_payload)
			SELECT id,$2 FROM payment_attempts WHERE id=$1::uuid AND state IN ('SENT','PENDING','AMBIGUOUS')
			ON CONFLICT(attempt_id) DO NOTHING`, basis.AttemptID, signedNotification); err != nil {
			return AcademyBankCaptureResult{}, err
		}
	}
	confirmed, err := bank.GetState(proofCtx, expected)
	if err != nil {
		// Valid signed payment notifications must be retried when the bank
		// cannot prove its current state. Never commit a payment on outage.
		return AcademyBankCaptureResult{}, academy.ErrUnavailable
	}
	if confirmed.OrderID != orderID || confirmed.PaymentID != paymentID ||
		confirmed.AmountMinor != basis.AmountMinor || confirmed.ProviderStatus != "CONFIRMED" {
		return AcademyBankCaptureResult{}, academy.ErrDenied
	}
	if missingReference {
		// Bind only after the same independent proof used by the capture writer.
		if err = c.bindBankInit(basis.BuyerID, orderID, basis.AttemptID, terminal, paymentID, basis.BookingID != ""); err != nil {
			return AcademyBankCaptureResult{}, err
		}
		basis.Reference = "tbank/" + terminal + "/" + paymentID
	}
	dbctx, dbCancel, tx, err := academyBegin(c)
	defer dbCancel()
	if err != nil {
		return AcademyBankCaptureResult{}, err
	}
	defer tx.Rollback()
	// Lock after the remote call. A concurrently revoked or reassigned
	// transaction can never be admitted using a stale pre-network read.
	// Booking-first order matches claim, cancellation and no-show approval.
	if basis.BookingID != "" {
		var locked string
		if err = tx.QueryRowContext(dbctx, "SELECT id::text FROM bookings WHERE id=$1::uuid FOR UPDATE", basis.BookingID).Scan(&locked); err != nil {
			return AcademyBankCaptureResult{}, err
		}
	}
	if basis.LiveEventHoldID != "" {
		// Event then hold then payment attempt: same canonical order as
		// seat cancellation and event lifecycle mutations.
		var locked string
		if err = tx.QueryRowContext(dbctx, `SELECT e.id::text FROM live_event_seat_holds h JOIN live_events e ON e.id=h.event_id
 WHERE h.id=$1::uuid FOR UPDATE OF e`, basis.LiveEventHoldID).Scan(&locked); err != nil {
			return AcademyBankCaptureResult{}, err
		}
		if err = tx.QueryRowContext(dbctx, `SELECT id::text FROM live_event_seat_holds WHERE id=$1::uuid FOR UPDATE`, basis.LiveEventHoldID).Scan(&locked); err != nil {
			return AcademyBankCaptureResult{}, err
		}
	}
	current, err := academyBankCaptureBasisTx(dbctx, tx, orderID, true)
	if err != nil {
		return AcademyBankCaptureResult{}, err
	}
	if current.AttemptID != basis.AttemptID || current.Reference != basis.Reference ||
		current.BuyerID != basis.BuyerID || current.ProductID != basis.ProductID ||
		current.ProviderID != basis.ProviderID || current.AmountMinor != basis.AmountMinor ||
		current.BookingID != basis.BookingID || current.LiveEventHoldID != basis.LiveEventHoldID || current.ConfigID != basis.ConfigID || current.Beneficiary != basis.Beneficiary {
		return AcademyBankCaptureResult{}, academy.ErrConflict
	}
	// Delete evidence only within the transaction that proves/commits the
	// economic effect. Any later failure rolls this deletion back.
	if _, err = tx.ExecContext(dbctx, "DELETE FROM bank_capture_notification_recovery WHERE attempt_id=$1::uuid", current.AttemptID); err != nil {
		return AcademyBankCaptureResult{}, err
	}
	// Preserve bank-origin deal identity in the same transaction as capture.
	// This is an observation, not an instruction to distribute funds.
	dealID, err := payments.TBankSignedDealID(signedNotification)
	if err != nil {
		return AcademyBankCaptureResult{}, err
	}
	if dealID != "" {
		if err = recordBankDealTx(dbctx, tx, current.AttemptID, current.ConfigID, dealID); err != nil {
			return AcademyBankCaptureResult{}, err
		}
	}
	outcome := AcademyBankCaptureResult{OrderID: orderID, PaymentAttemptID: current.AttemptID}
	if current.State == "SUCCEEDED" {
		if current.LiveEventHoldID != "" {
			if err = readLiveCapturedOutcomeTx(dbctx, tx, orderID, &outcome); err != nil {
				return AcademyBankCaptureResult{}, err
			}
			return outcome, tx.Commit()
		}
		if current.BookingID != "" {
			var exists bool
			err = tx.QueryRowContext(dbctx, `SELECT EXISTS(SELECT 1 FROM payment_effects e
				JOIN ledger_entries l ON l.id=e.ledger_entry_id
				WHERE e.attempt_id=$1::uuid AND e.effect_kind='CAPTURED' AND l.economic_event_ref=$2)`,
				current.AttemptID, orderID).Scan(&exists)
			if err != nil {
				return AcademyBankCaptureResult{}, err
			}
			if !exists {
				return AcademyBankCaptureResult{}, academy.ErrConflict
			}
			return outcome, tx.Commit()
		}
		var active bool
		err = tx.QueryRowContext(dbctx, `SELECT t.id::text,academy_entitlement_is_active(t.id)
 FROM store_entitlements t JOIN store_transaction_verifications v ON v.id=t.verification_id
 WHERE v.payment_attempt_id=$1::uuid AND v.order_id=$2::uuid
 AND v.identity_id=$3::uuid AND v.product_ref=$4`,
			current.AttemptID, orderID, current.BuyerID, current.ProductID).
			Scan(&outcome.EntitlementID, &active)
		if errors.Is(err, sql.ErrNoRows) {
			var restored bool
			outcome.EntitlementID, restored, err = restoreVerifiedAcademyEntitlementTx(dbctx, tx, current.AttemptID)
			if err == nil && !restored {
				err = academy.ErrConflict
			}
			active = restored
		}
		if err != nil {
			return AcademyBankCaptureResult{}, err
		}
		outcome.Active = active
		if err = tx.Commit(); err != nil {
			return AcademyBankCaptureResult{}, err
		}
		return outcome, nil
	}
	if current.State != "SENT" && current.State != "PENDING" && current.State != "AMBIGUOUS" {
		return AcademyBankCaptureResult{}, academy.ErrState
	}
	receiptID, err := academyID()
	if err != nil {
		return AcademyBankCaptureResult{}, err
	}
	ledgerID, err := academyID()
	if err != nil {
		return AcademyBankCaptureResult{}, err
	}
	effectID, err := academyID()
	if err != nil {
		return AcademyBankCaptureResult{}, err
	}
	verificationID, err := academyID()
	if err != nil {
		return AcademyBankCaptureResult{}, err
	}
	entitlementID, err := academyID()
	if err != nil {
		return AcademyBankCaptureResult{}, err
	}
	auditID, err := academyID()
	if err != nil {
		return AcademyBankCaptureResult{}, err
	}
	digest := sha256.Sum256(signedNotification)
	eventID := "tbank/captured/" + terminal + "/" + paymentID
	evidenceRef := "tbank/confirmed/" + terminal + "/" + paymentID
	var accepted bool
	var reason string
	err = tx.QueryRowContext(dbctx, `SELECT accepted,reason_code FROM apgic_record_payment_webhook(
 $1::uuid,$2::uuid,$3,$4,now())`,
		receiptID, current.ProviderID, eventID, "sha256:"+hex.EncodeToString(digest[:])).Scan(&accepted, &reason)
	if err != nil {
		return AcademyBankCaptureResult{}, err
	}
	if !accepted || reason != "PAY_WEBHOOK_ACCEPTED" {
		return AcademyBankCaptureResult{}, academy.ErrConflict
	}
	result, err := tx.ExecContext(dbctx, `UPDATE payment_attempts
 SET state='SUCCEEDED',provider_evidence_ref=$1,updated_at=now()
 WHERE id=$2::uuid AND order_id=$3::uuid
 AND provider_reference=$4 AND state IN ('SENT','PENDING','AMBIGUOUS')`,
		evidenceRef, current.AttemptID, orderID, current.Reference)
	if err != nil {
		return AcademyBankCaptureResult{}, err
	}
	if count, _ := result.RowsAffected(); count != 1 {
		return AcademyBankCaptureResult{}, academy.ErrConflict
	}
	economicRef := "payment/" + current.AttemptID
	if current.BookingID != "" {
		economicRef = orderID
	}
	var occurredAt time.Time
	err = tx.QueryRowContext(dbctx, `INSERT INTO ledger_entries(
 id,debit_account_ref,credit_account_ref,amount_minor,currency,provider_evidence_ref,
 economic_event_ref,correlation_id,occurred_at)
 VALUES($1::uuid,$2,$3,$4,'RUB',$5,$6,$7,now()) RETURNING occurred_at`,
		ledgerID, "external-psp/tbank/"+terminal, current.Beneficiary, current.AmountMinor,
		evidenceRef, economicRef, "order/"+orderID).Scan(&occurredAt)
	if err != nil {
		return AcademyBankCaptureResult{}, fmt.Errorf("canonical bank ledger: %w", err)
	}
	_, err = tx.ExecContext(dbctx, `INSERT INTO payment_effects(
 id,receipt_id,attempt_id,effect_kind,provider_evidence_ref,ledger_entry_id,occurred_at)
 VALUES($1::uuid,$2::uuid,$3::uuid,'CAPTURED',$4,$5::uuid,now())`,
		effectID, receiptID, current.AttemptID, evidenceRef, ledgerID)
	if err != nil {
		return AcademyBankCaptureResult{}, fmt.Errorf("canonical bank effect: %w", err)
	}
	if current.LiveEventHoldID != "" {
		// Record independent signed webhook + bank readback provenance before
		// the registration SQL proof may consume this seat.
		_, err = tx.ExecContext(dbctx, `INSERT INTO audit_records(id,actor_id,action,scope,resource_ref,new_state,reason,policy_version,correlation_id)
 VALUES($1::uuid,'provider/tbank','payment.live_event_capture_committed',$2,$3,
 jsonb_build_object('order_id',$4::text,'attempt_id',$5::text,'hold_id',$6::text),
 'signed_webhook_and_bank_getstate_confirmed','live-event-tbank-capture-v1',$2)`, auditID, "order/"+orderID, "payment/"+current.AttemptID, orderID, current.AttemptID, current.LiveEventHoldID)
		if err != nil {
			return AcademyBankCaptureResult{}, err
		}
		outcome, err = c.fulfillCapturedLiveEventTx(dbctx, tx, current, orderID, outcome)
		if err != nil {
			return AcademyBankCaptureResult{}, err
		}
		if err = tx.Commit(); err != nil {
			return AcademyBankCaptureResult{}, err
		}
		outcome.Applied = true
		return outcome, nil
	}
	if current.BookingID != "" {
		entry := ledger.Entry{ID: ledgerID, DebitAccountRef: "external-psp/tbank/" + terminal,
			CreditAccountRef: current.Beneficiary, AmountMinor: current.AmountMinor, Currency: "RUB",
			ProviderEvidenceRef: evidenceRef, EconomicEventRef: economicRef,
			CorrelationID: "order/" + orderID, OccurredAt: occurredAt}
		if err = c.fulfillCapturedConsultationTx(dbctx, tx, current, entry); err != nil {
			return AcademyBankCaptureResult{}, err
		}
		if err = tx.Commit(); err != nil {
			return AcademyBankCaptureResult{}, err
		}
		outcome.Applied = true
		return outcome, nil
	}
	_, err = tx.ExecContext(dbctx, `INSERT INTO store_transaction_verifications(
 id,identity_id,order_id,payment_attempt_id,payment_effect_id,ledger_entry_id,
 provider_instance_id,external_transaction_id,product_ref,entitlement_kind,
 policy_snapshot_id,provider_evidence_ref,verified_at)
 VALUES($1::uuid,$2::uuid,$3::uuid,$4::uuid,$5::uuid,$6::uuid,$7::uuid,
 $8,$9,'ONE_TIME',NULL,$10,now())`,
		verificationID, current.BuyerID, orderID, current.AttemptID, effectID,
		ledgerID, current.ProviderID, current.Reference, current.ProductID, evidenceRef)
	if err != nil {
		return AcademyBankCaptureResult{}, fmt.Errorf("canonical bank verified purchase: %w", err)
	}
	_, err = tx.ExecContext(dbctx, `INSERT INTO store_entitlements(
 id,identity_id,product_ref,kind,state,verification_id,activated_at,updated_at)
 VALUES($1::uuid,$2::uuid,$3,'ONE_TIME','ACTIVE',$4::uuid,now(),now())`,
		entitlementID, current.BuyerID, current.ProductID, verificationID)
	if err != nil {
		return AcademyBankCaptureResult{}, fmt.Errorf("canonical bank entitlement: %w", err)
	}
	_, err = tx.ExecContext(dbctx, `INSERT INTO audit_records(
 id,actor_id,action,scope,resource_ref,new_state,reason,policy_version,correlation_id)
 VALUES($1::uuid,'provider/tbank','payment.capture_committed',$2,$3,
 jsonb_build_object('order_id',$4::text,'attempt_id',$5::text,'entitlement_id',$6::text),
 'signed_webhook_and_bank_getstate_confirmed','academy-tbank-capture-v1',$7)`,
		auditID, "order/"+orderID, "payment/"+current.AttemptID, orderID,
		current.AttemptID, entitlementID, "order/"+orderID)
	if err != nil {
		return AcademyBankCaptureResult{}, fmt.Errorf("canonical bank capture audit: %w", err)
	}
	if err = tx.Commit(); err != nil {
		return AcademyBankCaptureResult{}, err
	}
	outcome.EntitlementID = entitlementID
	outcome.Applied = true
	outcome.Active = true
	return outcome, nil
}

// fulfillCapturedConsultationTx consumes the already committed-in-this-transaction
// signed economic effect. Never resurrect an expired/cancelled booking.
func (c *Checker) fulfillCapturedConsultationTx(ctx context.Context, tx *sql.Tx, basis academyBankCaptureBasis, entry ledger.Entry) error {
	var booked booking.Booking
	var state string
	var now time.Time
	var restricted bool
	err := tx.QueryRowContext(ctx, `SELECT b.id::text,b.state,b.hold_expires_at,clock_timestamp(),
		apgic_account_restricted(b.client_identity_id) OR apgic_account_restricted(s.specialist_identity_id)
		FROM bookings b JOIN booking_slots s ON s.id=b.slot_id WHERE b.id=$1::uuid FOR UPDATE OF b`, basis.BookingID).
		Scan(&booked.ID, &state, &booked.HoldExpiresAt, &now, &restricted)
	if err != nil {
		return err
	}
	booked.State = booking.State(state)
	if booked.State == booking.StatePendingPayment && now.Before(booked.HoldExpiresAt) && !restricted {
		booked.State = booking.StateConfirmed
		booked.UpdatedAt = now
		if err = c.finalizeBookingLedgerTx(ctx, tx, &booked, entry); err != nil {
			return err
		}
		return persistBookingConfirmationNoticeTx(ctx, tx, booked.ID)
	}
	if booked.State == booking.StatePendingPayment && !now.Before(booked.HoldExpiresAt) {
		if _, err = tx.ExecContext(ctx, `UPDATE bookings SET state='EXPIRED',updated_at=GREATEST(now(),hold_expires_at,updated_at)
			WHERE id=$1::uuid`, booked.ID); err != nil {
			return err
		}
		booked.State = booking.StateExpired
	}
	if booked.State == booking.StatePendingPayment && restricted {
		if _, err = tx.ExecContext(ctx, `UPDATE bookings SET state='CANCELLED',updated_at=$2
			WHERE id=$1::uuid`, booked.ID, now); err != nil {
			return err
		}
		booked.State = booking.StateCancelled
	}
	if booked.State != booking.StateExpired && booked.State != booking.StateCancelled {
		return academy.ErrConflict
	}
	// Capture remains a fact even if fulfillment became impossible. Request
	// a full reversal through the original provider, never another charge.
	refundID, err := academyID()
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO refund_requests
		(id,booking_id,order_id,original_payment_attempt_id,original_provider_config_id,
		amount_minor,currency,policy_version,policy_decision,reason_code,idempotency_key,
		execution_owner,state,created_at,updated_at)
		VALUES($1::uuid,$2::uuid,$3::uuid,$4::uuid,$5::uuid,$6,'RUB',
		'booking-late-capture-v1','ALLOW','CAPTURE_AFTER_BOOKING_CLOSED',$7,'EXTERNAL_PROVIDER','REQUESTED',now(),now())`,
		refundID, booked.ID, entry.EconomicEventRef, basis.AttemptID, basis.ConfigID, entry.AmountMinor, "late-capture:"+basis.AttemptID)
	if err != nil {
		return err
	}
	event, err := bookingLedgerOutboxEvent(&booked, entry)
	if err != nil {
		return err
	}
	return ensureOutboxEventTx(ctx, tx, event)
}

func academyParseTBankReference(ref string) (terminal, paymentID string, ok bool) {
	parts := strings.Split(ref, "/")
	if len(parts) != 3 || parts[0] != "tbank" || parts[1] == "" || parts[2] == "" ||
		len(parts[1]) > 128 || len(parts[2]) > 32 {
		return "", "", false
	}
	for _, c := range parts[2] {
		if c < '0' || c > '9' {
			return "", "", false
		}
	}
	return parts[1], parts[2], true
}

func (c *Checker) academyBankCaptureBasis(ctx context.Context, orderID string, lock bool) (academyBankCaptureBasis, error) {
	if lock {
		return academyBankCaptureBasis{}, academy.ErrInvalid
	}
	var b academyBankCaptureBasis
	err := c.db.QueryRowContext(ctx, academyBankCaptureSQL(false), orderID).Scan(
		&b.AttemptID, &b.Reference, &b.BuyerID, &b.ProductID, &b.ProviderID,
		&b.Beneficiary, &b.AmountMinor, &b.State, &b.BookingID, &b.ConfigID, &b.LiveEventHoldID)
	if errors.Is(err, sql.ErrNoRows) {
		return academyBankCaptureBasis{}, academy.ErrDenied
	}
	return b, err
}

func academyBankCaptureBasisTx(ctx context.Context, tx *sql.Tx, orderID string, lock bool) (academyBankCaptureBasis, error) {
	var b academyBankCaptureBasis
	err := tx.QueryRowContext(ctx, academyBankCaptureSQL(lock), orderID).Scan(
		&b.AttemptID, &b.Reference, &b.BuyerID, &b.ProductID, &b.ProviderID,
		&b.Beneficiary, &b.AmountMinor, &b.State, &b.BookingID, &b.ConfigID, &b.LiveEventHoldID)
	if errors.Is(err, sql.ErrNoRows) {
		return academyBankCaptureBasis{}, academy.ErrDenied
	}
	return b, err
}

func academyBankCaptureSQL(lock bool) string {
	sqlText := `SELECT pa.id::text,COALESCE(pa.provider_reference,''),
 COALESCE(o.direct_buyer_identity_id,b.client_identity_id)::text,o.product_id::text,
 cfg.provider_instance_id::text,o.payout_beneficiary_ref,
 pa.amount_minor,pa.state,COALESCE(o.booking_id::text,''),cfg.id::text,COALESCE(o.live_event_hold_id::text,'')
 FROM orders o JOIN payment_attempts pa ON pa.order_id=o.id
 LEFT JOIN bookings b ON b.id=o.booking_id
 LEFT JOIN booking_slots s ON s.id=b.slot_id
 JOIN payment_routing_decisions route ON route.id=pa.routing_decision_id
 JOIN payment_provider_config_versions cfg ON cfg.id=route.provider_config_id
 JOIN connector_instances ci ON ci.id=cfg.provider_instance_id
 WHERE o.id=$1::uuid
 AND ((o.booking_id IS NULL AND o.direct_buyer_identity_id IS NOT NULL)
 OR (b.id IS NOT NULL AND s.tenant_scope='specialist/live'))
 AND o.product_id IS NOT NULL AND ci.provider_kind='TBANK'
 AND route.selected_rail_code='APGIC_PAYMENT_PROVIDER'
 AND route.selected_method_code='BANK_CARD'
 AND (pa.provider_reference LIKE 'tbank/%' OR (pa.state='SENT' AND pa.provider_reference IS NULL))
 ORDER BY pa.created_at DESC LIMIT 1`
	if lock {
		sqlText += ` FOR UPDATE OF pa`
	}
	return sqlText
}
