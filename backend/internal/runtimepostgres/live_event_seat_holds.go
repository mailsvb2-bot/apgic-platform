package runtimepostgres

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/liveevents"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/persistentid"
)

// Explicit non-payment release. Default off; enabling this reservation path
// does not authorize bank Init or delivery of paid services. The canonical
// capture owner can recover independently proven prior provider evidence.
func livePaidReservationsEnabled() bool {
	return os.Getenv("APGIC_LIVE_PAID_RESERVATION_ENABLED") == "true"
}

func (c *Checker) ActivateLivePaidReservations(ctx context.Context, actor, eventID string) (liveevents.Event, error) {
	if !livePaidReservationsEnabled() {
		return liveevents.Event{}, liveevents.ErrPaymentRequired
	}
	if c == nil || c.db == nil || !academyMediaUUID(actor) || !academyMediaUUID(eventID) {
		return liveevents.Event{}, liveevents.ErrInvalid
	}
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return liveevents.Event{}, err
	}
	defer tx.Rollback()
	var org, state string
	var price int64
	var enabled bool
	err = tx.QueryRowContext(ctx, `SELECT organization_id::text,state,price_minor,paid_reservations_enabled FROM live_events WHERE id=$1::uuid FOR UPDATE`, eventID).Scan(&org, &state, &price, &enabled)
	if errors.Is(err, sql.ErrNoRows) {
		return liveevents.Event{}, liveevents.ErrNotFound
	}
	if err != nil {
		return liveevents.Event{}, err
	}
	allowed, err := activeOrganizationOwner(ctx, tx, actor, org)
	if err != nil {
		return liveevents.Event{}, err
	}
	if !allowed {
		return liveevents.Event{}, liveevents.ErrForbidden
	}
	if state != "DRAFT" || price <= 0 {
		return liveevents.Event{}, liveevents.ErrConflict
	}
	if !enabled {
		if _, err = tx.ExecContext(ctx, `UPDATE live_events SET paid_reservations_enabled=true,updated_at=clock_timestamp() WHERE id=$1::uuid`, eventID); err != nil {
			return liveevents.Event{}, err
		}
		if err = appendLiveEventOutbox(ctx, tx, eventID, org, actor, "live_event.reservation_only_enabled", time.Now().UTC()); err != nil {
			return liveevents.Event{}, err
		}
	}
	if err = tx.Commit(); err != nil {
		return liveevents.Event{}, err
	}
	return c.LiveEvent(ctx, eventID, actor)
}

const liveSeatColumns = `id::text,event_id::text,product_id::text,price_minor,currency,
 CASE WHEN state='ACTIVE' AND expires_at<=clock_timestamp() THEN 'EXPIRED' ELSE state END,expires_at`

func scanLiveSeat(row interface{ Scan(...any) error }) (liveevents.SeatHold, error) {
	var hold liveevents.SeatHold
	err := row.Scan(&hold.ID, &hold.EventID, &hold.ProductID, &hold.PriceMinor, &hold.Currency, &hold.State, &hold.ExpiresAt)
	hold.PaymentAvailable = false
	return hold, err
}

func (c *Checker) ReserveLiveEventSeat(ctx context.Context, actor, eventID, key string) (liveevents.SeatHold, error) {
	if !livePaidReservationsEnabled() {
		return liveevents.SeatHold{}, liveevents.ErrPaymentRequired
	}
	if c == nil || c.db == nil || !academyMediaUUID(actor) || !academyMediaUUID(eventID) || !liveevents.ValidSeatReservationKey(key) {
		return liveevents.SeatHold{}, liveevents.ErrInvalid
	}
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return liveevents.SeatHold{}, err
	}
	defer tx.Rollback()
	var product, organizer, state, currency string
	var price int64
	var starts, now time.Time
	var cap int
	var enabled bool
	err = tx.QueryRowContext(ctx, `SELECT COALESCE(product_id::text,''),organizer_identity_id::text,state,
 price_minor,currency,starts_at,capacity,paid_reservations_enabled,clock_timestamp()
 FROM live_events WHERE id=$1::uuid FOR UPDATE`, eventID).Scan(&product, &organizer, &state, &price, &currency, &starts, &cap, &enabled, &now)
	if errors.Is(err, sql.ErrNoRows) {
		return liveevents.SeatHold{}, liveevents.ErrNotFound
	}
	if err != nil {
		return liveevents.SeatHold{}, err
	}
	if state != "PUBLISHED" {
		return liveevents.SeatHold{}, liveevents.ErrNotFound
	}
	if !enabled || price <= 0 || !starts.After(now) {
		return liveevents.SeatHold{}, liveevents.ErrConflict
	}
	if actor == organizer {
		return liveevents.SeatHold{}, liveevents.ErrForbidden
	}
	if _, err = tx.ExecContext(ctx, `UPDATE live_event_seat_holds SET state='EXPIRED',updated_at=clock_timestamp()
 WHERE event_id=$1::uuid AND state='ACTIVE' AND expires_at<=clock_timestamp()`, eventID); err != nil {
		return liveevents.SeatHold{}, err
	}
	var eligible bool
	if err = tx.QueryRowContext(ctx, `SELECT NOT apgic_account_restricted($1::uuid) AND EXISTS(SELECT 1 FROM products WHERE id=$2::uuid AND status='PUBLISHED' AND apgic_lock_product_scope(id))`, actor, product).Scan(&eligible); err != nil {
		return liveevents.SeatHold{}, err
	}
	if !eligible {
		return liveevents.SeatHold{}, liveevents.ErrForbidden
	}
	// Same key never extends an original hold. A different key while this
	// buyer has an active hold is a conflict, not an unrecorded alias.
	saved, e := scanLiveSeat(tx.QueryRowContext(ctx, `SELECT `+liveSeatColumns+` FROM live_event_seat_holds WHERE event_id=$1::uuid AND buyer_identity_id=$2::uuid AND idempotency_key=$3`, eventID, actor, key))
	if e == nil {
		if err = tx.Commit(); err != nil {
			return liveevents.SeatHold{}, err
		}
		return saved, nil
	}
	if !errors.Is(e, sql.ErrNoRows) {
		return liveevents.SeatHold{}, e
	}
	var alreadyActive bool
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM live_event_seat_holds WHERE event_id=$1::uuid AND buyer_identity_id=$2::uuid AND (state='CONSUMED' OR (state='ACTIVE' AND expires_at>clock_timestamp()))) OR EXISTS(SELECT 1 FROM live_event_registrations WHERE event_id=$1::uuid AND identity_id=$2::uuid) OR EXISTS(SELECT 1 FROM live_event_seat_holds h JOIN orders o ON o.live_event_hold_id=h.id JOIN payment_attempts pa ON pa.order_id=o.id WHERE h.event_id=$1::uuid AND h.buyer_identity_id=$2::uuid AND (pa.state IN ('SENT','PENDING','AMBIGUOUS') OR (pa.state='SUCCEEDED' AND NOT EXISTS(SELECT 1 FROM refund_requests r JOIN refund_effects re ON re.refund_request_id=r.id WHERE r.order_id=o.id AND r.state='SUCCEEDED'))))`, eventID, actor).Scan(&alreadyActive); err != nil {
		return liveevents.SeatHold{}, err
	}
	if alreadyActive {
		return liveevents.SeatHold{}, liveevents.ErrConflict
	}
	var occupied int
	if err = tx.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM live_event_registrations WHERE event_id=$1::uuid AND state='REGISTERED')
 +(SELECT count(*) FROM live_event_seat_holds WHERE event_id=$1::uuid AND state='ACTIVE' AND expires_at>clock_timestamp())`, eventID).Scan(&occupied); err != nil {
		return liveevents.SeatHold{}, err
	}
	if occupied >= cap {
		return liveevents.SeatHold{}, liveevents.ErrFull
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO identities(id) VALUES($1::uuid) ON CONFLICT DO NOTHING`, actor); err != nil {
		return liveevents.SeatHold{}, err
	}
	id, err := persistentid.New()
	if err != nil {
		return liveevents.SeatHold{}, err
	}
	expires := now.Add(10 * time.Minute)
	if starts.Before(expires) {
		expires = starts
	}
	hold, err := scanLiveSeat(tx.QueryRowContext(ctx, `INSERT INTO live_event_seat_holds(id,event_id,buyer_identity_id,product_id,price_minor,currency,idempotency_key,state,created_at,expires_at,updated_at)
 VALUES($1::uuid,$2::uuid,$3::uuid,$4::uuid,$5,$6,$7,'ACTIVE',$8,$9,$8) RETURNING `+liveSeatColumns, id, eventID, actor, product, price, currency, key, now, expires))
	if err != nil {
		return liveevents.SeatHold{}, err
	}
	if err = tx.Commit(); err != nil {
		return liveevents.SeatHold{}, err
	}
	return hold, nil
}

// Reuse the live refund owner's exact signed full-reversal policy and ledger
// proof already used by notification admission, scoped to this original hold.
const liveSeatRefundVerifiedSQL = `EXISTS(SELECT 1 FROM apgic_live_event_notice_refund_basis(refund.id,true) proof
 WHERE proof.event_id=h.event_id AND proof.recipient_identity_id=h.buyer_identity_id AND proof.hold_id=h.id)`

const liveSeatReadColumns = `h.id::text,h.event_id::text,h.product_id::text,h.price_minor,h.currency,
 CASE WHEN h.state='ACTIVE' AND h.expires_at<=clock_timestamp() THEN 'EXPIRED'
      WHEN h.state='ACTIVE' AND (e.state<>'PUBLISHED' OR NOT apgic_product_scope_active(h.product_id) OR p.status<>'PUBLISHED'
       OR apgic_account_restricted(h.buyer_identity_id)) THEN 'CANCELLED'
      ELSE h.state END,h.expires_at,
 CASE WHEN o.id IS NULL OR pa.id IS NULL OR pa.state='CREATED' THEN 'NOT_STARTED'
      WHEN apgic_live_event_capture_proven(o.id) THEN 'CAPTURED'
      WHEN pa.state IN ('SENT','PENDING','AMBIGUOUS') THEN 'AWAITING_CONFIRMATION'
      WHEN pa.state='FAILED_TERMINAL' THEN 'FAILED' ELSE 'UNKNOWN' END,
 COALESCE(CASE WHEN refund.state='SUCCEEDED' AND (` + liveSeatRefundVerifiedSQL + `) THEN 'SUCCEEDED'
      WHEN refund.state='SUCCEEDED' THEN 'UNKNOWN' ELSE refund.state END,'NONE')`

const liveSeatReadJoins = ` FROM live_event_seat_holds h JOIN live_events e ON e.id=h.event_id JOIN products p ON p.id=h.product_id
 LEFT JOIN orders o ON o.live_event_hold_id=h.id
 LEFT JOIN LATERAL(SELECT id,state FROM payment_attempts WHERE order_id=o.id ORDER BY created_at DESC,id DESC LIMIT 1) pa ON true
 LEFT JOIN LATERAL(SELECT * FROM refund_requests WHERE order_id=o.id ORDER BY created_at DESC,id DESC LIMIT 1) refund ON true
`

// Readback works on another device/restart. It never trusts a client hold ID.
func (c *Checker) MyLiveEventSeat(ctx context.Context, actor, eventID string) (*liveevents.SeatHold, error) {
	if c == nil || c.db == nil || !academyMediaUUID(actor) || !academyMediaUUID(eventID) {
		return nil, liveevents.ErrInvalid
	}
	var allowed bool
	if err := c.db.QueryRowContext(ctx, `SELECT NOT apgic_account_restricted($1::uuid) AND NOT EXISTS(SELECT 1 FROM delete_account_requests WHERE identity_id=$1::uuid AND state<>'REQUESTED')`, actor).Scan(&allowed); err != nil {
		return nil, err
	}
	if !allowed {
		return nil, liveevents.ErrForbidden
	}
	var hold liveevents.SeatHold
	err := c.db.QueryRowContext(ctx, `SELECT `+liveSeatReadColumns+liveSeatReadJoins+` WHERE h.event_id=$1::uuid AND h.buyer_identity_id=$2::uuid ORDER BY h.created_at DESC,h.id DESC LIMIT 1`, eventID, actor).
		Scan(&hold.ID, &hold.EventID, &hold.ProductID, &hold.PriceMinor, &hold.Currency, &hold.State, &hold.ExpiresAt, &hold.PaymentStatus, &hold.RefundStatus)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &hold, nil
}
func (c *Checker) CancelLiveEventSeat(ctx context.Context, actor, eventID string) error {
	return c.CancelLiveEventSeatExpected(ctx, actor, eventID, "")
}

// CancelLiveEventSeatExpected is the same canonical cancellation owner, with
// an optional exact reservation fence for stale/multi-device clients. A delayed
// cancel from an older reservation cannot cancel a later one.
func (c *Checker) CancelLiveEventSeatExpected(ctx context.Context, actor, eventID, expected string) error {
	if c == nil || c.db == nil || !academyMediaUUID(actor) || !academyMediaUUID(eventID) || (expected != "" && !academyMediaUUID(expected)) {
		return liveevents.ErrInvalid
	}
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var event string
	if err = tx.QueryRowContext(ctx, `SELECT id::text FROM live_events WHERE id=$1::uuid FOR UPDATE`, eventID).Scan(&event); errors.Is(err, sql.ErrNoRows) {
		if expected != "" {
			return liveevents.ErrNotFound
		}
		return nil
	} else if err != nil {
		return err
	}
	if expected != "" {
		var owns bool
		if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM live_event_seat_holds WHERE id=$3::uuid AND event_id=$1::uuid AND buyer_identity_id=$2::uuid)`, eventID, actor, expected).Scan(&owns); err != nil {
			return err
		}
		if !owns {
			return liveevents.ErrNotFound
		}
	}
	if _, err = tx.ExecContext(ctx, `UPDATE live_event_seat_holds SET state='CANCELLED',updated_at=clock_timestamp() WHERE event_id=$1::uuid AND buyer_identity_id=$2::uuid AND state='ACTIVE' AND expires_at>clock_timestamp() AND (NULLIF($3,'') IS NULL OR id=NULLIF($3,'')::uuid)`, eventID, actor, expected); err != nil {
		return err
	}
	return tx.Commit()
}
