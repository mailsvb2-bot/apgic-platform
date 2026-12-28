package runtimepostgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/clientpersonal"
)

// The user cannot attest provider completion; SQL independently checks the provider-owned lifecycle.
func (c *Checker) CreateClientCheckIn(ctx context.Context, identity string, v clientpersonal.CheckInInput) (clientpersonal.CheckIn, error) {
	var empty clientpersonal.CheckIn
	if c == nil || c.db == nil {
		return empty, errors.New("postgres unavailable")
	}
	if err := clientpersonal.ValidateCheckIn(v); err != nil {
		return empty, err
	}
	ctx, cancel := context.WithTimeout(ctx, clientPersonalTimeout)
	defer cancel()
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return empty, err
	}
	defer tx.Rollback()
	if err = lockClientPersonalOwner(ctx, tx, identity); err != nil {
		return empty, err
	}
	var at time.Time
	err = tx.QueryRowContext(ctx, `INSERT INTO client_personal_check_ins
		(booking_id,client_identity_id,progress_code,match_satisfaction)
		SELECT b.id,b.client_identity_id,$3,$4 FROM bookings b
		JOIN consultation_sessions cs ON cs.booking_id=b.id
		WHERE b.id=$1::uuid AND b.client_identity_id=$2::uuid
		AND cs.client_identity_id=b.client_identity_id AND cs.state='COMPLETED'
		AND NOT apgic_account_restricted(b.client_identity_id)
		AND NOT EXISTS(SELECT 1 FROM delete_account_requests d WHERE d.identity_id=b.client_identity_id AND d.state<>'REQUESTED')
		ON CONFLICT (booking_id) DO NOTHING RETURNING recorded_at`,
		v.BookingID, identity, v.ProgressCode, v.MatchSatisfaction).Scan(&at)
	if err == nil {
		if err = tx.Commit(); err != nil {
			return empty, err
		}
		return clientpersonal.CheckIn{CheckInInput: v, RecordedAt: at}, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return empty, fmt.Errorf("insert client report: %w", err)
	}
	var progress string
	var satisfaction sql.NullInt16
	err = tx.QueryRowContext(ctx, `SELECT progress_code,match_satisfaction,recorded_at
		FROM client_personal_check_ins WHERE booking_id=$1::uuid AND client_identity_id=$2::uuid
		AND NOT apgic_account_restricted(client_identity_id)
		AND NOT EXISTS(SELECT 1 FROM delete_account_requests d WHERE d.identity_id=client_identity_id AND d.state<>'REQUESTED')`,
		v.BookingID, identity).Scan(&progress, &satisfaction, &at)
	if errors.Is(err, sql.ErrNoRows) {
		return empty, clientpersonal.ErrCheckInNotEligible
	}
	if err != nil {
		return empty, fmt.Errorf("read client report: %w", err)
	}
	if progress != v.ProgressCode || satisfaction.Valid != (v.MatchSatisfaction != nil) ||
		(satisfaction.Valid && int(satisfaction.Int16) != *v.MatchSatisfaction) {
		return empty, clientpersonal.ErrCheckInConflict
	}
	if err = tx.Commit(); err != nil {
		return empty, err
	}
	return clientpersonal.CheckIn{CheckInInput: v, RecordedAt: at, Idempotent: true}, nil
}

// ReadClientCheckIn recovers an ambiguous acknowledgement without creating a report.
func (c *Checker) ReadClientCheckIn(ctx context.Context, identity, booking string) (clientpersonal.CheckIn, error) {
	var out clientpersonal.CheckIn
	if c == nil || c.db == nil {
		return out, errors.New("postgres unavailable")
	}
	ctx, cancel := context.WithTimeout(ctx, clientPersonalTimeout)
	defer cancel()
	var satisfaction sql.NullInt16
	out.BookingID = booking
	err := c.db.QueryRowContext(ctx, `SELECT ci.progress_code,ci.match_satisfaction,ci.recorded_at FROM client_personal_check_ins ci
	WHERE ci.booking_id=$1::uuid AND ci.client_identity_id=$2::uuid
	AND NOT apgic_account_restricted(ci.client_identity_id)
	AND NOT EXISTS(SELECT 1 FROM delete_account_requests d WHERE d.identity_id=ci.client_identity_id AND d.state<>'REQUESTED')`, booking, identity).Scan(&out.ProgressCode, &satisfaction, &out.RecordedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return out, clientpersonal.ErrCheckInNotEligible
	}
	if err != nil {
		return out, err
	}
	if satisfaction.Valid {
		n := int(satisfaction.Int16)
		out.MatchSatisfaction = &n
	}
	out.Idempotent = true
	return out, nil
}
