package runtimepostgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/liveevents"
)

func livePurchaseReadColumns() string {
	return liveSeatReadColumns + `, e.title,e.state,e.starts_at,
 COALESCE(reg.state,'NONE'), COALESCE(apgic_live_registration_has_access(reg.id),false),apgic_live_event_notices(e.id,h.buyer_identity_id,h.id),` + participantAttendance("reg")
}

const livePurchaseReadJoins = liveSeatReadJoins + `
 LEFT JOIN live_event_registrations reg ON reg.payment_order_id=o.id AND reg.event_id=h.event_id AND reg.identity_id=h.buyer_identity_id
`

func scanLivePurchase(row interface{ Scan(...any) error }, item *liveevents.PurchaseHistoryItem, extra ...any) error {
	var notices []byte
	args := []any{&item.ID, &item.EventID, &item.ProductID, &item.PriceMinor, &item.Currency, &item.State, &item.ExpiresAt, &item.PaymentStatus, &item.RefundStatus, &item.Title, &item.EventState, &item.StartsAt, &item.RegistrationState, &item.PaymentVerified, &notices, &item.Attendance}
	if err := row.Scan(append(args, extra...)...); err != nil {
		return err
	}
	return json.Unmarshal(notices, &item.Notices)
}
func livePurchaseOwnerAllowed(ctx context.Context, tx *sql.Tx, actor string) (bool, error) {
	var allowed bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM identities i WHERE i.id=$1::uuid AND NOT apgic_account_restricted(i.id) AND NOT EXISTS(SELECT 1 FROM delete_account_requests d WHERE d.identity_id=i.id AND d.state<>'REQUESTED'))`, actor).Scan(&allowed)
	return allowed, err
}

// ReadLiveEventPurchaseHistory recovers every owned paid seat, including old
// reservations and refunds. The cursor is an immutable hold ID, never a buyer
// hint. Reuses the exact canonical seat/payment/refund projection.
func (c *Checker) ReadLiveEventPurchaseHistory(ctx context.Context, actor, after string, limit int) (liveevents.PurchaseHistory, error) {
	out := liveevents.PurchaseHistory{IdentityID: actor, Items: []liveevents.PurchaseHistoryItem{}}
	if c == nil || c.db == nil || ctx == nil || !academyMediaUUID(actor) || (after != "" && !academyMediaUUID(after)) || limit < 1 || limit > 50 {
		return out, liveevents.ErrInvalid
	}
	request, cancel := context.WithTimeout(ctx, financeTimeout)
	defer cancel()
	tx, err := c.db.BeginTx(request, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	allowed, err := livePurchaseOwnerAllowed(request, tx, actor)
	if err != nil {
		return out, err
	}
	if !allowed {
		return out, liveevents.ErrForbidden
	}
	if after != "" {
		var owned bool
		if err = tx.QueryRowContext(request, `SELECT EXISTS(SELECT 1 FROM live_event_seat_holds WHERE id=$1::uuid AND buyer_identity_id=$2::uuid)`, after, actor).Scan(&owned); err != nil {
			return out, err
		}
		if !owned {
			return out, liveevents.ErrNotFound
		}
	}
	if err = tx.QueryRowContext(request, "SELECT transaction_timestamp()").Scan(&out.ObservedAt); err != nil {
		return out, err
	}
	rows, err := tx.QueryContext(request, `SELECT `+livePurchaseReadColumns()+livePurchaseReadJoins+` WHERE h.buyer_identity_id=$1::uuid AND (NULLIF($2,'') IS NULL OR h.id>NULLIF($2,'')::uuid)
 ORDER BY h.id LIMIT $3`, actor, after, limit+1)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var item liveevents.PurchaseHistoryItem
		if err = scanLivePurchase(rows, &item); err != nil {
			return out, err
		}
		out.Items = append(out.Items, item)
	}
	if err = rows.Err(); err != nil {
		return out, err
	}
	rows.Close()
	if len(out.Items) > limit {
		out.NextCursor = out.Items[limit-1].ID
		out.Items = out.Items[:limit]
	}
	if err = tx.Commit(); err != nil {
		return out, err
	}
	return out, nil
}

func (c *Checker) ReadLiveEventPurchaseDetail(ctx context.Context, actor, hold string) (liveevents.PurchaseDetail, error) {
	out := liveevents.PurchaseDetail{IdentityID: actor, FiscalReceiptState: "NOT_APPLICABLE", MediaEntryState: "PAID_SERVICE_NOT_CONFIGURED"}
	if c == nil || c.db == nil || ctx == nil || !academyMediaUUID(actor) || !academyMediaUUID(hold) {
		return out, liveevents.ErrInvalid
	}
	request, cancel := context.WithTimeout(ctx, financeTimeout)
	defer cancel()
	tx, err := c.db.BeginTx(request, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	allowed, err := livePurchaseOwnerAllowed(request, tx, actor)
	if err != nil {
		return out, err
	}
	if !allowed {
		return out, liveevents.ErrForbidden
	}
	if err = tx.QueryRowContext(request, "SELECT transaction_timestamp()").Scan(&out.ObservedAt); err != nil {
		return out, err
	}
	var orderID, registrationID sql.NullString
	var orderAt sql.NullTime
	var capture, returned sql.NullInt64
	err = scanLivePurchase(tx.QueryRowContext(request, `SELECT `+livePurchaseReadColumns()+`,h.created_at,
 NOT EXISTS(SELECT 1 FROM live_event_seat_holds newer WHERE newer.event_id=h.event_id AND newer.buyer_identity_id=h.buyer_identity_id AND (newer.created_at,newer.id)>(h.created_at,h.id)),
 o.id::text,o.captured_at,
 CASE WHEN apgic_live_event_capture_proven(o.id) THEN o.amount_minor END,
 CASE WHEN apgic_live_event_capture_proven(o.id) AND (`+liveSeatRefundVerifiedSQL+`) THEN refund.amount_minor END,reg.id::text`+livePurchaseReadJoins+`
 WHERE h.id=$1::uuid AND h.buyer_identity_id=$2::uuid`, hold, actor), &out.Item, &out.HoldCreatedAt, &out.CurrentReservation, &orderID, &orderAt, &capture, &returned, &registrationID)
	if errors.Is(err, sql.ErrNoRows) {
		return out, liveevents.ErrNotFound
	}
	if err != nil {
		return out, err
	}
	if orderID.Valid && orderAt.Valid {
		out.OrderID = &orderID.String
		out.OrderRecordedAt = &orderAt.Time
	}
	if capture.Valid {
		out.CapturedAmountMinor = &capture.Int64
		out.FiscalReceiptState = "NOT_VERIFIED"
	}
	if returned.Valid {
		out.RefundVerifiedMinor = &returned.Int64
	}
	if registrationID.Valid {
		out.RegistrationID = &registrationID.String
	}
	if err = tx.Commit(); err != nil {
		return out, err
	}
	return out, nil
}
