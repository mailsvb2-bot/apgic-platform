package runtimepostgres

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/connector"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/eventspine"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/liveevents"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/persistentid"
)

const liveEventTimeout = 5 * time.Second

// liveEventByID queries public business metadata only. Organizer identity is
// required for draft/private reads, never trusted from caller-supplied fields.
func liveEventByID(ctx context.Context, query interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, id string, actor string) (liveevents.Event, error) {
	var event liveevents.Event
	err := query.QueryRowContext(ctx, `SELECT e.id::text,e.organization_id::text,e.organizer_identity_id::text,
 e.title,e.description,e.format,e.starts_at,e.ends_at,e.capacity,e.state,e.price_minor,e.currency,
 e.recording_available,COALESCE(e.product_id::text,''),
 CASE WHEN e.price_minor>0 AND e.paid_reservations_enabled THEN 'RESERVATION_ONLY' WHEN e.price_minor>0 THEN 'PAYMENT_NOT_CONFIGURED' ELSE 'FREE_REGISTRATION' END,
 e.paid_reservations_enabled,(SELECT count(*) FROM live_event_seat_holds h WHERE h.event_id=e.id AND h.state='ACTIVE' AND h.expires_at>clock_timestamp()),
 (SELECT count(*) FROM live_event_registrations r WHERE r.event_id=e.id AND r.state='REGISTERED')
 FROM live_events e WHERE e.id=$1::uuid AND
 (e.state IN ('PUBLISHED','LIVE','COMPLETED') OR EXISTS
 (SELECT 1 FROM organization_ownerships o
 JOIN organization_memberships m ON m.organization_id=o.organization_id AND m.identity_id=o.identity_id AND m.status='ACTIVE'
 JOIN organizations g ON g.id=o.organization_id AND g.status='ACTIVE'
 WHERE o.organization_id=e.organization_id AND o.identity_id=NULLIF($2,'')::uuid AND o.status='ACTIVE'
 AND NOT apgic_account_restricted(o.identity_id)) OR
 (e.state='CANCELLED' AND (EXISTS(SELECT 1 FROM live_event_seat_holds h WHERE h.event_id=e.id AND h.buyer_identity_id=NULLIF($2,'')::uuid)
  OR EXISTS(SELECT 1 FROM live_event_registrations r WHERE r.event_id=e.id AND r.identity_id=NULLIF($2,'')::uuid))
  AND NOT apgic_account_restricted(NULLIF($2,'')::uuid)
  AND NOT EXISTS(SELECT 1 FROM delete_account_requests d WHERE d.identity_id=NULLIF($2,'')::uuid AND d.state<>'REQUESTED')))`, id, actor).Scan(
		&event.ID, &event.OrganizationID, &event.OrganizerIdentityID, &event.Title, &event.Description,
		&event.Format, &event.StartsAt, &event.EndsAt, &event.Capacity, &event.State,
		&event.PriceMinor, &event.Currency, &event.RecordingAvailable, &event.ProductID, &event.CommercialStatus, &event.PaidReservationsEnabled, &event.Reserved, &event.Registered)
	if errors.Is(err, sql.ErrNoRows) {
		return liveevents.Event{}, liveevents.ErrNotFound
	}
	if err != nil {
		return liveevents.Event{}, fmt.Errorf("live event read: %w", err)
	}
	// Public event metadata is never an authorization to reveal identity IDs.
	// Owners authorize mutations through the organization boundary, not through
	// a personal organizer identifier in a read response.
	event.OrganizerIdentityID = ""
	event.ReservationReleaseAvailable = livePaidReservationsEnabled()
	if event.PriceMinor > 0 && !livePaidReservationsEnabled() {
		event.CommercialStatus = "PAYMENT_NOT_CONFIGURED"
		event.PaidReservationsEnabled = false
	}
	// Only the active organization owner sees financial refund counters and
	// current cancellation availability. Public event/cancelled buyer reads
	// never acquire sales/refund aggregate access.
	if actor != "" && event.PriceMinor > 0 {
		var owns bool
		err = query.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM organization_ownerships o
		 JOIN organization_memberships m ON m.organization_id=o.organization_id AND m.identity_id=o.identity_id AND m.status='ACTIVE'
		 JOIN organizations org ON org.id=o.organization_id AND org.status='ACTIVE'
		 WHERE o.organization_id=$1::uuid AND o.identity_id=$2::uuid AND o.status='ACTIVE'
		 AND NOT apgic_account_restricted(o.identity_id)
		 AND NOT EXISTS(SELECT 1 FROM delete_account_requests d WHERE d.identity_id=o.identity_id AND d.state<>'REQUESTED'))`, event.OrganizationID, actor).Scan(&owns)
		if err != nil {
			return liveevents.Event{}, err
		}
		if owns {
			err = query.QueryRowContext(ctx, `SELECT CASE WHEN $2='PUBLISHED' AND $3>0 THEN apgic_live_event_paid_cancel_eligible($1::uuid) ELSE false END,
			 count(*) FILTER(WHERE r.state='REQUESTED'),
			 count(*) FILTER(WHERE r.state IN ('SENT','PENDING','AMBIGUOUS','FAILED_TERMINAL')),
			 count(*) FILTER(WHERE r.state='SUCCEEDED' AND EXISTS(SELECT 1 FROM refund_effects f WHERE f.refund_request_id=r.id))
			 FROM refund_requests r JOIN orders o ON o.id=r.order_id
			 JOIN live_event_seat_holds h ON h.id=o.live_event_hold_id
			 WHERE h.event_id=$1::uuid AND r.policy_version='live-event-organizer-cancellation-v1' AND r.reason_code='ORGANIZER_CANCELLED_BEFORE_SERVICE'`, id, event.State, event.Registered).Scan(
				&event.PaidCancelAvailable, &event.OrganizerRefundRequested, &event.OrganizerRefundUnconfirmed, &event.OrganizerRefundConfirmed)
			if err != nil {
				return liveevents.Event{}, err
			}
		}
	}
	return event, nil
}
func (c *Checker) LiveEvent(ctx context.Context, eventID, actor string) (liveevents.Event, error) {
	if c == nil || c.db == nil {
		return liveevents.Event{}, liveevents.ErrUnavailable
	}
	return liveEventByID(ctx, c.db, eventID, actor)
}

const publicLiveEventEligibility = `state IN ('PUBLISHED','LIVE') AND ends_at>now()
 AND EXISTS(SELECT 1 FROM organizations o WHERE o.id=live_events.organization_id AND o.status='ACTIVE')`

func (c *Checker) ListLiveEvents(ctx context.Context) ([]liveevents.Event, error) {
	page, err := c.ListLiveEventsPage(ctx, "", 100)
	return page.Events, err
}

// Resolve the anchor and page in one consistent public snapshot. A cancelled
// or expired anchor cannot silently skip events; clients restart explicitly.
func (c *Checker) ListLiveEventsPage(ctx context.Context, after string, limit int) (liveevents.CatalogPage, error) {
	page := liveevents.CatalogPage{Events: []liveevents.Event{}}
	if c == nil || c.db == nil {
		return page, liveevents.ErrUnavailable
	}
	if limit < 1 || limit > 100 || (after != "" && !liveevents.ValidCatalogCursor(after)) {
		return page, liveevents.ErrInvalid
	}
	tx, err := c.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return page, err
	}
	defer tx.Rollback()
	var rows *sql.Rows
	if after == "" {
		rows, err = tx.QueryContext(ctx, `SELECT id::text FROM live_events WHERE `+publicLiveEventEligibility+
			` ORDER BY starts_at,id LIMIT $1`, limit+1)
	} else {
		var start time.Time
		err = tx.QueryRowContext(ctx, `SELECT starts_at FROM live_events WHERE id=$1::uuid AND `+publicLiveEventEligibility, after).Scan(&start)
		if errors.Is(err, sql.ErrNoRows) {
			return page, liveevents.ErrConflict
		}
		if err != nil {
			return page, err
		}
		rows, err = tx.QueryContext(ctx, `SELECT id::text FROM live_events WHERE `+publicLiveEventEligibility+
			` AND (starts_at,id)>($1,$2::uuid) ORDER BY starts_at,id LIMIT $3`, start, after, limit+1)
	}
	if err != nil {
		return page, fmt.Errorf("list events: %w", err)
	}
	defer rows.Close()
	ids := make([]string, 0, limit+1)
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			return page, err
		}
		ids = append(ids, id)
	}
	if err = rows.Err(); err != nil {
		return page, err
	}
	if err = rows.Close(); err != nil {
		return page, err
	}
	if len(ids) > limit {
		ids = ids[:limit]
		page.NextCursor = ids[limit-1]
	}
	for _, id := range ids {
		event, err := liveEventByID(ctx, tx, id, "")
		if err != nil {
			return page, err
		}
		page.Events = append(page.Events, event)
	}
	if err = tx.Commit(); err != nil {
		return page, err
	}
	return page, nil
}
func (c *Checker) CreateLiveEvent(ctx context.Context, actor, org, idem string, in liveevents.DraftInput, now time.Time) (liveevents.Event, error) {
	if c == nil || c.db == nil {
		return liveevents.Event{}, liveevents.ErrUnavailable
	}
	in, err := liveevents.NormalizeDraft(in, now)
	if err != nil {
		return liveevents.Event{}, err
	}
	if len(idem) < 16 || len(idem) > 160 {
		return liveevents.Event{}, liveevents.ErrInvalid
	}
	encoded, _ := json.Marshal(struct {
		Org   string
		Draft liveevents.DraftInput
	}{org, in})
	sum := sha256.Sum256(encoded)
	fingerprint := hex.EncodeToString(sum[:])
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return liveevents.Event{}, err
	}
	defer tx.Rollback()
	// Serialize equal idempotency keys even on simultaneous API processes.
	if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, actor+":"+idem); err != nil {
		return liveevents.Event{}, err
	}
	var existingID, existingFingerprint string
	err = tx.QueryRowContext(ctx, `SELECT event_id::text,fingerprint FROM live_event_mutations
 WHERE actor_id=$1::uuid AND idempotency_key=$2`, actor, idem).Scan(&existingID, &existingFingerprint)
	if err == nil {
		if fingerprint != existingFingerprint {
			return liveevents.Event{}, liveevents.ErrConflict
		}
		if err = tx.Commit(); err != nil {
			return liveevents.Event{}, err
		}
		return c.LiveEvent(ctx, existingID, actor)
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return liveevents.Event{}, err
	}
	allowed, err := activeOrganizationOwner(ctx, tx, actor, org)
	if err != nil {
		return liveevents.Event{}, err
	}
	if !allowed {
		return liveevents.Event{}, liveevents.ErrForbidden
	}
	if in.PriceMinor > 0 {
		// Product ownership and the price snapshot are admitted by existing
		// organization/Commerce owners. A product cannot be reused across
		// concurrently active paid drafts, nor alias a course/consultation.
		var product string
		err = tx.QueryRowContext(ctx, `SELECT p.id::text FROM products p WHERE p.id=$1::uuid
 AND p.owner_type='ORGANIZATION' AND p.owner_id=$2::uuid AND p.status='PUBLISHED'
 AND apgic_lock_product_scope(p.id) AND NOT apgic_account_restricted($3::uuid)
 AND NOT EXISTS(SELECT 1 FROM academy_courses c WHERE c.product_id=p.id)
 AND NOT EXISTS(SELECT 1 FROM specialist_bookable_offers o WHERE o.product_id=p.id)
 FOR UPDATE OF p`, in.ProductID, org, actor).Scan(&product)
		if errors.Is(err, sql.ErrNoRows) {
			return liveevents.Event{}, liveevents.ErrForbidden
		}
		if err != nil {
			return liveevents.Event{}, err
		}
		var exists bool
		if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM live_events WHERE product_id=$1::uuid AND state<>'CANCELLED')`, product).Scan(&exists); err != nil {
			return liveevents.Event{}, err
		}
		if exists {
			return liveevents.Event{}, liveevents.ErrConflict
		}
	}
	id, err := persistentid.New()
	if err != nil {
		return liveevents.Event{}, err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO live_events(id,organization_id,organizer_identity_id,title,description,
 format,starts_at,ends_at,capacity,state,price_minor,currency,product_id)
 VALUES($1::uuid,$2::uuid,$3::uuid,$4,$5,$6,$7,$8,$9,'DRAFT',$10,'RUB',NULLIF($11,'')::uuid)`,
		id, org, actor, in.Title, in.Description, in.Format, in.StartsAt, in.EndsAt, in.Capacity, in.PriceMinor, in.ProductID)
	if err != nil {
		return liveevents.Event{}, fmt.Errorf("insert live event: %w", err)
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO live_event_mutations(actor_id,idempotency_key,action,event_id,fingerprint)
 VALUES($1::uuid,$2,'CREATE',$3::uuid,$4)`, actor, idem, id, fingerprint); err != nil {
		return liveevents.Event{}, err
	}
	if err = appendLiveEventOutbox(ctx, tx, id, org, actor, "live_event.created", now); err != nil {
		return liveevents.Event{}, err
	}
	if err = tx.Commit(); err != nil {
		return liveevents.Event{}, err
	}
	return c.LiveEvent(ctx, id, actor)
}
func appendLiveEventOutbox(ctx context.Context, tx *sql.Tx, id, org, actor, kind string, at time.Time) error {
	evID, err := persistentid.New()
	if err != nil {
		return err
	}
	payload, _ := json.Marshal(map[string]string{"live_event_id": id, "organization_id": org, "state_event": kind})
	return ensureOutboxEventTx(ctx, tx, eventspine.EventEnvelope{
		EventID: evID, IdempotencyKey: kind + ":" + id + ":" + evID, EventType: kind, SchemaVersion: "1",
		AggregateRef: "live_event/" + id, AggregateVersion: 1, OccurredAt: at.UTC(),
		Producer: "apgic-live-events", TenantScope: "organization/" + org, CorrelationID: evID,
		CausationID: actor, PayloadJSON: payload,
	})
}
func (c *Checker) ChangeLiveEvent(ctx context.Context, actor, eventID string, target liveevents.State, now time.Time) (liveevents.Event, error) {
	if c == nil || c.db == nil {
		return liveevents.Event{}, liveevents.ErrUnavailable
	}
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return liveevents.Event{}, err
	}
	defer tx.Rollback()
	var old liveevents.State
	var price int64
	var paidEnabled bool
	var org string
	var start, end time.Time
	var provider sql.NullString
	var proof sql.NullTime
	var eligible bool
	err = tx.QueryRowContext(ctx, `SELECT e.state,e.organization_id::text,e.starts_at,e.ends_at,
 e.provider_instance_id::text,e.provider_proof_checked_at,e.price_minor,e.paid_reservations_enabled,
 EXISTS(SELECT 1 FROM organization_ownerships o WHERE o.organization_id=e.organization_id
 AND o.identity_id=$2::uuid AND o.status='ACTIVE')
 FROM live_events e WHERE e.id=$1::uuid FOR UPDATE OF e`, eventID, actor).
		Scan(&old, &org, &start, &end, &provider, &proof, &price, &paidEnabled, &eligible)
	if errors.Is(err, sql.ErrNoRows) {
		return liveevents.Event{}, liveevents.ErrNotFound
	}
	if err != nil {
		return liveevents.Event{}, err
	}
	if !eligible {
		return liveevents.Event{}, liveevents.ErrForbidden
	}
	if price > 0 && target == liveevents.Cancelled {
		allowed, e := activeOrganizationOwner(ctx, tx, actor, org)
		if e != nil {
			return liveevents.Event{}, e
		}
		if !allowed {
			return liveevents.Event{}, liveevents.ErrForbidden
		}
		var member bool
		if e = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM organization_memberships WHERE organization_id=$1::uuid AND identity_id=$2::uuid AND status='ACTIVE' FOR SHARE)`, org, actor).Scan(&member); e != nil {
			return liveevents.Event{}, e
		}
		if !member {
			return liveevents.Event{}, liveevents.ErrForbidden
		}
		if old == liveevents.Cancelled {
			if e = tx.Commit(); e != nil {
				return liveevents.Event{}, e
			}
			return c.LiveEvent(ctx, eventID, actor)
		}
		var captured bool
		if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM live_event_registrations r WHERE r.event_id=$1::uuid AND r.state='REGISTERED')`, eventID).Scan(&captured); err != nil {
			return liveevents.Event{}, err
		}
		if captured {
			var preAdmission bool
			if err = tx.QueryRowContext(ctx, `SELECT apgic_live_event_paid_cancel_eligible($1::uuid),clock_timestamp()`, eventID).Scan(&preAdmission, &now); err != nil {
				return liveevents.Event{}, err
			}
			if !preAdmission || !now.Before(start.Add(-15*time.Minute)) {
				return liveevents.Event{}, liveevents.ErrPaymentRequired
			}
			key := "paid-pre-admission-cancel:" + eventID
			sum := sha256.Sum256([]byte(key + ":" + actor))
			if _, err = tx.ExecContext(ctx, `INSERT INTO live_event_mutations(actor_id,idempotency_key,action,event_id,fingerprint,created_at)
			 VALUES($1::uuid,$2,'CANCEL',$3::uuid,$4,$5)`, actor, key, eventID, hex.EncodeToString(sum[:]), now); err != nil {
				return liveevents.Event{}, err
			}
		}
	}
	if price > 0 && target != liveevents.Cancelled && (target != liveevents.Published || !paidEnabled || !livePaidReservationsEnabled()) {
		return liveevents.Event{}, liveevents.ErrPaymentRequired
	}
	if target == liveevents.Published {
		allowed, err := activeOrganizationOwner(ctx, tx, actor, org)
		if err != nil {
			return liveevents.Event{}, err
		}
		if !allowed {
			return liveevents.Event{}, liveevents.ErrForbidden
		}
	}
	if !liveevents.CanTransition(old, target) {
		return liveevents.Event{}, liveevents.ErrConflict
	}
	if target == liveevents.Published || target == liveevents.Live {
		if !provider.Valid || !proof.Valid || now.Sub(proof.Time) > 5*time.Minute || proof.Time.After(now.Add(time.Minute)) {
			return liveevents.Event{}, liveevents.ErrUnavailable
		}
		var healthy bool
		if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM connector_instances
 WHERE id=$1::uuid AND capability_class='COMMUNICATION_PROVIDER' AND status='ACTIVE')`, provider.String).Scan(&healthy); err != nil {
			return liveevents.Event{}, err
		}
		if !healthy {
			return liveevents.Event{}, liveevents.ErrUnavailable
		}
	}
	if target == liveevents.Published && !start.After(now) {
		return liveevents.Event{}, liveevents.ErrConflict
	}
	if target == liveevents.Live && (now.Before(start.Add(-15*time.Minute)) || now.After(end)) {
		return liveevents.Event{}, liveevents.ErrConflict
	}
	if target == liveevents.Completed && now.Before(start) {
		return liveevents.Event{}, liveevents.ErrConflict
	}
	if _, err = tx.ExecContext(ctx, `UPDATE live_events SET state=$2,updated_at=$3 WHERE id=$1::uuid`, eventID, target, now); err != nil {
		return liveevents.Event{}, err
	}
	if err = appendLiveEventOutbox(ctx, tx, eventID, org, actor, "live_event."+strings.ToLower(string(target)), now); err != nil {
		return liveevents.Event{}, err
	}
	if err = tx.Commit(); err != nil {
		return liveevents.Event{}, err
	}
	return c.LiveEvent(ctx, eventID, actor)
}
func (c *Checker) RegisterLiveEvent(ctx context.Context, actor, eventID string, now time.Time) (liveevents.Registration, error) {
	return c.RegisterLiveEventExpected(ctx, actor, eventID, now, "", time.Time{})
}

// The event row serializes all registration incarnations. New clients bind
// the displayed absence or cancelled episode; legacy clients omit the guard.
func (c *Checker) RegisterLiveEventExpected(ctx context.Context, actor, eventID string, now time.Time, expectedID string, expectedAt time.Time) (liveevents.Registration, error) {
	if c == nil || c.db == nil {
		return liveevents.Registration{}, liveevents.ErrUnavailable
	}
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return liveevents.Registration{}, err
	}
	defer tx.Rollback()
	// PostgreSQL stores microsecond precision. All episode receipts and
	// notifications must refer to the exact persisted instant.
	now = now.UTC().Truncate(time.Microsecond)
	var state liveevents.State
	var start time.Time
	var capacity int
	var price int64
	var org string
	err = tx.QueryRowContext(ctx, `SELECT state,starts_at,capacity,organization_id::text,price_minor
 FROM live_events WHERE id=$1::uuid FOR UPDATE`, eventID).Scan(&state, &start, &capacity, &org, &price)
	if errors.Is(err, sql.ErrNoRows) {
		return liveevents.Registration{}, liveevents.ErrNotFound
	}
	if err != nil {
		return liveevents.Registration{}, err
	}
	if expectedID != "" {
		var allowed bool
		if err = tx.QueryRowContext(ctx, `SELECT NOT apgic_account_restricted($1::uuid) AND NOT EXISTS(SELECT 1 FROM delete_account_requests WHERE identity_id=$1::uuid AND state<>'REQUESTED')`, actor).Scan(&allowed); err != nil {
			return liveevents.Registration{}, err
		}
		if !allowed {
			return liveevents.Registration{}, liveevents.ErrForbidden
		}
	}
	if price > 0 {
		if state == liveevents.Published {
			return liveevents.Registration{}, liveevents.ErrPaymentRequired
		}
		return liveevents.Registration{}, liveevents.ErrNotFound
	}
	if !liveevents.CanRegister(state, now, start) {
		return liveevents.Registration{}, liveevents.ErrConflict
	}
	var out liveevents.Registration
	err = tx.QueryRowContext(ctx, `SELECT id::text,event_id::text,identity_id::text,state,registered_at
 FROM live_event_registrations WHERE event_id=$1::uuid AND identity_id=$2::uuid`, eventID, actor).
		Scan(&out.ID, &out.EventID, &out.IdentityID, &out.State, &out.RegisteredAt)
	if err == nil {
		if expectedID != "" && (expectedID != out.ID || !expectedAt.Equal(out.RegisteredAt) || out.State != "CANCELLED" || !now.After(out.RegisteredAt)) {
			return liveevents.Registration{}, liveevents.ErrConflict
		}
		if out.State == "REGISTERED" {
			if err = tx.Commit(); err != nil {
				return liveevents.Registration{}, err
			}
			return out, nil
		}
		if err = requireLiveRegistrationScope(ctx, tx, org); err != nil {
			return liveevents.Registration{}, err
		}
		if out.State != "CANCELLED" {
			return liveevents.Registration{}, liveevents.ErrConflict
		}
		var occupied int
		if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM live_event_registrations
WHERE event_id=$1::uuid AND state='REGISTERED'`, eventID).Scan(&occupied); err != nil {
			return liveevents.Registration{}, err
		}
		if occupied >= capacity {
			return liveevents.Registration{}, liveevents.ErrFull
		}
		if _, err = tx.ExecContext(ctx, `UPDATE live_event_registrations
SET state='REGISTERED',registered_at=$2,cancelled_at=NULL WHERE id=$1::uuid`, out.ID, now); err != nil {
			return liveevents.Registration{}, err
		}
		if err = appendLiveEventOutbox(ctx, tx, eventID, org, actor, "live_event.registered", now); err != nil {
			return liveevents.Registration{}, err
		}
		if err = tx.Commit(); err != nil {
			return liveevents.Registration{}, err
		}
		out.State = "REGISTERED"
		out.RegisteredAt = now
		return out, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return liveevents.Registration{}, err
	}
	if expectedID != "" && expectedID != "ABSENT" {
		return liveevents.Registration{}, liveevents.ErrConflict
	}
	if err = requireLiveRegistrationScope(ctx, tx, org); err != nil {
		return liveevents.Registration{}, err
	}
	var count int
	if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM live_event_registrations WHERE event_id=$1::uuid AND state='REGISTERED'`, eventID).Scan(&count); err != nil {
		return liveevents.Registration{}, err
	}
	if count >= capacity {
		return liveevents.Registration{}, liveevents.ErrFull
	}
	id, err := persistentid.New()
	if err != nil {
		return liveevents.Registration{}, err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO identities(id) VALUES($1::uuid) ON CONFLICT(id) DO NOTHING`, actor); err != nil {
		return liveevents.Registration{}, err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO live_event_registrations(id,event_id,identity_id,registered_at)
 VALUES($1::uuid,$2::uuid,$3::uuid,$4)`, id, eventID, actor, now); err != nil {
		return liveevents.Registration{}, err
	}
	if err = appendLiveEventOutbox(ctx, tx, eventID, org, actor, "live_event.registered", now); err != nil {
		return liveevents.Registration{}, err
	}
	if err = tx.Commit(); err != nil {
		return liveevents.Registration{}, err
	}
	return liveevents.Registration{ID: id, EventID: eventID, IdentityID: actor, State: "REGISTERED", RegisteredAt: now}, nil
}
func (c *Checker) MyLiveRegistration(ctx context.Context, actor, eventID string) (*liveevents.Registration, error) {
	if c == nil || c.db == nil {
		return nil, liveevents.ErrUnavailable
	}
	var out liveevents.Registration
	var notices []byte
	err := c.db.QueryRowContext(ctx, `SELECT r.id::text,r.event_id::text,r.identity_id::text,r.state,r.registered_at,e.state,
 (e.price_minor>0 AND apgic_live_registration_has_access(r.id)),apgic_live_event_notices(e.id,r.identity_id,o.live_event_hold_id),`+participantAttendance("r")+`
 FROM live_event_registrations r JOIN live_events e ON e.id=r.event_id LEFT JOIN orders o ON o.id=r.payment_order_id
 WHERE r.event_id=$1::uuid AND r.identity_id=$2::uuid
 AND (e.state IN ('PUBLISHED','LIVE','COMPLETED','CANCELLED') OR e.organizer_identity_id=$2::uuid)
 AND NOT apgic_account_restricted(r.identity_id) AND NOT EXISTS(SELECT 1 FROM delete_account_requests d WHERE d.identity_id=r.identity_id AND d.state<>'REQUESTED')`, eventID, actor).
		Scan(&out.ID, &out.EventID, &out.IdentityID, &out.State, &out.RegisteredAt, &out.EventState, &out.PaymentVerified, &notices, &out.Attendance)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if err = json.Unmarshal(notices, &out.Notices); err != nil {
		return nil, err
	}
	return &out, nil
}
func (c *Checker) CancelLiveRegistration(ctx context.Context, actor, eventID string, now time.Time) (liveevents.Registration, error) {
	return c.CancelLiveRegistrationExpected(ctx, actor, eventID, now, "", time.Time{})
}

func (c *Checker) CancelLiveRegistrationExpected(ctx context.Context, actor, eventID string, now time.Time, expectedID string, expectedAt time.Time) (liveevents.Registration, error) {
	if c == nil || c.db == nil {
		return liveevents.Registration{}, liveevents.ErrUnavailable
	}
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return liveevents.Registration{}, err
	}
	defer tx.Rollback()
	var eventLock string
	if err = tx.QueryRowContext(ctx, `SELECT id::text FROM live_events WHERE id=$1::uuid FOR UPDATE`, eventID).Scan(&eventLock); errors.Is(err, sql.ErrNoRows) {
		return liveevents.Registration{}, liveevents.ErrNotFound
	} else if err != nil {
		return liveevents.Registration{}, err
	}
	if expectedID != "" {
		var allowed bool
		if err = tx.QueryRowContext(ctx, `SELECT NOT apgic_account_restricted($1::uuid) AND NOT EXISTS(SELECT 1 FROM delete_account_requests WHERE identity_id=$1::uuid AND state<>'REQUESTED')`, actor).Scan(&allowed); err != nil {
			return liveevents.Registration{}, err
		}
		if !allowed {
			return liveevents.Registration{}, liveevents.ErrForbidden
		}
	}
	var out liveevents.Registration
	var org string
	var price int64
	err = tx.QueryRowContext(ctx, `SELECT r.id::text,r.event_id::text,r.identity_id::text,r.state,r.registered_at,e.organization_id::text,e.price_minor
 FROM live_event_registrations r JOIN live_events e ON e.id=r.event_id
 WHERE r.event_id=$1::uuid AND r.identity_id=$2::uuid AND e.starts_at>$3
 FOR UPDATE OF r`, eventID, actor, now).Scan(&out.ID, &out.EventID, &out.IdentityID, &out.State, &out.RegisteredAt, &org, &price)
	if errors.Is(err, sql.ErrNoRows) {
		return liveevents.Registration{}, liveevents.ErrNotFound
	}
	if err != nil {
		return liveevents.Registration{}, err
	}
	if expectedID != "" && (expectedID != out.ID || !expectedAt.Equal(out.RegisteredAt) || out.State != "REGISTERED") {
		return liveevents.Registration{}, liveevents.ErrConflict
	}
	if out.State == "CANCELLED" {
		if err = tx.Commit(); err != nil {
			return out, err
		}
		return out, nil
	}
	if price > 0 {
		return liveevents.Registration{}, liveevents.ErrPaymentRequired
	}
	if _, err = tx.ExecContext(ctx, `UPDATE live_event_registrations SET state='CANCELLED',cancelled_at=$2
 WHERE id=$1::uuid`, out.ID, now); err != nil {
		return liveevents.Registration{}, err
	}
	if err = appendLiveEventOutbox(ctx, tx, eventID, org, actor, "live_event.unregistered", now); err != nil {
		return liveevents.Registration{}, err
	}
	if err = tx.Commit(); err != nil {
		return liveevents.Registration{}, err
	}
	out.State = "CANCELLED"
	return out, nil
}
func (c *Checker) LiveEventAccess(ctx context.Context, actor, eventID string, now time.Time) (liveevents.Access, error) {
	if c == nil || c.db == nil {
		return liveevents.Access{}, liveevents.ErrUnavailable
	}
	var state liveevents.State
	var start, end time.Time
	var reg bool
	var price int64
	var proof sql.NullTime
	var ready bool
	err := c.db.QueryRowContext(ctx, `SELECT e.state,e.starts_at,e.ends_at,e.price_minor,
 EXISTS(SELECT 1 FROM live_event_registrations r WHERE r.event_id=e.id AND r.identity_id=$2::uuid AND apgic_live_registration_has_access(r.id) AND NOT EXISTS(SELECT 1 FROM delete_account_requests d WHERE d.identity_id=r.identity_id AND d.state<>'REQUESTED') AND NOT EXISTS(SELECT 1 FROM live_event_bans b WHERE b.event_id=e.id AND b.identity_id=r.identity_id)),
 e.provider_proof_checked_at,
 EXISTS(SELECT 1 FROM connector_instances p WHERE p.id=e.provider_instance_id
 AND p.capability_class='COMMUNICATION_PROVIDER' AND p.status='ACTIVE')
 FROM live_events e JOIN organizations org ON org.id=e.organization_id AND org.status='ACTIVE' WHERE e.id=$1::uuid AND e.state IN ('PUBLISHED','LIVE','COMPLETED')`, eventID, actor).
		Scan(&state, &start, &end, &price, &reg, &proof, &ready)
	if errors.Is(err, sql.ErrNoRows) {
		return liveevents.Access{}, liveevents.ErrNotFound
	}
	if err != nil {
		return liveevents.Access{}, err
	}
	if price > 0 {
		return liveevents.Access{ReasonCode: "LIVE_PAID_SERVICE_NOT_CONFIGURED"}, nil
	}
	ready = ready && proof.Valid && now.Sub(proof.Time) <= 5*time.Minute && !proof.Time.After(now.Add(time.Minute))
	return liveevents.CanJoin(state, reg, now, start, end, ready), nil
}

// Signed provider callback records capability and attendance evidence; browser
// requests cannot self-attest JOINED or SFU readiness.
type LiveProviderFact struct {
	EventID         string `json:"event_id"`
	FactType        string `json:"fact_type"`
	RegistrationID  string `json:"registration_id,omitempty"`
	ProviderEventID string `json:"provider_event_id,omitempty"`
	SFUReady        bool   `json:"sfu_ready,omitempty"`
}

func (c *Checker) ApplyLiveProviderWebhook(ctx context.Context, envelope connector.WebhookEnvelope, keys connector.WebhookPublicKeyResolver) (connector.DeliveryDecision, error) {
	var fact LiveProviderFact
	if err := json.Unmarshal(envelope.Payload, &fact); err != nil {
		return "", liveevents.ErrInvalid
	}
	if fact.EventID == "" || envelope.StreamID != "live_event/"+fact.EventID {
		return "", liveevents.ErrInvalid
	}
	if fact.FactType != "CAPABILITIES" && fact.FactType != "JOINED" && fact.FactType != "LEFT" {
		return "", liveevents.ErrInvalid
	}
	if fact.FactType != "CAPABILITIES" && (fact.RegistrationID == "" || fact.ProviderEventID == "") {
		return "", liveevents.ErrInvalid
	}
	return c.ProcessConnectorWebhook(ctx, envelope, keys, func(ctx context.Context, tx *sql.Tx, _ json.RawMessage) error {
		var state liveevents.State
		var provider sql.NullString
		if err := tx.QueryRowContext(ctx, `SELECT state,provider_instance_id::text FROM live_events WHERE id=$1::uuid FOR UPDATE`, fact.EventID).Scan(&state, &provider); err != nil {
			return err
		}
		var communication bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM connector_instances
 WHERE id=$1::uuid AND capability_class='COMMUNICATION_PROVIDER' AND status='ACTIVE')`,
			envelope.ConnectorInstanceID).Scan(&communication); err != nil {
			return err
		}
		if !communication {
			return liveevents.ErrUnavailable
		}
		if fact.FactType == "CAPABILITIES" {
			if state != liveevents.Draft && state != liveevents.Published {
				return liveevents.ErrConflict
			}
			if provider.Valid && provider.String != envelope.ConnectorInstanceID {
				return liveevents.ErrForbidden
			}
			if !fact.SFUReady {
				return liveevents.ErrUnavailable
			}
			_, err := tx.ExecContext(ctx, `UPDATE live_events SET provider_instance_id=$2::uuid,
 provider_proof_checked_at=$3,updated_at=$3 WHERE id=$1::uuid`, fact.EventID, envelope.ConnectorInstanceID, envelope.OccurredAt.UTC())
			return err
		}
		if !provider.Valid || provider.String != envelope.ConnectorInstanceID {
			return liveevents.ErrForbidden
		}
		if state != liveevents.Live && state != liveevents.Published {
			return liveevents.ErrConflict
		}
		id, err := persistentid.New()
		if err != nil {
			return err
		}
		result, err := tx.ExecContext(ctx, `INSERT INTO live_event_attendance_facts(id,event_id,registration_id,
 connector_instance_id,provider_event_id,fact_type,occurred_at)
 SELECT $1::uuid,e.id,r.id,$4::uuid,$5,$6,$7
 FROM live_events e JOIN live_event_registrations r ON r.event_id=e.id
 WHERE e.id=$2::uuid AND r.id=$3::uuid AND r.state='REGISTERED'`,
			id, fact.EventID, fact.RegistrationID, envelope.ConnectorInstanceID, fact.ProviderEventID, fact.FactType, envelope.OccurredAt.UTC())
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if n != 1 {
			return liveevents.ErrForbidden
		}
		return nil
	})
}

// New seats serialize with archival; existing registrations retain their rights.
func requireLiveRegistrationScope(ctx context.Context, tx *sql.Tx, org string) error {
	var status string
	if err := tx.QueryRowContext(ctx, "SELECT status FROM organizations WHERE id=$1::uuid FOR SHARE", org).Scan(&status); err != nil {
		return err
	}
	if status != "ACTIVE" {
		return liveevents.ErrConflict
	}
	return nil
}
