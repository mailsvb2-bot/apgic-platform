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
	return c.changeUnusedSlot(ctx, identityID, slotID, nil, nil, start, end)
}

func (c *Checker) ChangeUnusedSlotExpected(ctx context.Context, identityID, slotID string, expected specialist.ScheduleSlotIncarnation, policy *specialist.SchedulePolicy, start, end *time.Time) error {
	if !financeUUIDPattern.MatchString(slotID) || !financeUUIDPattern.MatchString(expected.OfferID) ||
		expected.CreatedAt.IsZero() || expected.StartsAt.IsZero() || !expected.EndsAt.After(expected.StartsAt) ||
		(policy != nil && !policy.Valid()) {
		return specialist.ErrSlotInvalid
	}
	return c.changeUnusedSlot(ctx, identityID, slotID, &expected, policy, start, end)
}

func (c *Checker) changeUnusedSlot(ctx context.Context, identityID, slotID string, expected *specialist.ScheduleSlotIncarnation, policy *specialist.SchedulePolicy, start, end *time.Time) error {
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

	if err = requireScheduleOwner(ctx, tx, identityID); err != nil {
		return err
	}
	if err = changeUnusedSlotCheckedTx(ctx, tx, identityID, slotID, expected, policy, start, end); err != nil {
		return err
	}
	return tx.Commit()
}

// changeUnusedSlotTx is the single slot mutation owner for both self-service and administration.
func changeUnusedSlotTx(ctx context.Context, tx *sql.Tx, identityID, slotID string, start, end *time.Time) error {
	// Administrative callers retain their separately authorized mutation path.
	return changeUnusedSlotCheckedTx(ctx, tx, identityID, slotID, nil, nil, start, end)
}

func changeUnusedSlotCheckedTx(ctx context.Context, tx *sql.Tx, identityID, slotID string, expected *specialist.ScheduleSlotIncarnation, policy *specialist.SchedulePolicy, start, end *time.Time) error {
	if (start == nil) != (end == nil) {
		return specialist.ErrSlotInvalid
	}
	if start != nil && (!start.After(time.Now().UTC().Add(15*time.Minute)) || !end.After(*start) || end.Sub(*start) > 4*time.Hour) {
		return specialist.ErrSlotInvalid
	}
	// A Hold first locks booking_slots, then its live-eligibility trigger
	// takes a shared offer lock (migration 000035), then its schedule guard
	// takes the specialist's policy lock (migration 000146). Follow that
	// order here. In particular do not hold the offer while waiting for the
	// slot: an in-flight Hold would need that offer to finish.
	var offerID, profileID string
	var oldStart, oldEnd, oldCreated time.Time
	var retired bool
	err := tx.QueryRowContext(ctx, `
SELECT specialist_offer_id::text,starts_at,ends_at,created_at,retired FROM booking_slots
WHERE id::text=$1 AND specialist_identity_id::text=$2 AND tenant_scope='specialist/live'
FOR UPDATE`, slotID, identityID).Scan(&offerID, &oldStart, &oldEnd, &oldCreated, &retired)
	if errors.Is(err, sql.ErrNoRows) {
		return specialist.ErrOfferNotAuthorized
	}
	if err != nil {
		return err
	}
	if retired {
		return specialist.ErrSlotConflict
	}
	// Recheck the exact offer and its current owner under the offer lock.
	// The row identity came from the already locked canonical slot, not the
	// request. Creation locks the offer without waiting on existing slots.
	err = tx.QueryRowContext(ctx, `
SELECT specialist_id::text FROM specialist_bookable_offers
WHERE id=$1::uuid AND specialist_identity_id::text=$2 FOR UPDATE`, offerID, identityID).Scan(&profileID)
	if errors.Is(err, sql.ErrNoRows) {
		return specialist.ErrOfferNotAuthorized
	}
	if err != nil {
		return err
	}
	if expected != nil {
		if offerID != expected.OfferID || !oldStart.Equal(expected.StartsAt) || !oldEnd.Equal(expected.EndsAt) || !oldCreated.Equal(expected.CreatedAt) {
			return specialist.ErrScheduleChanged
		}
		// Hold acquisition locks a slot before the schedule-policy advisory lock.
		// Match that order. The existing policy trigger shares this same lock.
		if err = requireExpectedSchedulePolicy(ctx, tx, identityID, policy); err != nil {
			return err
		}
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
INSERT INTO booking_slots (id,specialist_identity_id,tenant_scope,starts_at,ends_at,exclusive,specialist_offer_id,created_at)
VALUES ($1::uuid,$2::uuid,'specialist/live',$3,$4,true,$5::uuid,GREATEST(clock_timestamp(),$6::timestamptz+interval '1 microsecond'))`, newID, identityID, start.UTC(), end.UTC(), offerID, oldCreated)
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

// Every private schedule read/write uses the current signed account, not
// a cached specialist profile or an expected identity supplied by a client.
type scheduleQuery interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func requireScheduleOwner(ctx context.Context, q scheduleQuery, owner string) error {
	if !financeUUIDPattern.MatchString(owner) {
		return specialist.ErrOfferNotAuthorized
	}
	var allowed bool
	err := q.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM identities i WHERE id=$1::uuid
 AND NOT apgic_account_restricted(i.id)
 AND NOT EXISTS(SELECT 1 FROM delete_account_requests d WHERE d.identity_id=i.id AND d.state<>'REQUESTED'))`, owner).Scan(&allowed)
	if err != nil {
		return err
	}
	if !allowed {
		return specialist.ErrOfferNotAuthorized
	}
	return nil
}

func readSchedulePolicy(ctx context.Context, q scheduleQuery, owner string) (*specialist.SchedulePolicy, error) {
	var p specialist.SchedulePolicy
	err := q.QueryRowContext(ctx, `SELECT timezone,working_days,start_minute,end_minute,break_start,break_end,max_meetings,duty_start,duty_end,priority_start,priority_end
 FROM specialist_schedule_policies WHERE specialist_identity_id=$1::uuid`, owner).Scan(&p.Timezone, &p.WorkingDays, &p.StartMinute, &p.EndMinute, &p.BreakStart, &p.BreakEnd, &p.MaxMeetings, &p.DutyStart, &p.DutyEnd, &p.PriorityStart, &p.PriorityEnd)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &p, nil
}

func lockSchedulePolicy(ctx context.Context, tx *sql.Tx, owner string) error {
	_, err := tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(hashtextextended('apgic:schedule:'||($1::uuid)::text,0))", owner)
	return err
}

func requireExpectedSchedulePolicy(ctx context.Context, tx *sql.Tx, owner string, expected *specialist.SchedulePolicy) error {
	if err := lockSchedulePolicy(ctx, tx, owner); err != nil {
		return err
	}
	if err := requireScheduleOwner(ctx, tx, owner); err != nil {
		return err
	}
	actual, err := readSchedulePolicy(ctx, tx, owner)
	if err != nil {
		return err
	}
	if (actual == nil) != (expected == nil) || actual != nil && *actual != *expected {
		return specialist.ErrScheduleChanged
	}
	return nil
}

// ReadSchedulePolicy returns nil when no optional policy has been configured.
func (c *Checker) ReadSchedulePolicy(ctx context.Context, owner string) (*specialist.SchedulePolicy, error) {
	if c == nil || c.db == nil {
		return nil, errors.New("PostgreSQL unavailable")
	}
	ctx, cancel := context.WithTimeout(ctx, specialistWriteTimeout)
	defer cancel()
	tx, err := c.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err = requireScheduleOwner(ctx, tx, owner); err != nil {
		return nil, err
	}
	return readSchedulePolicy(ctx, tx, owner)
}

func (c *Checker) SaveSchedulePolicy(ctx context.Context, owner string, p specialist.SchedulePolicy) error {
	return c.saveSchedulePolicy(ctx, owner, false, nil, p)
}
func (c *Checker) SaveSchedulePolicyExpected(ctx context.Context, owner string, expected *specialist.SchedulePolicy, p specialist.SchedulePolicy) error {
	return c.saveSchedulePolicy(ctx, owner, true, expected, p)
}
func (c *Checker) saveSchedulePolicy(ctx context.Context, owner string, conditional bool, expected *specialist.SchedulePolicy, p specialist.SchedulePolicy) error {
	if c == nil || c.db == nil {
		return errors.New("PostgreSQL unavailable")
	}
	if !p.Valid() || expected != nil && !expected.Valid() {
		return specialist.ErrSlotInvalid
	}
	ctx, cancel := context.WithTimeout(ctx, specialistWriteTimeout)
	defer cancel()
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = requireScheduleOwner(ctx, tx, owner); err != nil {
		return err
	}
	if conditional {
		if err = requireExpectedSchedulePolicy(ctx, tx, owner, expected); err != nil {
			return err
		}
	} else if err = lockSchedulePolicy(ctx, tx, owner); err != nil {
		return err
	}
	result, err := tx.ExecContext(ctx, `
INSERT INTO specialist_schedule_policies(specialist_identity_id,timezone,working_days,start_minute,end_minute,break_start,break_end,max_meetings,duty_start,duty_end,priority_start,priority_end)
SELECT identity_id,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12 FROM specialist_profiles WHERE identity_id::text=$1
AND NOT apgic_account_restricted(identity_id) AND NOT EXISTS(SELECT 1 FROM delete_account_requests d WHERE d.identity_id=specialist_profiles.identity_id AND d.state<>'REQUESTED')
ON CONFLICT(specialist_identity_id) DO UPDATE SET timezone=EXCLUDED.timezone,working_days=EXCLUDED.working_days,
start_minute=EXCLUDED.start_minute,end_minute=EXCLUDED.end_minute,break_start=EXCLUDED.break_start,break_end=EXCLUDED.break_end,max_meetings=EXCLUDED.max_meetings,duty_start=EXCLUDED.duty_start,duty_end=EXCLUDED.duty_end,priority_start=EXCLUDED.priority_start,priority_end=EXCLUDED.priority_end`,
		owner, p.Timezone, p.WorkingDays, p.StartMinute, p.EndMinute, p.BreakStart, p.BreakEnd, p.MaxMeetings, p.DutyStart, p.DutyEnd, p.PriorityStart, p.PriorityEnd)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return specialist.ErrOfferNotAuthorized
	}
	return tx.Commit()
}
