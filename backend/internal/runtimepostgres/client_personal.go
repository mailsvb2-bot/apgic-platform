package runtimepostgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/clientpersonal"
)

const clientPersonalTimeout = 5 * time.Second

const clientPersonalBookingColumns = `SELECT b.id::text,b.state,b.starts_at,b.ends_at,
        COALESCE(sp.display_name,'Специалист'),COALESCE(sp.profession_code,''),
        cs.state,o.id::text,ci.progress_code,ci.match_satisfaction,
        CASE WHEN bs.tenant_scope='specialist/live' AND o.id IS NOT NULL THEN o.amount_minor END,
        o.currency,o.captured_at,COALESCE(pa.state,'NOT_STARTED'),
        COALESCE((` + liveConsultationCapturedSQL + `),false),
        COALESCE(refund.state,'NOT_REQUESTED'),
        CASE WHEN (` + liveConsultationRefundVerifiedSQL + `) THEN refund.amount_minor END,
        EXISTS(SELECT 1 FROM notification_intents n WHERE n.refund_request_id=refund.id
         AND n.booking_id=b.id AND n.recipient_identity_id=b.client_identity_id AND n.purpose='BOOKING_REFUND_CONFIRMED'
         AND n.channel_preferences='{"PUSH":false,"EMAIL":false,"SMS":false}'::jsonb)
        FROM bookings b
        JOIN booking_slots bs ON bs.id=b.slot_id
        LEFT JOIN specialist_profiles sp ON sp.identity_id=bs.specialist_identity_id
        LEFT JOIN consultation_sessions cs ON cs.booking_id=b.id AND cs.client_identity_id=b.client_identity_id
        LEFT JOIN orders o ON o.booking_id=b.id
        LEFT JOIN LATERAL (SELECT * FROM payment_attempts WHERE order_id=o.id ORDER BY created_at DESC,id DESC LIMIT 1) pa ON true
        LEFT JOIN LATERAL (SELECT * FROM refund_requests WHERE order_id=o.id ORDER BY created_at DESC,id DESC LIMIT 1) refund ON true
        LEFT JOIN client_personal_check_ins ci ON ci.booking_id=b.id AND ci.client_identity_id=b.client_identity_id
        WHERE b.client_identity_id=$1::uuid AND NOT apgic_account_restricted(b.client_identity_id)`

// ReadClientPersonal reads canonical booking/consultation/order/intent truth.
// Neither a browser nor a device cache may manufacture history or completion.
func (c *Checker) ReadClientPersonal(ctx context.Context, identityID string, limit int, cursor *clientpersonal.HistoryCursor, now time.Time) (clientpersonal.View, error) {
	var view clientpersonal.View
	if c == nil || c.db == nil {
		return view, errors.New("postgres unavailable")
	}
	if limit < 1 || limit > clientpersonal.MaxHistoryLimit {
		return view, clientpersonal.ErrInvalidCursor
	}
	ctx, cancel := context.WithTimeout(ctx, clientPersonalTimeout)
	defer cancel()
	tx, err := c.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return view, fmt.Errorf("begin client personal snapshot: %w", err)
	}
	defer tx.Rollback()
	var exists bool
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM identities WHERE id=$1::uuid AND NOT apgic_account_restricted(id) AND NOT EXISTS(SELECT 1 FROM delete_account_requests d WHERE d.identity_id=identities.id AND d.state<>'REQUESTED'))`, identityID).Scan(&exists); err != nil {
		return view, fmt.Errorf("identity lookup: %w", err)
	}
	if !exists {
		return view, clientpersonal.ErrIdentityNotFound
	}
	view = clientpersonal.View{IdentityID: identityID, AsOf: now.UTC(), Preferences: clientpersonal.DefaultPreferences(), Upcoming: []clientpersonal.Booking{}, History: []clientpersonal.Booking{}, Requests: []clientpersonal.Request{}}
	var updated sql.NullTime
	err = tx.QueryRowContext(ctx, `SELECT display_name,locale,time_zone,updated_at FROM client_personal_preferences WHERE identity_id=$1::uuid`, identityID).
		Scan(&view.Preferences.DisplayName, &view.Preferences.Locale, &view.Preferences.TimeZone, &updated)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return view, fmt.Errorf("read personal preferences: %w", err)
	}
	if updated.Valid {
		view.Preferences.UpdatedAt = &updated.Time
	}

	upcoming, err := tx.QueryContext(ctx, clientPersonalBookingColumns+` AND b.starts_at >= $2 AND b.state IN ('HELD','PENDING_PAYMENT','CONFIRMED')
        ORDER BY b.starts_at ASC,b.id ASC LIMIT 30`, identityID, now.UTC())
	if err != nil {
		return view, fmt.Errorf("read upcoming bookings: %w", err)
	}
	view.Upcoming, err = scanPersonalBookings(upcoming)
	if err != nil {
		return view, err
	}
	beforeAt := time.Date(9999, 1, 1, 0, 0, 0, 0, time.UTC)
	beforeID := "ffffffff-ffff-ffff-ffff-ffffffffffff"
	if cursor != nil {
		beforeAt = cursor.StartsAt
		beforeID = cursor.BookingID
	}
	history, err := tx.QueryContext(ctx, clientPersonalBookingColumns+` AND (b.starts_at < $2 OR b.state IN ('CANCELLED','EXPIRED','COMPLETED','NO_SHOW'))
        AND (b.starts_at,b.id)<($3::timestamptz,$4::uuid)
        ORDER BY b.starts_at DESC,b.id DESC LIMIT $5`, identityID, now.UTC(), beforeAt, beforeID, limit+1)
	if err != nil {
		return view, fmt.Errorf("read client booking history: %w", err)
	}
	view.History, err = scanPersonalBookings(history)
	if err != nil {
		return view, err
	}
	if len(view.History) > limit {
		view.History = view.History[:limit]
		last := view.History[len(view.History)-1]
		view.NextHistoryCursor = clientpersonal.EncodeCursor(last.StartsAt, last.ID)
	}
	// No raw free_text or consultation transcript in the personal summary.
	requests, err := tx.QueryContext(ctx, `SELECT id::text,state,to_json(topics)::text,created_at
        FROM help_intents WHERE identity_id=$1::uuid ORDER BY created_at DESC,id DESC LIMIT 10`, identityID)
	if err != nil {
		return view, fmt.Errorf("read client requests: %w", err)
	}
	defer requests.Close()
	for requests.Next() {
		var item clientpersonal.Request
		var topicsJSON string
		if err = requests.Scan(&item.ID, &item.State, &topicsJSON, &item.CreatedAt); err != nil {
			return view, fmt.Errorf("scan client request: %w", err)
		}
		// database/sql returns PostgreSQL text[] as a driver string; use
		// the same explicit JSON projection as the canonical journey reader.
		if err = json.Unmarshal([]byte(topicsJSON), &item.Topics); err != nil {
			return view, fmt.Errorf("decode client request topics: %w", err)
		}
		if item.Topics == nil {
			item.Topics = []string{}
		}
		view.Requests = append(view.Requests, item)
	}
	if err = requests.Err(); err != nil {
		return view, fmt.Errorf("iterate client requests: %w", err)
	}
	if err = tx.Commit(); err != nil {
		return view, fmt.Errorf("commit client personal snapshot: %w", err)
	}
	return view, nil
}

func scanPersonalBookings(rows *sql.Rows) ([]clientpersonal.Booking, error) {
	defer rows.Close()
	out := []clientpersonal.Booking{}
	for rows.Next() {
		var b clientpersonal.Booking
		var consultationState, orderID sql.NullString
		var progress sql.NullString
		var satisfaction sql.NullInt16
		var amount, refundAmount sql.NullInt64
		var currency sql.NullString
		var orderCreated sql.NullTime
		var purchase clientpersonal.ConsultationPurchase
		var refundNotice bool
		if err := rows.Scan(&b.ID, &b.State, &b.StartsAt, &b.EndsAt, &b.SpecialistName, &b.SpecialistProfession, &consultationState, &orderID, &progress, &satisfaction, &amount, &currency, &orderCreated, &purchase.AttemptState, &purchase.PaymentVerified, &purchase.RefundState, &refundAmount, &refundNotice); err != nil {
			return nil, fmt.Errorf("scan client booking: %w", err)
		}
		if consultationState.Valid {
			b.ConsultationState = &consultationState.String
		}
		if orderID.Valid {
			b.OrderID = &orderID.String
			if orderCreated.Valid {
				b.OrderCreatedAt = &orderCreated.Time
			}
		}
		if amount.Valid {
			if !currency.Valid || amount.Int64 <= 0 {
				return nil, errors.New("invalid consultation purchase economics")
			}
			purchase.AmountMinor = amount.Int64
			purchase.Currency = currency.String
			if refundAmount.Valid && purchase.PaymentVerified {
				purchase.RefundVerifiedMinor = &refundAmount.Int64
				if refundNotice {
					purchase.RefundNotificationState = "INTENT_CREATED_TRANSPORT_BLOCKED"
				} else {
					purchase.RefundNotificationState = "NOT_RECORDED"
				}
			}
			purchase.RequiresReconciliation = (purchase.AttemptState == "SUCCEEDED" && !purchase.PaymentVerified) ||
				purchase.AttemptState == "AMBIGUOUS" || purchase.RefundState == "AMBIGUOUS" ||
				(purchase.RefundState == "SUCCEEDED" && purchase.RefundVerifiedMinor == nil)
			b.Purchase = &purchase
		}
		if progress.Valid {
			b.ClientProgress = &progress.String
		}
		if satisfaction.Valid {
			n := int(satisfaction.Int16)
			b.MatchSatisfaction = &n
		}
		out = append(out, b)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate client bookings: %w", err)
	}
	return out, nil
}

func (c *Checker) UpdateClientPersonalPreferences(ctx context.Context, identityID string, p clientpersonal.Preferences) (clientpersonal.Preferences, error) {
	return c.updateClientPersonalPreferences(ctx, identityID, nil, p)
}

func (c *Checker) UpdateClientPersonalPreferencesExpected(ctx context.Context, identityID string, expected, p clientpersonal.Preferences) (clientpersonal.Preferences, error) {
	if err := clientpersonal.ValidatePreferences(expected); err != nil {
		return p, err
	}
	return c.updateClientPersonalPreferences(ctx, identityID, &expected, p)
}

// The identity row serializes all legacy and conditional preference writes,
// including the first write when the preference row does not yet exist.
func lockClientPersonalOwner(ctx context.Context, tx *sql.Tx, owner string) error {
	var id string
	err := tx.QueryRowContext(ctx, `SELECT id::text FROM identities WHERE id=$1::uuid FOR UPDATE`, owner).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return clientpersonal.ErrIdentityNotFound
	}
	if err != nil {
		return err
	}
	var allowed bool
	err = tx.QueryRowContext(ctx, `SELECT NOT apgic_account_restricted($1::uuid) AND NOT EXISTS(SELECT 1 FROM delete_account_requests WHERE identity_id=$1::uuid AND state<>'REQUESTED')`, owner).Scan(&allowed)
	if err != nil {
		return err
	}
	if !allowed {
		return clientpersonal.ErrIdentityNotFound
	}
	return nil
}

func (c *Checker) updateClientPersonalPreferences(ctx context.Context, identityID string, expected *clientpersonal.Preferences, p clientpersonal.Preferences) (clientpersonal.Preferences, error) {
	if c == nil || c.db == nil {
		return p, errors.New("postgres unavailable")
	}
	if err := clientpersonal.ValidatePreferences(p); err != nil {
		return p, err
	}
	ctx, cancel := context.WithTimeout(ctx, clientPersonalTimeout)
	defer cancel()
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return p, err
	}
	defer tx.Rollback()
	if err = lockClientPersonalOwner(ctx, tx, identityID); err != nil {
		return p, err
	}
	actual := clientpersonal.DefaultPreferences()
	var prior sql.NullTime
	err = tx.QueryRowContext(ctx, `SELECT display_name,locale,time_zone,updated_at FROM client_personal_preferences WHERE identity_id=$1::uuid`, identityID).Scan(&actual.DisplayName, &actual.Locale, &actual.TimeZone, &prior)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return p, err
	}
	if prior.Valid {
		actual.UpdatedAt = &prior.Time
	}
	if expected != nil && (actual.DisplayName != expected.DisplayName || actual.Locale != expected.Locale || actual.TimeZone != expected.TimeZone ||
		(actual.UpdatedAt == nil) != (expected.UpdatedAt == nil) || actual.UpdatedAt != nil && !actual.UpdatedAt.Equal(*expected.UpdatedAt)) {
		return p, clientpersonal.ErrPersonalChanged
	}
	p.DisplayName = strings.TrimSpace(p.DisplayName)
	var updated time.Time
	err = tx.QueryRowContext(ctx, `INSERT INTO client_personal_preferences(identity_id,display_name,locale,time_zone,updated_at)
	SELECT $1::uuid,$2,$3,$4,clock_timestamp() WHERE NOT apgic_account_restricted($1::uuid)
	AND NOT EXISTS(SELECT 1 FROM delete_account_requests WHERE identity_id=$1::uuid AND state<>'REQUESTED')
	ON CONFLICT(identity_id) DO UPDATE SET display_name=EXCLUDED.display_name,
	locale=EXCLUDED.locale,time_zone=EXCLUDED.time_zone,
	updated_at=GREATEST(clock_timestamp(),client_personal_preferences.updated_at+interval '1 microsecond')
	RETURNING updated_at`, identityID, p.DisplayName, p.Locale, p.TimeZone).Scan(&updated)
	if errors.Is(err, sql.ErrNoRows) {
		return p, clientpersonal.ErrIdentityNotFound
	}
	if err != nil {
		return p, fmt.Errorf("save personal preferences: %w", err)
	}
	if err = tx.Commit(); err != nil {
		return p, err
	}
	p.UpdatedAt = &updated
	return p, nil
}

// ReadClientConsultationPurchases is an independent page of the existing
// canonical personal read model, not an order owner or payment operation.
func (c *Checker) ReadClientConsultationPurchases(ctx context.Context, owner, after string, limit int) (clientpersonal.ConsultationPurchasePage, error) {
	out := clientpersonal.ConsultationPurchasePage{IdentityID: owner, Items: []clientpersonal.ConsultationPurchaseEntry{}}
	if c == nil || c.db == nil || ctx == nil {
		return out, errors.New("postgres unavailable")
	}
	if !financeUUIDPattern.MatchString(owner) || !clientpersonal.ValidPurchaseCursor(after) || limit < 1 || limit > clientpersonal.MaxHistoryLimit {
		return out, clientpersonal.ErrInvalidCursor
	}
	ctx, cancel := context.WithTimeout(ctx, clientPersonalTimeout)
	defer cancel()
	tx, err := c.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	if err = tx.QueryRowContext(ctx, "SELECT transaction_timestamp()").Scan(&out.ObservedAt); err != nil {
		return out, err
	}
	beforeAt := time.Date(9999, 1, 1, 0, 0, 0, 0, time.UTC)
	beforeID := "ffffffff-ffff-ffff-ffff-ffffffffffff"
	if after != "" {
		err = tx.QueryRowContext(ctx, `SELECT o.captured_at FROM orders o JOIN bookings b ON b.id=o.booking_id JOIN booking_slots bs ON bs.id=b.slot_id
   WHERE o.id=$1::uuid AND b.client_identity_id=$2::uuid AND NOT apgic_account_restricted(b.client_identity_id) AND bs.tenant_scope='specialist/live'`, after, owner).Scan(&beforeAt)
		if errors.Is(err, sql.ErrNoRows) {
			return out, clientpersonal.ErrPurchaseCursorNotOwned
		}
		if err != nil {
			return out, err
		}
		beforeID = after
	}
	rows, err := tx.QueryContext(ctx, clientPersonalBookingColumns+` AND bs.tenant_scope='specialist/live' AND o.id IS NOT NULL
 AND (o.captured_at,o.id)<($2::timestamptz,$3::uuid)
 ORDER BY o.captured_at DESC,o.id DESC LIMIT $4`, owner, beforeAt, beforeID, limit+1)
	if err != nil {
		return out, err
	}
	bookings, err := scanPersonalBookings(rows)
	if err != nil {
		return out, err
	}
	for _, b := range bookings {
		if b.OrderID == nil || b.OrderCreatedAt == nil || b.Purchase == nil {
			return out, errors.New("canonical consultation purchase missing order basis")
		}
		out.Items = append(out.Items, clientpersonal.ConsultationPurchaseEntry{OrderID: *b.OrderID, OrderCreatedAt: *b.OrderCreatedAt, BookingID: b.ID, State: b.State, StartsAt: b.StartsAt, EndsAt: b.EndsAt, SpecialistName: b.SpecialistName, SpecialistProfession: b.SpecialistProfession, ConsultationState: b.ConsultationState, Purchase: *b.Purchase})
	}
	if len(out.Items) > limit {
		out.Items = out.Items[:limit]
		out.NextCursor = out.Items[limit-1].OrderID
	}
	if err = tx.Commit(); err != nil {
		return out, err
	}
	return out, nil
}
