package runtimepostgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/specialist"
)

// SpecialistWorkspace reads actual slots, bookings and provider session states.
// Ownership is checked by the trusted session identity inside the SQL query.
func (c *Checker) SpecialistWorkspace(ctx context.Context, identityID string, from, until time.Time) ([]specialist.WorkspaceEntry, error) {
	if c == nil || c.db == nil {
		return nil, errors.New("postgres checker is not initialized")
	}
	if !until.After(from) || until.Sub(from) > 370*24*time.Hour {
		return nil, specialist.ErrPublicDetailsInvalid
	}
	ctx, cancel := context.WithTimeout(ctx, specialistWriteTimeout)
	defer cancel()
	rows, err := c.db.QueryContext(ctx, `
SELECT slot.id::text, COALESCE(offer.id::text,''), COALESCE(booking.id::text,''), COALESCE(booking.state,''), COALESCE(o.id::text,''),
       COALESCE(session.state,''), slot.created_at, slot.starts_at, slot.ends_at, COALESCE(offer.topic_id,''),
       NOT slot.retired AND slot.starts_at > clock_timestamp()+interval '15 minutes'
       AND NOT EXISTS (SELECT 1 FROM booking_holds h WHERE h.slot_id=slot.id)
       AND NOT EXISTS (SELECT 1 FROM bookings b WHERE b.slot_id=slot.id),
       CASE
         WHEN slot.retired OR slot.starts_at <= clock_timestamp()+interval '15 minutes' THEN 'CLOSED'
         WHEN EXISTS (SELECT 1 FROM bookings b WHERE b.slot_id=slot.id AND b.state='CONFIRMED') THEN 'BOOKED'
         WHEN EXISTS (SELECT 1 FROM bookings b WHERE b.slot_id=slot.id AND b.state IN ('HELD','PENDING_PAYMENT'))
           OR EXISTS (SELECT 1 FROM booking_holds h WHERE h.slot_id=slot.id AND h.state='ACTIVE' AND h.expires_at>clock_timestamp()) THEN 'RESERVED'
         WHEN NOT slot.exclusive OR NOT COALESCE(apgic_live_offer_valid(offer.id),false)
           OR NOT apgic_schedule_allows(slot.specialist_identity_id,slot.starts_at,slot.ends_at,slot.id) THEN 'UNAVAILABLE'
         ELSE 'BOOKABLE'
       END, apgic_schedule_priority(slot.specialist_identity_id,slot.starts_at,slot.ends_at)
FROM booking_slots slot
JOIN specialist_profiles profile ON profile.identity_id=slot.specialist_identity_id
LEFT JOIN specialist_bookable_offers offer ON offer.id=slot.specialist_offer_id
LEFT JOIN bookings booking ON booking.slot_id=slot.id
LEFT JOIN orders o ON o.booking_id=booking.id
LEFT JOIN consultation_sessions session ON session.booking_id=booking.id
WHERE profile.identity_id=$1::uuid AND slot.tenant_scope='specialist/live'
  AND NOT apgic_account_restricted($1::uuid)
  AND NOT EXISTS(SELECT 1 FROM delete_account_requests d WHERE d.identity_id=$1::uuid AND d.state<>'REQUESTED')
  AND slot.starts_at >= $2 AND slot.starts_at < $3
ORDER BY slot.starts_at ASC,slot.id ASC,booking.id ASC`, identityID, from.UTC(), until.UTC())
	if err != nil {
		return nil, fmt.Errorf("read specialist workspace: %w", err)
	}
	defer rows.Close()
	entries := make([]specialist.WorkspaceEntry, 0)
	for rows.Next() {
		var entry specialist.WorkspaceEntry
		var createdAt time.Time
		if err := rows.Scan(&entry.SlotID, &entry.OfferID, &entry.BookingID, &entry.BookingState, &entry.OrderID,
			&entry.ConsultationState, &createdAt, &entry.StartsAt, &entry.EndsAt, &entry.TopicID, &entry.Editable, &entry.Availability, &entry.Priority); err != nil {
			return nil, fmt.Errorf("scan specialist booking: %w", err)
		}
		entry.SlotCreatedAt = &createdAt
		entry.Bookable = entry.Availability == "BOOKABLE"
		entries = append(entries, entry)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate specialist bookings: %w", err)
	}
	return entries, nil
}
