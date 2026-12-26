package runtimepostgres

import (
	"context"
	"fmt"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/liveevents"
)

// LiveEventsReady prevents the R9 feature flag from making a deployment appear
// healthy before its tenant, registration, attendance and migration guards exist.
func (c *Checker) LiveEventsReady(ctx context.Context) error {
	if c == nil || c.db == nil {
		return liveevents.ErrUnavailable
	}
	var migrated bool
	err := c.db.QueryRowContext(ctx, `SELECT
  to_regclass('public.live_events') IS NOT NULL
  AND to_regclass('public.live_event_registrations') IS NOT NULL
  AND to_regclass('public.live_event_attendance_facts') IS NOT NULL
  AND to_regclass('public.live_event_mutations') IS NOT NULL
  AND to_regclass('public.live_event_bans') IS NOT NULL
  AND to_regclass('public.live_event_attendance_snapshots') IS NOT NULL
  AND EXISTS(SELECT 1 FROM pg_attribute WHERE attrelid='public.live_event_attendance_snapshots'::regclass AND attname='media_ready_count' AND NOT attisdropped)
  AND to_regclass('public.live_event_reminder_intents') IS NOT NULL
  AND to_regprocedure('public.apgic_r9_schedule_reminders()') IS NOT NULL
  AND to_regprocedure('public.apgic_r9_attendance_snapshot_guard()') IS NOT NULL
  AND EXISTS(SELECT 1 FROM pg_attribute WHERE attrelid='public.live_events'::regclass AND attname='ucr_conference_id' AND NOT attisdropped)
  AND EXISTS(SELECT 1 FROM pg_attribute WHERE attrelid='public.live_events'::regclass AND attname='product_id' AND NOT attisdropped)
  AND to_regprocedure('public.apgic_live_event_commercial_guard()') IS NOT NULL
  AND to_regprocedure('public.apgic_live_event_no_free_paid_registration()') IS NOT NULL
  AND to_regclass('public.live_event_seat_holds') IS NOT NULL
  AND to_regprocedure('public.apgic_live_event_seat_hold_guard()') IS NOT NULL
  AND to_regprocedure('public.apgic_live_event_payment_attempt_closed()') IS NOT NULL
  AND to_regprocedure('public.apgic_live_event_capture_proven(uuid)') IS NOT NULL
  AND to_regprocedure('public.apgic_live_registration_has_access(uuid)') IS NOT NULL
  AND EXISTS(SELECT 1 FROM pg_attribute WHERE attrelid='public.live_event_registrations'::regclass AND attname='payment_order_id' AND NOT attisdropped)
  AND EXISTS(SELECT 1 FROM pg_attribute WHERE attrelid='public.orders'::regclass AND attname='live_event_hold_id' AND NOT attisdropped)
  AND to_regprocedure('public.apgic_r9_event_guard()') IS NOT NULL
  AND to_regprocedure('public.apgic_r9_registration_guard()') IS NOT NULL
  AND to_regprocedure('public.apgic_r9_attendance_guard()') IS NOT NULL
 AND to_regprocedure('public.apgic_live_event_notices(uuid,uuid,uuid)') IS NOT NULL
 AND to_regprocedure('public.apgic_live_event_notice_delivery_closed()') IS NOT NULL
 AND to_regclass('public.live_event_free_registration_owner_cursor_idx') IS NOT NULL
`).Scan(&migrated)
	if err != nil {
		return fmt.Errorf("R9 live events readiness query: %w", err)
	}
	if !migrated {
		return fmt.Errorf("R9 live events schema/guards missing: %w", liveevents.ErrUnavailable)
	}
	return nil
}
