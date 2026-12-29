package runtimepostgres

import (
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/academy"
)

const academyPublicCatalogProjection = `SELECT c.id::text AS id,c.product_id::text,c.title,c.description,v.id::text AS version_id,v.version_no,
 COALESCE(terms.access_mode,'UNLISTED'),
 COALESCE(terms.price_minor,0),'RUB'
 FROM academy_courses c
 JOIN products p ON p.id=c.product_id
 LEFT JOIN commerce_product_access_terms terms ON terms.product_id=c.product_id
 JOIN LATERAL (
  SELECT id,version_no FROM academy_course_versions
  WHERE course_id=c.id AND state='PUBLISHED' ORDER BY version_no DESC LIMIT 1
 )v ON true WHERE c.state='PUBLISHED' AND terms.access_mode IN ('FREE','PAID')
 AND (terms.access_mode='FREE' OR (p.status='PUBLISHED' AND NOT apgic_account_restricted(c.author_id)
 AND NOT EXISTS(SELECT 1 FROM delete_account_requests WHERE identity_id=c.author_id AND state<>'REQUESTED')))
 AND apgic_product_scope_active(p.id)
`

// The existing public projection is shared by the legacy initial list,
// bounded keyset continuation, and exact public deep-link readback.
func (c *Checker) AcademyCatalogPage(after, selected string, limit int) (academy.PublicCourseCatalogPage, error) {
	page := academy.PublicCourseCatalogPage{Courses: []academy.Course{}}
	if c == nil || c.db == nil {
		return page, academy.ErrUnavailable
	}
	if limit < 1 || limit > 100 || (after != "" && !academy.ValidPublicCatalogCursor(after)) || (selected != "" && !academyMediaUUID(selected)) || (after != "" && selected != "") {
		return page, academy.ErrInvalid
	}
	ctx, cancel := academyContext()
	defer cancel()
	tx, err := c.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return page, err
	}
	defer tx.Rollback()
	var rows *sql.Rows
	switch {
	case selected != "":
		rows, err = tx.QueryContext(ctx, academyPublicCatalogProjection+` AND c.id=$1::uuid LIMIT 1`, selected)
	case after != "":
		page.AfterCursor = after
		var title string
		err = tx.QueryRowContext(ctx, `SELECT visible.title FROM (`+academyPublicCatalogProjection+` AND c.id=$1::uuid) visible`, after[:36]).Scan(&title)
		if errors.Is(err, sql.ErrNoRows) {
			return page, academy.ErrConflict
		}
		if err != nil {
			return page, err
		}
		if publicCatalogCursor(after[:36], title) != after {
			return page, academy.ErrConflict
		}
		rows, err = tx.QueryContext(ctx, academyPublicCatalogProjection+` AND (c.title,c.id)>($1,$2::uuid) ORDER BY c.title,c.id LIMIT $3`, title, after[:36], limit+1)
	default:
		rows, err = tx.QueryContext(ctx, academyPublicCatalogProjection+` ORDER BY c.title,c.id LIMIT $1`, limit+1)
	}
	if err != nil {
		return page, err
	}
	defer rows.Close()
	for rows.Next() {
		var co academy.Course
		if err = rows.Scan(&co.ID, &co.ProductID, &co.Title, &co.Description, &co.VersionID, &co.VersionNo, &co.AccessMode, &co.PriceMinor, &co.Currency); err != nil {
			return page, err
		}
		co.State = "PUBLISHED"
		page.Courses = append(page.Courses, co)
	}
	if err = rows.Err(); err != nil {
		return page, err
	}
	if err = rows.Close(); err != nil {
		return page, err
	}
	if selected != "" && len(page.Courses) != 1 {
		return page, academy.ErrNotFound
	}
	if len(page.Courses) > limit {
		page.Courses = page.Courses[:limit]
		last := page.Courses[limit-1]
		page.NextCursor = publicCatalogCursor(last.ID, last.Title)
	}
	if err = tx.Commit(); err != nil {
		return page, err
	}
	return page, nil
}
func publicCatalogCursor(id, title string) string {
	return fmt.Sprintf("%s.%x", id, sha256.Sum256([]byte(title)))
}
