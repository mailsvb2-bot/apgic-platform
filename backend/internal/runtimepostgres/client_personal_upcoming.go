package runtimepostgres

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/clientpersonal"
)

const upcomingBookingScopeSQL = ` AND b.starts_at >= $2 AND b.state IN ('HELD','PENDING_PAYMENT','CONFIRMED')`

// Shared canonical first-page and continuation projection. An anchor moved,
// cancelled, expired or no longer owned never silently changes stream position.
func readClientUpcomingTx(ctx context.Context, tx *sql.Tx, owner string, cursor *clientpersonal.HistoryCursor, now time.Time) (clientpersonal.UpcomingPage, error) {
	out := clientpersonal.UpcomingPage{IdentityID: owner, AsOf: now.UTC(), Items: []clientpersonal.Booking{}}
	query := clientPersonalBookingColumns + upcomingBookingScopeSQL
	args := []any{owner, now.UTC()}
	limitSQL := " LIMIT $3"
	if cursor != nil {
		var anchor bool
		err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM bookings b WHERE b.client_identity_id=$1::uuid
   AND b.starts_at>=$2 AND b.state IN ('HELD','PENDING_PAYMENT','CONFIRMED')
   AND b.starts_at=$3::timestamptz AND b.id=$4::uuid)`, owner, now.UTC(), cursor.StartsAt, cursor.BookingID).Scan(&anchor)
		if err != nil {
			return out, err
		}
		if !anchor {
			return out, clientpersonal.ErrUpcomingChanged
		}
		query += ` AND (b.starts_at,b.id)>($3::timestamptz,$4::uuid)`
		args = append(args, cursor.StartsAt, cursor.BookingID)
		limitSQL = " LIMIT $5"
	}
	args = append(args, clientpersonal.UpcomingPageLimit+1)
	rows, err := tx.QueryContext(ctx, query+` ORDER BY b.starts_at ASC,b.id ASC`+limitSQL, args...)
	if err != nil {
		return out, err
	}
	out.Items, err = scanPersonalBookings(rows)
	if err != nil {
		return out, err
	}
	if len(out.Items) > clientpersonal.UpcomingPageLimit {
		out.Items = out.Items[:clientpersonal.UpcomingPageLimit]
		last := out.Items[len(out.Items)-1]
		out.NextCursor = clientpersonal.EncodeCursor(last.StartsAt, last.ID)
	}
	return out, nil
}
func clientPersonalReadTx(ctx context.Context, c *Checker, owner string) (*sql.Tx, error) {
	if c == nil || c.db == nil {
		return nil, errors.New("postgres unavailable")
	}
	if !financeUUIDPattern.MatchString(owner) {
		return nil, clientpersonal.ErrIdentityNotFound
	}
	tx, err := c.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return nil, err
	}
	var allowed bool
	err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM identities i WHERE i.id=$1::uuid
 AND NOT apgic_account_restricted(i.id)
 AND NOT EXISTS(SELECT 1 FROM delete_account_requests d WHERE d.identity_id=i.id AND d.state<>'REQUESTED'))`, owner).Scan(&allowed)
	if err != nil {
		tx.Rollback()
		return nil, err
	}
	if !allowed {
		tx.Rollback()
		return nil, clientpersonal.ErrIdentityNotFound
	}
	return tx, nil
}
func (c *Checker) ReadClientUpcoming(ctx context.Context, owner string, cursor *clientpersonal.HistoryCursor, now time.Time) (clientpersonal.UpcomingPage, error) {
	var empty clientpersonal.UpcomingPage
	ctx, cancel := context.WithTimeout(ctx, clientPersonalTimeout)
	defer cancel()
	tx, err := clientPersonalReadTx(ctx, c, owner)
	if err != nil {
		return empty, err
	}
	defer tx.Rollback()
	page, err := readClientUpcomingTx(ctx, tx, owner, cursor, now)
	if err != nil {
		return empty, err
	}
	if err = tx.Commit(); err != nil {
		return empty, err
	}
	return page, nil
}
func (c *Checker) ReadClientUpcomingBooking(ctx context.Context, owner, id string, now time.Time) (clientpersonal.UpcomingBooking, error) {
	out := clientpersonal.UpcomingBooking{IdentityID: owner, AsOf: now.UTC()}
	if !financeUUIDPattern.MatchString(id) {
		return out, clientpersonal.ErrInvalidCursor
	}
	ctx, cancel := context.WithTimeout(ctx, clientPersonalTimeout)
	defer cancel()
	tx, err := clientPersonalReadTx(ctx, c, owner)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, clientPersonalBookingColumns+upcomingBookingScopeSQL+` AND b.id=$3::uuid`, owner, now.UTC(), id)
	if err != nil {
		return out, err
	}
	items, err := scanPersonalBookings(rows)
	if err != nil {
		return out, err
	}
	if len(items) > 1 {
		return out, errors.New("ambiguous upcoming booking")
	}
	if len(items) == 1 {
		out.Item = &items[0]
	}
	if err = tx.Commit(); err != nil {
		return out, err
	}
	return out, nil
}
