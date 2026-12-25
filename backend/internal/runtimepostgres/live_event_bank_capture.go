package runtimepostgres

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/academy"
)

func readLiveCapturedOutcomeTx(ctx context.Context, tx *sql.Tx, orderID string, outcome *AcademyBankCaptureResult) error {
	var proven bool
	if err := tx.QueryRowContext(ctx, `SELECT apgic_live_event_capture_proven($1::uuid)`, orderID).Scan(&proven); err != nil {
		return err
	}
	if !proven {
		return academy.ErrConflict
	}
	err := tx.QueryRowContext(ctx, `SELECT id::text,apgic_live_registration_has_access(id) FROM live_event_registrations WHERE payment_order_id=$1::uuid`, orderID).Scan(&outcome.RegistrationID, &outcome.Active)
	if err == nil {
		return nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM refund_requests WHERE order_id=$1::uuid
 AND policy_version='live-event-late-capture-v1' AND reason_code='CAPTURE_AFTER_LIVE_SEAT_CLOSED')`, orderID).Scan(&outcome.RefundRequested); err != nil {
		return err
	}
	if !outcome.RefundRequested {
		return academy.ErrConflict
	}
	return nil
}

// Called only after committed-in-this-transaction signed receipt, verified
// current provider readback, attempt, ledger and CAPTURED effect.
// Exactly one outcome: registered access OR full approved refund required.
func (c *Checker) fulfillCapturedLiveEventTx(ctx context.Context, tx *sql.Tx, basis academyBankCaptureBasis, orderID string, out AcademyBankCaptureResult) (AcademyBankCaptureResult, error) {
	var eventID, org, buyer, holdState string
	var expires, starts, now time.Time
	var eligible bool
	err := tx.QueryRowContext(ctx, `SELECT e.id::text,e.organization_id::text,h.buyer_identity_id::text,h.state,h.expires_at,e.starts_at,clock_timestamp(),
 e.state='PUBLISHED' AND e.paid_reservations_enabled AND p.status='PUBLISHED'
 AND apgic_product_scope_active(p.id) AND NOT apgic_account_restricted(h.buyer_identity_id)
 AND NOT apgic_account_restricted(e.organizer_identity_id)
 AND NOT EXISTS(SELECT 1 FROM live_event_registrations r WHERE r.event_id=e.id AND r.identity_id=h.buyer_identity_id)
 FROM live_event_seat_holds h JOIN live_events e ON e.id=h.event_id JOIN products p ON p.id=e.product_id
 JOIN orders o ON o.live_event_hold_id=h.id AND o.id=$2::uuid
 WHERE h.id=$1::uuid AND h.buyer_identity_id=o.direct_buyer_identity_id AND h.product_id=o.product_id
 AND h.price_minor=o.amount_minor AND apgic_live_event_capture_proven(o.id)`, basis.LiveEventHoldID, orderID).
		Scan(&eventID, &org, &buyer, &holdState, &expires, &starts, &now, &eligible)
	if err != nil {
		return AcademyBankCaptureResult{}, err
	}
	if buyer != basis.BuyerID {
		return AcademyBankCaptureResult{}, academy.ErrConflict
	}
	if holdState == "ACTIVE" && expires.After(now) && starts.After(now) && eligible {
		// Atomic hold consumption frees its reserved capacity immediately before
		// creating the matching registration; event row lock excludes competitors.
		if _, err = tx.ExecContext(ctx, `UPDATE live_event_seat_holds SET state='CONSUMED',updated_at=clock_timestamp() WHERE id=$1::uuid`, basis.LiveEventHoldID); err != nil {
			return AcademyBankCaptureResult{}, err
		}
		reg, err := academyID()
		if err != nil {
			return AcademyBankCaptureResult{}, err
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO live_event_registrations(id,event_id,identity_id,payment_order_id,registered_at)
 VALUES($1::uuid,$2::uuid,$3::uuid,$4::uuid,clock_timestamp())`, reg, eventID, buyer, orderID); err != nil {
			return AcademyBankCaptureResult{}, err
		}
		if err = appendLiveEventOutbox(ctx, tx, eventID, org, buyer, "live_event.registered", now); err != nil {
			return AcademyBankCaptureResult{}, err
		}
		out.RegistrationID = reg
		out.Active = true
		return out, nil
	}
	if holdState == "ACTIVE" {
		state := "CANCELLED"
		if !expires.After(now) {
			state = "EXPIRED"
		}
		if _, err = tx.ExecContext(ctx, `UPDATE live_event_seat_holds SET state=$2,updated_at=clock_timestamp() WHERE id=$1::uuid`, basis.LiveEventHoldID, state); err != nil {
			return AcademyBankCaptureResult{}, err
		}
		holdState = state
	}
	if holdState != "CANCELLED" && holdState != "EXPIRED" {
		return AcademyBankCaptureResult{}, academy.ErrConflict
	}
	refund, err := academyID()
	if err != nil {
		return AcademyBankCaptureResult{}, err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO refund_requests(id,booking_id,order_id,original_payment_attempt_id,original_provider_config_id,
 amount_minor,currency,policy_version,policy_decision,reason_code,idempotency_key,execution_owner,state,created_at,updated_at)
 VALUES($1::uuid,NULL,$2::uuid,$3::uuid,$4::uuid,$5,'RUB','live-event-late-capture-v1','ALLOW','CAPTURE_AFTER_LIVE_SEAT_CLOSED',$6,'EXTERNAL_PROVIDER','REQUESTED',now(),now())`, refund, orderID, basis.AttemptID, basis.ConfigID, basis.AmountMinor, "live-event-late-capture:"+basis.AttemptID)
	if err != nil {
		return AcademyBankCaptureResult{}, err
	}
	if err = appendLiveEventOutbox(ctx, tx, eventID, org, buyer, "live_event.late_capture_refund_requested", now); err != nil {
		return AcademyBankCaptureResult{}, err
	}
	out.RefundRequested = true
	return out, nil
}
