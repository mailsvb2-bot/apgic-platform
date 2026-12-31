package runtimepostgres

import (
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"strings"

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
	return c.academyCatalogPage(after, selected, "", limit)
}

// Search uses the same canonical public projection and sorting as the complete catalog.
func (c *Checker) AcademyCatalogSearchPage(after, query string, limit int) (academy.PublicCourseCatalogPage, error) {
	normalized, ok := academy.NormalizePublicCatalogQuery(query)
	if !ok {
		return academy.PublicCourseCatalogPage{}, academy.ErrInvalid
	}
	return c.academyCatalogPage(after, "", normalized, limit)
}

// Russian and English case folding also works with a PostgreSQL C locale.
// The only dynamic SQL fragment is the fixed positional argument chosen below;
// the user's literal text is always bound separately (not a LIKE pattern).
func publicCatalogSearchPredicate(arg string) string {
	const upper = "АБВГДЕЁЖЗИЙКЛМНОПРСТУФХЦЧШЩЪЫЬЭЮЯ"
	const lower = "абвгдеёжзийклмнопрстуфхцчшщъыьэюя"
	return ` AND (` + arg + `='' OR strpos(lower(translate(c.title,'` + upper + `','` + lower + `')),` + arg + `)>0 OR strpos(lower(translate(COALESCE(c.description,''),'` + upper + `','` + lower + `')),` + arg + `)>0)`
}
func (c *Checker) academyCatalogPage(after, selected, query string, limit int) (academy.PublicCourseCatalogPage, error) {
	page := academy.PublicCourseCatalogPage{Courses: []academy.Course{}, SearchQuery: query}
	search := strings.ToLower(query)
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
		err = tx.QueryRowContext(ctx, `SELECT visible.title FROM (`+academyPublicCatalogProjection+` AND c.id=$1::uuid`+publicCatalogSearchPredicate("$2")+`) visible`, after[:36], search).Scan(&title)
		if errors.Is(err, sql.ErrNoRows) {
			return page, academy.ErrConflict
		}
		if err != nil {
			return page, err
		}
		if publicCatalogSearchCursor(after[:36], title, query) != after {
			return page, academy.ErrConflict
		}
		rows, err = tx.QueryContext(ctx, academyPublicCatalogProjection+publicCatalogSearchPredicate("$1")+` AND (c.title,c.id)>($2,$3::uuid) ORDER BY c.title,c.id LIMIT $4`, search, title, after[:36], limit+1)
	default:
		rows, err = tx.QueryContext(ctx, academyPublicCatalogProjection+publicCatalogSearchPredicate("$1")+` ORDER BY c.title,c.id LIMIT $2`, search, limit+1)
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
		page.NextCursor = publicCatalogSearchCursor(last.ID, last.Title, query)
	}
	if err = tx.Commit(); err != nil {
		return page, err
	}
	return page, nil
}
func publicCatalogCursor(id, title string) string {
	return fmt.Sprintf("%s.%x", id, sha256.Sum256([]byte(title)))
}

func publicCatalogSearchCursor(id, title, query string) string {
	if query == "" {
		return publicCatalogCursor(id, title)
	}
	return fmt.Sprintf("%s.%x", id, sha256.Sum256([]byte("search\x00"+query+"\x00"+title)))
}
