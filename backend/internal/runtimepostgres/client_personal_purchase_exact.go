package runtimepostgres

import (
	"context"
	"errors"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/clientpersonal"
)

func consultationPurchaseEntries(bookings []clientpersonal.Booking) ([]clientpersonal.ConsultationPurchaseEntry, error) {
	out := make([]clientpersonal.ConsultationPurchaseEntry, 0, len(bookings))
	for _, b := range bookings {
		if b.OrderID == nil || b.OrderCreatedAt == nil || b.Purchase == nil {
			return nil, errors.New("canonical consultation purchase missing order basis")
		}
		out = append(out, clientpersonal.ConsultationPurchaseEntry{OrderID: *b.OrderID, OrderCreatedAt: *b.OrderCreatedAt, BookingID: b.ID, State: b.State, StartsAt: b.StartsAt, EndsAt: b.EndsAt, SpecialistName: b.SpecialistName, SpecialistProfession: b.SpecialistProfession, ConsultationState: b.ConsultationState, Purchase: *b.Purchase})
	}
	return out, nil
}

// ReadClientConsultationPurchase selects an exact row of the same purchase
// projection even when pagination or meeting chronology changes. No new owner.
func (c *Checker) ReadClientConsultationPurchase(ctx context.Context, owner, booking string) (clientpersonal.ConsultationPurchasePage, error) {
	out := clientpersonal.ConsultationPurchasePage{IdentityID: owner, Items: []clientpersonal.ConsultationPurchaseEntry{}}
	if !financeUUIDPattern.MatchString(booking) {
		return out, clientpersonal.ErrInvalidCursor
	}
	ctx, cancel := context.WithTimeout(ctx, clientPersonalTimeout)
	defer cancel()
	tx, err := clientPersonalReadTx(ctx, c, owner)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	if err = tx.QueryRowContext(ctx, "SELECT transaction_timestamp()").Scan(&out.ObservedAt); err != nil {
		return out, err
	}
	rows, err := tx.QueryContext(ctx, clientPersonalBookingColumns+` AND bs.tenant_scope='specialist/live' AND o.id IS NOT NULL AND b.id=$2::uuid`, owner, booking)
	if err != nil {
		return out, err
	}
	bookings, err := scanPersonalBookings(rows)
	if err != nil {
		return out, err
	}
	if len(bookings) > 1 {
		return out, errors.New("ambiguous consultation purchase")
	}
	out.Items, err = consultationPurchaseEntries(bookings)
	if err != nil {
		return out, err
	}
	if err = tx.Commit(); err != nil {
		return out, err
	}
	return out, nil
}
