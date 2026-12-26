package runtimepostgres

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/liveevents"
)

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
	var allowed bool
	if err = tx.QueryRowContext(request, `SELECT EXISTS(SELECT 1 FROM identities WHERE id=$1::uuid AND NOT apgic_account_restricted(id))`, actor).Scan(&allowed); err != nil {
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
	rows, err := tx.QueryContext(request, `SELECT `+liveSeatReadColumns+`, e.title,e.state,e.starts_at,
 COALESCE(reg.state,'NONE'), COALESCE(apgic_live_registration_has_access(reg.id),false),apgic_live_event_notices(e.id,h.buyer_identity_id,h.id)`+liveSeatReadJoins+`
 LEFT JOIN live_event_registrations reg ON reg.payment_order_id=o.id AND reg.event_id=h.event_id AND reg.identity_id=h.buyer_identity_id
 WHERE h.buyer_identity_id=$1::uuid AND (NULLIF($2,'') IS NULL OR h.id>NULLIF($2,'')::uuid)
 ORDER BY h.id LIMIT $3`, actor, after, limit+1)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var item liveevents.PurchaseHistoryItem
		var notices []byte
		if err = rows.Scan(&item.ID, &item.EventID, &item.ProductID, &item.PriceMinor, &item.Currency, &item.State, &item.ExpiresAt, &item.PaymentStatus, &item.RefundStatus, &item.Title, &item.EventState, &item.StartsAt, &item.RegistrationState, &item.PaymentVerified, &notices); err != nil {
			return out, err
		}
		if err = json.Unmarshal(notices, &item.Notices); err != nil {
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
