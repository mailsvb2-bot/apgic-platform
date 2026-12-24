package runtimepostgres

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/specialist"
)

// ChangeUnusedSlot replaces an unused immutable slot in one transaction.
// Slot UUIDs derive from specialist and start time; moving an existing UUID
// would violate the canonical reference and booking history.
func (c *Checker) ChangeUnusedSlot(ctx context.Context, identityID, slotID string, start, end *time.Time) error {
	if c == nil || c.db == nil {
		return errors.New("PostgreSQL unavailable")
	}
	if (start == nil) != (end == nil) {
		return specialist.ErrSlotInvalid
	}
	if start != nil && (!start.After(time.Now().UTC().Add(15*time.Minute)) || !end.After(*start) || end.Sub(*start) > 4*time.Hour) {
		return specialist.ErrSlotInvalid
	}
	ctx, cancel := context.WithTimeout(ctx, specialistWriteTimeout)
	defer cancel()
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if err = changeUnusedSlotTx(ctx, tx, identityID, slotID, start, end); err != nil {
		return err
	}
	return tx.Commit()
}

// changeUnusedSlotTx is the single slot mutation owner for both self-service and administration.
func changeUnusedSlotTx(ctx context.Context, tx *sql.Tx, identityID, slotID string, start, end *time.Time) error {
	if (start == nil) != (end == nil) {
		return specialist.ErrSlotInvalid
	}
	if start != nil && (!start.After(time.Now().UTC().Add(15*time.Minute)) || !end.After(*start) || end.Sub(*start) > 4*time.Hour) {
		return specialist.ErrSlotInvalid
	}
	// Lock the offer before the slot, matching the existing creation owner.
	var offerID, profileID string
	err := tx.QueryRowContext(ctx, `
SELECT offer.id::text, offer.specialist_id::text
FROM specialist_bookable_offers offer JOIN booking_slots slot ON slot.specialist_offer_id=offer.id
WHERE slot.id::text=$1 AND slot.specialist_identity_id::text=$2 AND slot.tenant_scope='specialist/live'
FOR UPDATE OF offer`, slotID, identityID).Scan(&offerID, &profileID)
	if errors.Is(err, sql.ErrNoRows) {
		return specialist.ErrOfferNotAuthorized
	}
	if err != nil {
		return err
	}
	var oldStart time.Time
	err = tx.QueryRowContext(ctx, `
SELECT starts_at FROM booking_slots WHERE id::text=$1 AND specialist_identity_id::text=$2
AND specialist_offer_id=$3::uuid AND tenant_scope='specialist/live' AND NOT retired FOR UPDATE`, slotID, identityID, offerID).Scan(&oldStart)
	if errors.Is(err, sql.ErrNoRows) {
		return specialist.ErrSlotConflict
	}
	if err != nil {
		return err
	}
	if !oldStart.After(time.Now().UTC().Add(15 * time.Minute)) {
		return specialist.ErrSlotInvalid
	}
	var used bool
	err = tx.QueryRowContext(ctx, `
SELECT EXISTS(SELECT 1 FROM booking_holds WHERE slot_id=$1::uuid)
OR EXISTS(SELECT 1 FROM bookings WHERE slot_id=$1::uuid)`, slotID).Scan(&used)
	if err != nil {
		return err
	}
	if used {
		return specialist.ErrSlotConflict
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM booking_slots WHERE id=$1::uuid`, slotID); err != nil {
		return err
	}
	if start != nil {
		newID, err := catalogSlotUUID(publicSlotRef(profileID, start.UTC()))
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `
INSERT INTO booking_slots (id,specialist_identity_id,tenant_scope,starts_at,ends_at,exclusive,specialist_offer_id)
VALUES ($1::uuid,$2::uuid,'specialist/live',$3,$4,true,$5::uuid)`, newID, identityID, start.UTC(), end.UTC(), offerID)
		if err != nil {
			if strings.Contains(err.Error(), "overlapping live specialist slot") || strings.Contains(err.Error(), "booking_slots_live_identity_start_unique") || strings.Contains(err.Error(), "booking_slots_pkey") {
				return specialist.ErrSlotConflict
			}
			if strings.Contains(err.Error(), "live slot requires active authorized priced offer") {
				return specialist.ErrOfferNotEligible
			}
			return err
		}
	}
	return nil
}

// ReadSchedulePolicy returns nil when no optional policy has been configured.
func (c *Checker) ReadSchedulePolicy(ctx context.Context, owner string) (*specialist.SchedulePolicy, error) {
	ctx, cancel := context.WithTimeout(ctx, specialistWriteTimeout)
	defer cancel()
	var p specialist.SchedulePolicy
	err := c.db.QueryRowContext(ctx, `SELECT timezone,working_days,start_minute,end_minute,break_start,break_end,max_meetings,duty_start,duty_end,priority_start,priority_end
FROM specialist_schedule_policies WHERE specialist_identity_id::text=$1`, owner).Scan(&p.Timezone, &p.WorkingDays, &p.StartMinute, &p.EndMinute, &p.BreakStart, &p.BreakEnd, &p.MaxMeetings, &p.DutyStart, &p.DutyEnd, &p.PriorityStart, &p.PriorityEnd)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &p, nil
}

func (c *Checker) SaveSchedulePolicy(ctx context.Context, owner string, p specialist.SchedulePolicy) error {
	if !p.Valid() {
		return specialist.ErrSlotInvalid
	}
	ctx, cancel := context.WithTimeout(ctx, specialistWriteTimeout)
	defer cancel()
	result, err := c.db.ExecContext(ctx, `
INSERT INTO specialist_schedule_policies(specialist_identity_id,timezone,working_days,start_minute,end_minute,break_start,break_end,max_meetings,duty_start,duty_end,priority_start,priority_end)
SELECT identity_id,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12 FROM specialist_profiles WHERE identity_id::text=$1
ON CONFLICT(specialist_identity_id) DO UPDATE SET timezone=EXCLUDED.timezone,working_days=EXCLUDED.working_days,
start_minute=EXCLUDED.start_minute,end_minute=EXCLUDED.end_minute,break_start=EXCLUDED.break_start,break_end=EXCLUDED.break_end,max_meetings=EXCLUDED.max_meetings,duty_start=EXCLUDED.duty_start,duty_end=EXCLUDED.duty_end,priority_start=EXCLUDED.priority_start,priority_end=EXCLUDED.priority_end`,
		owner, p.Timezone, p.WorkingDays, p.StartMinute, p.EndMinute, p.BreakStart, p.BreakEnd, p.MaxMeetings, p.DutyStart, p.DutyEnd, p.PriorityStart, p.PriorityEnd)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err == nil && n == 0 {
		return specialist.ErrOfferNotAuthorized
	}
	return err
}
