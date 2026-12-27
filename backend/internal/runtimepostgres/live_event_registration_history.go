package runtimepostgres

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/liveevents"
)

func (c *Checker) ReadFreeLiveRegistrationHistory(ctx context.Context, actor, after string, limit int) (liveevents.FreeRegistrationHistory, error) {
	out := liveevents.FreeRegistrationHistory{IdentityID: actor, Items: []liveevents.FreeRegistrationItem{}}
	if c == nil || c.db == nil || ctx == nil || !academyMediaUUID(actor) || (after != "" && !academyMediaUUID(after)) || limit < 1 || limit > 50 {
		return out, liveevents.ErrInvalid
	}
	request, stop := context.WithTimeout(ctx, financeTimeout)
	defer stop()
	tx, err := c.db.BeginTx(request, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	var allowed bool
	if err = tx.QueryRowContext(request, `SELECT EXISTS(SELECT 1 FROM identities i WHERE i.id=$1::uuid AND NOT apgic_account_restricted(i.id) AND NOT EXISTS(SELECT 1 FROM delete_account_requests d WHERE d.identity_id=i.id AND d.state<>'REQUESTED'))`, actor).Scan(&allowed); err != nil {
		return out, err
	}
	if !allowed {
		return out, liveevents.ErrForbidden
	}
	if after != "" {
		var owned bool
		if err = tx.QueryRowContext(request, `SELECT EXISTS(SELECT 1 FROM live_event_registrations r JOIN live_events e ON e.id=r.event_id WHERE r.id=$1::uuid AND r.identity_id=$2::uuid AND e.price_minor=0 AND r.payment_order_id IS NULL)`, after, actor).Scan(&owned); err != nil {
			return out, err
		}
		if !owned {
			return out, liveevents.ErrNotFound
		}
	}
	if err = tx.QueryRowContext(request, "SELECT transaction_timestamp()").Scan(&out.ObservedAt); err != nil {
		return out, err
	}
	rows, err := tx.QueryContext(request, `SELECT r.id::text,e.id::text,e.title,e.starts_at,e.ends_at,e.state,r.state,r.registered_at,apgic_live_event_notices(e.id,r.identity_id,NULL),`+participantAttendance("r")+`
 FROM live_event_registrations r JOIN live_events e ON e.id=r.event_id
 WHERE r.identity_id=$1::uuid AND e.price_minor=0 AND r.payment_order_id IS NULL
 AND (NULLIF($2,'') IS NULL OR r.id>NULLIF($2,'')::uuid) ORDER BY r.id LIMIT $3`, actor, after, limit+1)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var item liveevents.FreeRegistrationItem
		var notices []byte
		if err = rows.Scan(&item.ID, &item.EventID, &item.Title, &item.StartsAt, &item.EndsAt, &item.EventState, &item.RegistrationState, &item.RegisteredAt, &notices, &item.Attendance); err != nil {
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
