package runtimepostgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/clientpersonal"
)

// An immutable waitlist notice records a historical episode, even when the
// underlying preference has been removed. The insertion guard established
// exact ownership at creation; never join to a replacement preference.
const bookingNoticeHistoryScopeSQL = `WITH scoped AS (
 SELECT n.id,n.booking_id subject_id,'BOOKING'::text subject_kind,n.purpose,n.created_at,
 CASE WHEN n.purpose IN ('BOOKING_RESCHEDULED_SPECIALIST','BOOKING_CANCELLED_SPECIALIST') THEN 'SPECIALIST' ELSE 'CLIENT' END recipient_role
 ` + bookingNoticeEligibilitySQL + `
 UNION ALL
 SELECT n.id,n.waitlist_id,'WAITLIST','WAITLIST_AVAILABLE',n.created_at,'CLIENT'
 FROM notification_intents n
 WHERE n.recipient_identity_id=$1::uuid AND n.booking_id IS NULL AND n.waitlist_id IS NOT NULL AND n.waitlist_notice_at IS NOT NULL
 AND n.purpose='WAITLIST_AVAILABLE' AND n.transactional AND n.data_class='PERSONAL'
 AND n.idempotency_key='waitlist:'||n.waitlist_id::text||':'||extract(epoch from n.waitlist_notice_at)::text
 AND n.created_at=n.waitlist_notice_at AND n.consent_basis='REQUESTED_WAITLIST'
 AND n.template_version='waitlist-available-v1' AND n.sensitive_preview_policy='GENERIC_ONLY'
 AND n.channel_preferences='{"PUSH":false,"EMAIL":true,"SMS":false}'::jsonb
 ) `

func (c *Checker) ReadBookingNoticeHistory(ctx context.Context, identity, role, cursor string) (clientpersonal.BookingNoticeHistoryPage, error) {
	out := clientpersonal.BookingNoticeHistoryPage{IdentityID: identity, Role: role, Items: []clientpersonal.BookingNoticeHistoryItem{}}
	if c == nil || c.db == nil {
		return out, fmt.Errorf("postgres unavailable")
	}
	if !clientpersonal.ValidBookingNoticeHistoryRequest(role, cursor) {
		return out, clientpersonal.ErrBookingNoticeCursor
	}
	ctx, cancel := context.WithTimeout(ctx, clientPersonalTimeout)
	defer cancel()
	tx, err := c.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	var allowed bool
	err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM identities WHERE id=$1::uuid) AND NOT apgic_account_restricted($1::uuid)
 AND NOT EXISTS(SELECT 1 FROM delete_account_requests WHERE identity_id=$1::uuid AND state<>'REQUESTED')`, identity).Scan(&allowed)
	if err != nil {
		return out, err
	}
	if !allowed {
		return out, clientpersonal.ErrBookingNoticeDenied
	}
	// The cursor is accepted only from the same authorized role's immutable
	// stream. Look it up in the same repeatable-read snapshot as the page.
	var before time.Time
	if cursor != "" {
		err = tx.QueryRowContext(ctx, bookingNoticeHistoryScopeSQL+`SELECT created_at FROM scoped WHERE recipient_role=$2 AND id=$3::uuid`, identity, role, cursor).Scan(&before)
		if errors.Is(err, sql.ErrNoRows) {
			return out, clientpersonal.ErrBookingNoticeCursor
		}
		if err != nil {
			return out, err
		}
	}
	rows, err := tx.QueryContext(ctx, bookingNoticeHistoryScopeSQL+`
 SELECT n.id::text,n.subject_id::text,n.subject_kind,n.purpose,n.created_at,n.recipient_role,
 `+noticeDeliveryProjectionSQL+`
 FROM (SELECT * FROM scoped WHERE recipient_role=$2 AND ($3='' OR (created_at,id)<($4::timestamptz,NULLIF($3,'')::uuid))
 ORDER BY created_at DESC,id DESC LIMIT $5) n
 ORDER BY n.created_at DESC,n.id DESC`, identity, role, cursor, before.UTC(), clientpersonal.BookingNoticeLimit+1)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var item clientpersonal.BookingNoticeHistoryItem
		var deliveries string
		if err = rows.Scan(&item.ID, &item.SubjectID, &item.SubjectKind, &item.Purpose, &item.CreatedAt, &item.RecipientRole, &deliveries); err != nil {
			return out, err
		}
		if err = json.Unmarshal([]byte(deliveries), &item.Deliveries); err != nil {
			return out, err
		}
		out.Items = append(out.Items, item)
	}
	if err = rows.Err(); err != nil {
		return out, err
	}
	if err = rows.Close(); err != nil {
		return out, err
	}
	if len(out.Items) > clientpersonal.BookingNoticeLimit {
		out.Items = out.Items[:clientpersonal.BookingNoticeLimit]
		out.NextCursor = out.Items[len(out.Items)-1].ID
	}
	if err = tx.Commit(); err != nil {
		return out, err
	}
	return out, nil
}
