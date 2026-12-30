package runtimepostgres

import (
	"database/sql"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/academy"
)

const academyAuthorCourseProjection = `SELECT c.id::text,c.product_id::text,c.title,c.description,CASE WHEN c.state='ARCHIVED' THEN c.state ELSE COALESCE(v.state,c.state) END,
 COALESCE(v.id::text,''),COALESCE(v.version_no,0),
 COALESCE(terms.access_mode,'UNLISTED'),
 COALESCE(terms.price_minor,0),'RUB'
 FROM academy_courses c
 JOIN products p ON p.id=c.product_id
 LEFT JOIN commerce_product_access_terms terms ON terms.product_id=c.product_id
 LEFT JOIN LATERAL(SELECT id,version_no,state FROM academy_course_versions
   WHERE course_id=c.id ORDER BY (state='DRAFT') DESC,version_no DESC LIMIT 1)v ON true
 WHERE c.author_id=$1::uuid`

// AcademyAuthorCoursePage retains the canonical existing projection and
// verifies the actual signed author, cursor and exact focus in one snapshot.
// This is read-only and never creates a course or grants a published product.
func (c *Checker) AcademyAuthorCoursePage(actor, after, selected string, limit int) (academy.AuthorCoursePage, error) {
	page := academy.AuthorCoursePage{IdentityID: actor, Courses: []academy.Course{}}
	if c == nil || c.db == nil {
		return page, academy.ErrUnavailable
	}
	if !academyMediaUUID(actor) || (after != "" && !academyMediaUUID(after)) || (selected != "" && !academyMediaUUID(selected)) || (after != "" && selected != "") || limit < 1 || limit > 100 {
		return page, academy.ErrInvalid
	}
	ctx, cancel := academyContext()
	defer cancel()
	tx, err := c.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return page, err
	}
	defer tx.Rollback()
	var allowed bool
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM identities i WHERE id=$1::uuid AND NOT apgic_account_restricted(i.id) AND NOT EXISTS(SELECT 1 FROM delete_account_requests d WHERE d.identity_id=i.id AND d.state<>'REQUESTED'))`, actor).Scan(&allowed); err != nil {
		return page, err
	}
	if !allowed {
		return page, academy.ErrDenied
	}
	if after != "" {
		var valid bool
		if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM academy_courses WHERE id=$2::uuid AND author_id=$1::uuid)`, actor, after).Scan(&valid); err != nil {
			return page, err
		}
		if !valid {
			return page, academy.ErrNotFound
		}
	}
	rows, err := tx.QueryContext(ctx, academyAuthorCourseProjection+` AND ($2='' OR (c.created_at,c.id)<(SELECT previous.created_at,previous.id FROM academy_courses previous WHERE previous.id=NULLIF($2,'')::uuid AND previous.author_id=$1::uuid)) AND ($3='' OR c.id=NULLIF($3,'')::uuid) ORDER BY c.created_at DESC,c.id DESC LIMIT $4`, actor, after, selected, limit+1)
	if err != nil {
		return page, err
	}
	defer rows.Close()
	for rows.Next() {
		var item academy.Course
		if err = rows.Scan(&item.ID, &item.ProductID, &item.Title, &item.Description, &item.State, &item.VersionID, &item.VersionNo, &item.AccessMode, &item.PriceMinor, &item.Currency); err != nil {
			return page, err
		}
		item.AuthorID = actor
		page.Courses = append(page.Courses, item)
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
		page.NextCursor = page.Courses[limit-1].ID
	}
	if err = tx.Commit(); err != nil {
		return page, err
	}
	return page, nil
}
