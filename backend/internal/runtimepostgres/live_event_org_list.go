package runtimepostgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/liveevents"
)

// ListOrganizationLiveEvents is intentionally owner-only, including DRAFT and
// CANCELLED records. No caller-supplied organization ID bypasses membership.
func (c *Checker) ListOrganizationLiveEvents(ctx context.Context, actor, organizationID string) ([]liveevents.Event, error) {
	page, err := c.listOrganizationLiveEventsPage(ctx, actor, organizationID, "", "", 250)
	return page.Events, err
}

// The same owner and projection serve both the legacy list and bounded page.
func (c *Checker) ListOrganizationLiveEventsPage(ctx context.Context, actor, organizationID, after, selected string, limit int) (liveevents.OrganizerPage, error) {
	if limit < 1 || limit > 100 {
		return liveevents.OrganizerPage{}, liveevents.ErrInvalid
	}
	return c.listOrganizationLiveEventsPage(ctx, actor, organizationID, after, selected, limit)
}
func (c *Checker) listOrganizationLiveEventsPage(ctx context.Context, actor, organizationID, after, selected string, limit int) (liveevents.OrganizerPage, error) {
	page := liveevents.OrganizerPage{IdentityID: actor, OrganizationID: organizationID, Events: []liveevents.Event{}, PageLimit: limit}
	if c == nil || c.db == nil {
		return page, liveevents.ErrUnavailable
	}
	if !liveevents.ValidCatalogCursor(actor) || !liveevents.ValidCatalogCursor(organizationID) || (after != "" && !liveevents.ValidCatalogCursor(after)) || (selected != "" && !liveevents.ValidCatalogCursor(selected)) || (after != "" && selected != "") {
		return page, liveevents.ErrInvalid
	}
	tx, err := c.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return page, err
	}
	defer tx.Rollback()
	var allowed bool
	if err := tx.QueryRowContext(ctx, `SELECT `+liveOrganizerPredicate("$1::uuid", "$2::uuid"), organizationID, actor).Scan(&allowed); err != nil {
		return page, fmt.Errorf("verify live event organizer: %w", err)
	}
	if !allowed {
		return page, liveevents.ErrForbidden
	}
	var rows *sql.Rows
	if selected != "" {
		rows, err = tx.QueryContext(ctx, `SELECT id::text FROM live_events WHERE organization_id=$1::uuid AND id=$2::uuid`, organizationID, selected)
	} else if after != "" {
		var start time.Time
		err = tx.QueryRowContext(ctx, `SELECT starts_at FROM live_events WHERE organization_id=$1::uuid AND id=$2::uuid`, organizationID, after).Scan(&start)
		if errors.Is(err, sql.ErrNoRows) {
			return page, liveevents.ErrConflict
		}
		if err != nil {
			return page, err
		}
		rows, err = tx.QueryContext(ctx, `SELECT id::text FROM live_events WHERE organization_id=$1::uuid AND (starts_at<$2 OR (starts_at=$2 AND id>$3::uuid)) ORDER BY starts_at DESC,id LIMIT $4`, organizationID, start, after, limit+1)
	} else {
		rows, err = tx.QueryContext(ctx, `SELECT id::text FROM live_events WHERE organization_id=$1::uuid ORDER BY starts_at DESC,id LIMIT $2`, organizationID, limit+1)
	}
	if err != nil {
		return page, fmt.Errorf("list organization live events: %w", err)
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return page, err
		}
		ids = append(ids, id)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return page, err
	}
	if selected != "" && len(ids) != 1 {
		return page, liveevents.ErrNotFound
	}
	if len(ids) > limit {
		ids = ids[:limit]
		page.NextCursor = ids[len(ids)-1]
	}
	out := make([]liveevents.Event, 0, len(ids))
	for _, id := range ids {
		item, err := liveEventByID(ctx, tx, id, actor)
		if err != nil {
			if err == sql.ErrNoRows {
				return page, liveevents.ErrNotFound
			}
			return page, err
		}
		out = append(out, item)
	}
	if err = tx.Commit(); err != nil {
		return page, err
	}
	page.Events = out
	return page, nil
}
