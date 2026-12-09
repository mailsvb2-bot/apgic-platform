package runtimepostgres

import (
	"context"
	"database/sql"
	"errors"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/persistentid"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/specialist"
)

// SubmitBookingServiceReport records a client allegation, never a confirmed
// safety incident. Booking ownership is derived inside the transaction.
func (c *Checker) SubmitBookingServiceReport(ctx context.Context, actor, bookingID, kind string) (string, error) {
	if !feedbackUUID.MatchString(actor) || !feedbackUUID.MatchString(bookingID) ||
		(kind != "COMPLAINT" && kind != "SAFETY_REPORT") {
		return "", specialist.ErrFeedbackInvalid
	}
	ctx, cancel := context.WithTimeout(ctx, specialistWriteTimeout)
	defer cancel()
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1, 7301))", actor); err != nil {
		return "", err
	}
	var allowed bool
	err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM bookings b
		JOIN booking_slots s ON s.id=b.slot_id
		WHERE b.id=$1::uuid AND b.client_identity_id=$2::uuid
		AND s.tenant_scope='specialist/live'
		AND b.state IN ('CONFIRMED','COMPLETED','NO_SHOW','CANCELLED'))
		AND NOT apgic_account_restricted($2::uuid)
		AND NOT EXISTS(SELECT 1 FROM delete_account_requests
			WHERE identity_id=$2::uuid AND state<>'REQUESTED')`, bookingID, actor).Scan(&allowed)
	if err != nil {
		return "", err
	}
	if !allowed {
		return "", specialist.ErrFeedbackNotEligible
	}
	id, err := persistentid.New()
	if err != nil {
		return "", err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO booking_service_reports(id,booking_id,kind)
		VALUES($1::uuid,$2::uuid,$3) ON CONFLICT(booking_id,kind) DO NOTHING`, id, bookingID, kind); err != nil {
		return "", err
	}
	err = tx.QueryRowContext(ctx, `SELECT id::text FROM booking_service_reports
		WHERE booking_id=$1::uuid AND kind=$2`, bookingID, kind).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", specialist.ErrFeedbackNotEligible
	}
	if err != nil {
		return "", err
	}
	return id, tx.Commit()
}
