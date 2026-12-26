package runtimepostgres

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/academy"
)

const academyVisibleLearningNoticeScope = ` FROM notification_intents n
 JOIN academy_enrollments e ON e.id=n.academy_learning_enrollment_id AND e.identity_id=n.recipient_identity_id
 JOIN academy_course_versions v ON v.id=e.version_id JOIN academy_courses c ON c.id=v.course_id
 JOIN academy_notification_preferences p ON p.identity_id=e.identity_id
 WHERE n.recipient_identity_id=$1::uuid AND n.academy_learning_enrollment_id IS NOT NULL
 AND n.channel_preferences='{"PUSH":false,"EMAIL":false,"SMS":false}'::jsonb AND apgic_academy_learning_notice_preference(p,n.purpose)`

// A current signed owner sees only opted-in categories from the existing
// immutable intent owner. Historical notice facts do not restore access or
// claim external delivery, and no response includes grades or raw content.
func (c *Checker) AcademyLearningNotices(ctx context.Context, actor, cursor string, limit int) (academy.LearningNoticePage, error) {
	out := academy.LearningNoticePage{IdentityID: actor, Items: []academy.LearningNotice{}}
	if c == nil || c.db == nil || ctx == nil {
		return out, academy.ErrUnavailable
	}
	if !academyMediaUUID(actor) || (cursor != "" && !academyMediaUUID(cursor)) || limit < 1 || limit > 50 {
		return out, academy.ErrInvalid
	}
	ctx, stop := context.WithTimeout(ctx, academyTimeout)
	defer stop()
	tx, err := c.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	err = tx.QueryRowContext(ctx, `SELECT statement_timestamp(),COALESCE(p.enabled,false) FROM identities i LEFT JOIN academy_notification_preferences p ON p.identity_id=i.id
 WHERE i.id=$1::uuid AND NOT apgic_account_restricted(i.id) AND NOT EXISTS(SELECT 1 FROM delete_account_requests d WHERE d.identity_id=i.id AND d.state<>'REQUESTED')`, actor).Scan(&out.ObservedAt, &out.Enabled)
	if errors.Is(err, sql.ErrNoRows) {
		return out, academy.ErrDenied
	}
	if err != nil {
		return out, err
	}
	var cursorAt time.Time
	if cursor != "" {
		err = tx.QueryRowContext(ctx, `SELECT n.created_at`+academyVisibleLearningNoticeScope+` AND n.id=$2::uuid`, actor, cursor).Scan(&cursorAt)
		if errors.Is(err, sql.ErrNoRows) {
			return out, academy.ErrNotFound
		}
		if err != nil {
			return out, err
		}
	}
	rows, err := tx.QueryContext(ctx, `SELECT n.id::text,n.purpose,e.id::text,COALESCE(v.title_snapshot,c.title),n.created_at`+academyVisibleLearningNoticeScope+`
 AND (NULLIF($2,'') IS NULL OR (n.created_at,n.id)<($3::timestamptz,NULLIF($2,'')::uuid)) ORDER BY n.created_at DESC,n.id DESC LIMIT $4`, actor, cursor, cursorAt, limit+1)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var item academy.LearningNotice
		if err = rows.Scan(&item.ID, &item.Purpose, &item.EnrollmentID, &item.CourseTitle, &item.CreatedAt); err != nil {
			return out, err
		}
		item.State = "TRANSPORT_NOT_CONFIGURED"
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
