package runtimepostgres

import (
	"context"
	"database/sql"
	"errors"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/calendar"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/liveevents"
)

// ReadLiveEventCalendarExport binds one signed participant to the existing
// registration/payment truth in one PostgreSQL statement. No booking, payment,
// notification, media grant, provider operation or persistence is performed.
func (c *Checker) ReadLiveEventCalendarExport(ctx context.Context, actor, eventID string) (calendar.LiveEventExport, error) {
	var out calendar.LiveEventExport
	if c == nil || c.db == nil || ctx == nil || !academyMediaUUID(actor) || !academyMediaUUID(eventID) {
		return out, liveevents.ErrInvalid
	}
	ctx, stop := context.WithTimeout(ctx, financeTimeout)
	defer stop()
	err := c.db.QueryRowContext(ctx, `SELECT r.id::text,e.state,r.state,e.starts_at,e.ends_at,GREATEST(e.updated_at,r.registered_at),
 (apgic_live_registration_has_access(r.id) AND NOT EXISTS(SELECT 1 FROM live_event_bans b WHERE b.event_id=e.id AND b.identity_id=r.identity_id))
 FROM live_event_registrations r JOIN live_events e ON e.id=r.event_id
 WHERE r.event_id=$1::uuid AND r.identity_id=$2::uuid AND NOT apgic_account_restricted(r.identity_id)
 AND NOT EXISTS(SELECT 1 FROM delete_account_requests d WHERE d.identity_id=r.identity_id AND d.state<>'REQUESTED')`, eventID, actor).
		Scan(&out.RegistrationID, &out.EventState, &out.RegistrationState, &out.StartsAt, &out.EndsAt, &out.UpdatedAt, &out.Confirmed)
	if errors.Is(err, sql.ErrNoRows) {
		return out, liveevents.ErrNotFound
	}
	return out, err
}
