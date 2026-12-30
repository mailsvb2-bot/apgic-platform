package runtimepostgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/clientpersonal"
)

// One shared projection backs both the initial personal snapshot and history
// pages. Keep raw text, goals/context and all other private details out of it.
func readClientRequestPageTx(ctx context.Context, tx *sql.Tx, owner, after string, now time.Time) (clientpersonal.RequestPage, error) {
	page := clientpersonal.RequestPage{IdentityID: owner, AsOf: now.UTC(), Items: []clientpersonal.Request{}}
	if after != "" {
		var exists bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM help_intents WHERE identity_id=$1::uuid AND id=$2::uuid)`, owner, after).Scan(&exists); err != nil {
			return page, err
		}
		if !exists {
			return page, clientpersonal.ErrRequestCursorChanged
		}
	}
	rows, err := tx.QueryContext(ctx, `SELECT id::text,state,to_json(topics)::text,created_at
 FROM help_intents WHERE identity_id=$1::uuid
 AND ($2='' OR (created_at,id)<(SELECT previous.created_at,previous.id FROM help_intents previous
 WHERE previous.identity_id=$1::uuid AND previous.id=NULLIF($2,'')::uuid))
 ORDER BY created_at DESC,id DESC LIMIT $3`, owner, after, clientpersonal.RequestPageLimit+1)
	if err != nil {
		return page, fmt.Errorf("read client requests: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var item clientpersonal.Request
		var topics string
		if err = rows.Scan(&item.ID, &item.State, &topics, &item.CreatedAt); err != nil {
			return page, err
		}
		if err = json.Unmarshal([]byte(topics), &item.Topics); err != nil {
			return page, err
		}
		if item.Topics == nil {
			item.Topics = []string{}
		}
		page.Items = append(page.Items, item)
	}
	if err = rows.Err(); err != nil {
		return page, err
	}
	if len(page.Items) > clientpersonal.RequestPageLimit {
		page.Items = page.Items[:clientpersonal.RequestPageLimit]
		page.NextCursor = page.Items[len(page.Items)-1].ID
	}
	return page, nil
}
func (c *Checker) ReadClientRequestPage(ctx context.Context, owner, after string, now time.Time) (clientpersonal.RequestPage, error) {
	if after != "" && !financeUUIDPattern.MatchString(after) {
		return clientpersonal.RequestPage{}, clientpersonal.ErrInvalidCursor
	}
	ctx, cancel := context.WithTimeout(ctx, clientPersonalTimeout)
	defer cancel()
	tx, err := clientPersonalReadTx(ctx, c, owner)
	if err != nil {
		return clientpersonal.RequestPage{}, err
	}
	defer tx.Rollback()
	page, err := readClientRequestPageTx(ctx, tx, owner, after, now)
	if err != nil {
		return page, err
	}
	if err = tx.Commit(); err != nil {
		return page, err
	}
	return page, nil
}
