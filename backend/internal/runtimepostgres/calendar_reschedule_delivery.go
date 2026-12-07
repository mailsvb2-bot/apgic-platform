package runtimepostgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/connector"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/security"
)

// DeliverCalendarReschedules executes only revisions bound to an existing
// external event. The provider must implement idempotent replacement by key.
func (c *Checker) DeliverCalendarReschedules(ctx context.Context, instance connector.Instance, provider connector.Provider, principal security.AuthenticatedServicePrincipal, limit int) (int, error) {
	if c == nil || c.db == nil || limit < 1 || limit > 1000 || instance.Capability != connector.CapabilityCalendar {
		return 0, connector.ErrInvalidConnector
	}
	rows, err := c.db.QueryContext(ctx, `SELECT j.id::text FROM calendar_sync_jobs j
		WHERE j.provider_instance_id=$1::uuid AND (j.idempotency_key LIKE 'calendar-reschedule:%' OR j.idempotency_key LIKE 'calendar-cancel:%')
		AND (j.state='PENDING' OR (j.state='FAILED_RETRYABLE' AND j.updated_at<clock_timestamp()-interval '1 minute'))
		ORDER BY j.operator_retry_requested_at ASC NULLS LAST,j.created_at,j.id LIMIT $2`, instance.ID, limit)
	if err != nil {
		return 0, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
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
	done := 0
	var failures []error
	for _, id := range ids {
		ok, err := c.deliverCalendarReschedule(ctx, instance, provider, principal, id)
		if err != nil {
			failures = append(failures, err)
		}
		if ok {
			done++
		}
	}
	return done, errors.Join(failures...)
}

func (c *Checker) deliverCalendarReschedule(parent context.Context, instance connector.Instance, provider connector.Provider, principal security.AuthenticatedServicePrincipal, id string) (bool, error) {
	ctx, cancel := context.WithTimeout(parent, 15*time.Second)
	defer cancel()
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var bookingID string
	err = tx.QueryRowContext(ctx, `SELECT b.id::text FROM bookings b JOIN calendar_sync_jobs j ON j.booking_id=b.id
		WHERE j.id=$1::uuid FOR UPDATE OF b SKIP LOCKED`, id).Scan(&bookingID)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var target, eventRef, key, state, kind, config, status string
	var starts, ends time.Time
	var cancellation bool
	err = tx.QueryRowContext(ctx, `SELECT j.target_ref,j.provider_event_ref,j.idempotency_key,b.state,
		ci.provider_kind,ci.config_ref,ci.status,b.starts_at,b.ends_at,j.idempotency_key LIKE 'calendar-cancel:%'
		FROM calendar_sync_jobs j JOIN bookings b ON b.id=j.booking_id
		JOIN connector_instances ci ON ci.id=j.provider_instance_id
		LEFT JOIN booking_reschedules r ON r.booking_id=b.id AND split_part(j.idempotency_key,':',2)=r.id::text
		WHERE j.id=$1::uuid AND j.provider_instance_id=$2::uuid AND ci.capability_class='CALENDAR_PROVIDER'
		AND (j.state='PENDING' OR (j.state='FAILED_RETRYABLE' AND j.updated_at<clock_timestamp()-interval '1 minute')) AND ((j.idempotency_key LIKE 'calendar-cancel:%' AND b.state IN ('CANCELLED','EXPIRED'))
		OR (j.idempotency_key LIKE 'calendar-reschedule:%' AND b.slot_id=r.new_slot_id
		AND b.starts_at=r.new_starts_at AND b.ends_at=r.new_ends_at))
		AND NOT EXISTS(SELECT 1 FROM calendar_sync_jobs newer WHERE newer.booking_id=j.booking_id
			AND newer.provider_instance_id=j.provider_instance_id AND newer.target_ref=j.target_ref AND newer.booking_version>j.booking_version)
		FOR UPDATE OF j`, id, instance.ID).Scan(&target, &eventRef, &key, &state, &kind, &config, &status, &starts, &ends, &cancellation)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if kind != instance.ProviderKind || config != instance.ConfigRef || status != "ACTIVE" {
		return false, connector.ErrConnectorUnavailable
	}
	instance.Status = connector.Status(status)
	next := "CONFLICT"
	if state == "CONFIRMED" || cancellation {
		operation := "update_existing"
		if cancellation {
			operation = "delete_existing"
		}
		payload, err := json.Marshal(map[string]any{"operation": operation, "target_ref": target,
			"provider_event_ref": eventRef, "starts_at": starts.UTC(), "ends_at": ends.UTC()})
		if err != nil {
			return false, err
		}
		result, err := connector.Execute(ctx, instance, provider, principal, connector.Request{
			IdempotencyKey: key, SubjectID: bookingID, Payload: payload,
		}, connector.ExecutionPolicy{})
		if err != nil {
			return false, err
		}
		switch result.Outcome {
		case connector.OutcomeSuccess:
			if result.ProviderReference == eventRef {
				next = "SYNCED"
			}
		case connector.OutcomeRetryableFailure:
			next = "FAILED_RETRYABLE"
		}
	}
	if _, err = tx.ExecContext(ctx, `UPDATE calendar_sync_jobs SET state=$2,updated_at=clock_timestamp(),operator_retry_requested_at=NULL
		WHERE id=$1::uuid`, id, next); err != nil {
		return false, err
	}
	if err = tx.Commit(); err != nil {
		return false, err
	}
	return next == "SYNCED", nil
}
