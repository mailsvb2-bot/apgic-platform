package runtimepostgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/liveevents"
)

// ReadLiveEventAttendance is a private aggregate for the current active
// organization owner. Only authenticated UCR media-ready snapshots prove participation; connector JOINED merely proves transport admission.
func (c *Checker) ReadLiveEventAttendance(ctx context.Context, actor, organizationID, eventID string) (liveevents.AttendanceSummary, error) {
	if c == nil || c.db == nil {
		return liveevents.AttendanceSummary{}, liveevents.ErrUnavailable
	}
	tx, err := c.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return liveevents.AttendanceSummary{}, err
	}
	defer tx.Rollback()
	var owned bool
	err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM live_events e WHERE e.id=$1::uuid AND e.organization_id=$3::uuid AND `+liveOrganizerPredicate("e.organization_id", "$2::uuid")+`)`, eventID, actor, organizationID).Scan(&owned)
	if err != nil {
		return liveevents.AttendanceSummary{}, fmt.Errorf("check live event attendance scope: %w", err)
	}
	if !owned {
		return liveevents.AttendanceSummary{}, liveevents.ErrForbidden
	}
	var summary liveevents.AttendanceSummary
	summary.EventID = eventID
	err = tx.QueryRowContext(ctx, `WITH registrations AS (SELECT count(*) FILTER(WHERE state='REGISTERED') AS active, count(*) AS history
 FROM live_event_registrations WHERE event_id=$1::uuid)
 SELECT registrations.active,registrations.history,
 (SELECT count(DISTINCT identity_id) FROM live_event_attendance_snapshots
  WHERE event_id=$1::uuid),
 (SELECT count(*) FROM live_event_attendance_facts WHERE event_id=$1::uuid AND fact_type='JOINED'),
 (SELECT count(*) FROM live_event_attendance_facts WHERE event_id=$1::uuid AND fact_type='LEFT'),
 (SELECT count(*) FROM live_event_attendance_snapshots WHERE event_id=$1::uuid),
 (SELECT COALESCE(sum(connected_seconds),0) FROM (
  SELECT DISTINCT ON(identity_id) connected_seconds
  FROM live_event_attendance_snapshots WHERE event_id=$1::uuid
  ORDER BY identity_id,observed_at DESC,id DESC
 ) latest_per_person) FROM registrations`, eventID).
		Scan(&summary.Registered, &summary.RegistrationHistoryCount, &summary.JoinedParticipants, &summary.ProviderJoinFacts, &summary.ProviderLeaveFacts, &summary.MediaReadyObservations, &summary.TotalConnectedSeconds)
	if errors.Is(err, context.Canceled) {
		return liveevents.AttendanceSummary{}, err
	}
	if err != nil {
		return liveevents.AttendanceSummary{}, fmt.Errorf("aggregate signed attendance: %w", err)
	}
	summary.VerifiedEvidence = summary.MediaReadyObservations > 0
	if err = tx.Commit(); err != nil {
		return liveevents.AttendanceSummary{}, err
	}
	return summary, nil
}
