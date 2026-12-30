package runtimepostgres

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/academy"
)

const authorPrerequisiteVersion = `SELECT c.id::text,v.state FROM academy_course_versions v
  JOIN academy_courses c ON c.id=v.course_id JOIN products p ON p.id=c.product_id
 WHERE v.id=$1::uuid AND ((p.owner_type='IDENTITY' AND p.owner_id=$2::uuid) OR
 (p.owner_type='ORGANIZATION' AND EXISTS(SELECT 1 FROM organization_ownerships o
 JOIN organizations org ON org.id=o.organization_id AND org.status='ACTIVE'
 JOIN organization_memberships m ON m.organization_id=o.organization_id AND m.identity_id=o.identity_id
 WHERE o.organization_id=p.owner_id AND o.identity_id=$2::uuid AND o.status='ACTIVE' AND m.status='ACTIVE'))) AND c.author_id=$2::uuid AND NOT apgic_account_restricted(c.author_id)
 AND NOT EXISTS(SELECT 1 FROM delete_account_requests d WHERE d.identity_id=c.author_id AND d.state<>'REQUESTED')`
const prerequisiteCandidate = ` FROM academy_course_versions v JOIN academy_courses c ON c.id=v.course_id
 JOIN products p ON p.id=c.product_id JOIN commerce_product_access_terms terms ON terms.product_id=p.id
 JOIN academy_courses target ON target.id=$2::uuid JOIN products tp ON tp.id=target.product_id
 WHERE p.owner_type=tp.owner_type AND p.owner_id=tp.owner_id
 AND p.organization_direction_id IS NOT DISTINCT FROM tp.organization_direction_id AND c.author_id=$1::uuid AND c.id<>$2::uuid AND c.state='PUBLISHED' AND v.state='PUBLISHED'
 AND terms.access_mode='FREE' AND apgic_product_scope_active(p.id)
 AND v.version_no=(SELECT max(latest.version_no) FROM academy_course_versions latest WHERE latest.course_id=c.id AND latest.state='PUBLISHED')`
const prerequisiteProjection = `SELECT c.id::text,v.id::text,COALESCE(NULLIF(v.title_snapshot,''),c.title),v.version_no`

func scanPrerequisites(rows *sql.Rows) ([]academy.VersionPrerequisite, error) {
	defer rows.Close()
	result := []academy.VersionPrerequisite{}
	for rows.Next() {
		var item academy.VersionPrerequisite
		if err := rows.Scan(&item.CourseID, &item.VersionID, &item.Title, &item.VersionNo); err != nil {
			return nil, err
		}
		result = append(result, item)
	}
	return result, rows.Err()
}
func authorPrerequisiteDigest(owner, version, state string, items []academy.VersionPrerequisite) string {
	ids := make([]string, 0, len(items))
	for _, item := range items {
		ids = append(ids, item.VersionID)
	}
	payload, _ := json.Marshal([]any{owner, version, state, ids})
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(sum[:])
}
func authorPrerequisiteView(ctx context.Context, tx *sql.Tx, actor, version, after string, lock bool) (academy.AuthorPrerequisites, error) {
	out := academy.AuthorPrerequisites{IdentityID: actor, VersionID: version, Required: []academy.VersionPrerequisite{}, Options: []academy.VersionPrerequisite{}}
	query := authorPrerequisiteVersion
	if lock {
		query += " FOR UPDATE OF v"
	}
	err := tx.QueryRowContext(ctx, query, version, actor).Scan(&out.CourseID, &out.State)
	if errors.Is(err, sql.ErrNoRows) {
		return out, academy.ErrNotFound
	}
	if err != nil {
		return out, err
	}
	// Published rules are read-only; existing historical rows are retained.
	// Do not leak a private foreign course title from inconsistent legacy data.
	rows, err := tx.QueryContext(ctx, `SELECT c.id::text,v.id::text,CASE WHEN c.author_id=$2::uuid OR v.state='PUBLISHED'
 THEN COALESCE(NULLIF(v.title_snapshot,''),c.title) ELSE 'Недоступный курс' END,v.version_no
 FROM academy_prerequisites r JOIN academy_course_versions v ON v.id=r.prerequisite_version_id
 JOIN academy_courses c ON c.id=v.course_id WHERE r.version_id=$1::uuid ORDER BY v.id`, version, actor)
	if err != nil {
		return out, err
	}
	out.Required, err = scanPrerequisites(rows)
	if err != nil {
		return out, err
	}
	out.Revision = authorPrerequisiteDigest(actor, version, out.State, out.Required)
	if out.State != "DRAFT" {
		if after != "" {
			return out, academy.ErrConflict
		}
		return out, nil
	}
	if after != "" {
		var exists bool
		err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1`+prerequisiteCandidate+` AND v.id=$3::uuid)`, actor, out.CourseID, after).Scan(&exists)
		if err != nil {
			return out, err
		}
		if !exists {
			return out, academy.ErrConflict
		}
	}
	rows, err = tx.QueryContext(ctx, prerequisiteProjection+prerequisiteCandidate+` AND (NULLIF($3,'') IS NULL OR v.id>NULLIF($3,'')::uuid) ORDER BY v.id LIMIT 51`, actor, out.CourseID, after)
	if err != nil {
		return out, err
	}
	out.Options, err = scanPrerequisites(rows)
	if err != nil {
		return out, err
	}
	if len(out.Options) > 50 {
		out.NextCursor = out.Options[49].VersionID
		out.Options = out.Options[:50]
	}
	return out, nil
}
func (c *Checker) AcademyAuthorPrerequisites(actor, version, after string) (academy.AuthorPrerequisites, error) {
	if c == nil || c.db == nil {
		return academy.AuthorPrerequisites{}, academy.ErrUnavailable
	}
	if !academyMediaUUID(actor) || !academyMediaUUID(version) || after != "" && !academyMediaUUID(after) {
		return academy.AuthorPrerequisites{}, academy.ErrInvalid
	}
	ctx, cancel := academyContext()
	defer cancel()
	tx, err := c.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return academy.AuthorPrerequisites{}, err
	}
	defer tx.Rollback()
	out, err := authorPrerequisiteView(ctx, tx, actor, version, after, false)
	if err != nil {
		return out, err
	}
	return out, tx.Commit()
}
func (c *Checker) AcademyChangeAuthorPrerequisite(actor, version string, change academy.AuthorPrerequisiteChange) (academy.AuthorPrerequisites, error) {
	var empty academy.AuthorPrerequisites
	if !academyMediaUUID(actor) || !academyMediaUUID(version) || !academyMediaUUID(change.PrerequisiteVersionID) || version == change.PrerequisiteVersionID || len(change.ExpectedRevision) != 64 || (change.Action != "ADD" && change.Action != "REMOVE") {
		return empty, academy.ErrInvalid
	}
	if _, err := hex.DecodeString(change.ExpectedRevision); err != nil {
		return empty, academy.ErrInvalid
	}
	ctx, cancel, tx, err := academyBegin(c)
	defer cancel()
	if err != nil {
		return empty, err
	}
	defer tx.Rollback()
	// Same version row lock as publishing and curriculum policy. Never alter a
	// version once learner admission may rely on its immutable requirements.
	view, err := authorPrerequisiteView(ctx, tx, actor, version, "", true)
	if err != nil {
		return empty, err
	}
	var productID string
	if err = tx.QueryRowContext(ctx, "SELECT product_id::text FROM academy_courses WHERE id=$1::uuid", view.CourseID).Scan(&productID); err != nil {
		return empty, err
	}
	allowed, err := academyOwnedProduct(ctx, tx, actor, productID)
	if err != nil {
		return empty, err
	}
	if !allowed {
		return empty, academy.ErrDenied
	}
	if view.State != "DRAFT" || view.Revision != change.ExpectedRevision {
		return empty, academy.ErrConflict
	}
	exists := false
	for _, p := range view.Required {
		if p.VersionID == change.PrerequisiteVersionID {
			exists = true
			break
		}
	}
	if change.Action == "ADD" {
		if exists {
			return empty, academy.ErrConflict
		}
		var candidate, cycle bool
		err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1`+prerequisiteCandidate+` AND v.id=$3::uuid)`, actor, view.CourseID, change.PrerequisiteVersionID).Scan(&candidate)
		if err != nil {
			return empty, err
		}
		if !candidate {
			return empty, academy.ErrNotFound
		}
		err = tx.QueryRowContext(ctx, `WITH RECURSIVE reachable(id) AS (SELECT $1::uuid UNION SELECT r.prerequisite_version_id FROM academy_prerequisites r JOIN reachable x ON r.version_id=x.id) SELECT EXISTS(SELECT 1 FROM reachable WHERE id=$2::uuid)`, change.PrerequisiteVersionID, version).Scan(&cycle)
		if err != nil {
			return empty, err
		}
		if cycle {
			return empty, academy.ErrConflict
		}
		_, err = tx.ExecContext(ctx, "INSERT INTO academy_prerequisites(version_id,prerequisite_version_id) VALUES($1::uuid,$2::uuid)", version, change.PrerequisiteVersionID)
	} else {
		if !exists {
			return empty, academy.ErrConflict
		}
		_, err = tx.ExecContext(ctx, "DELETE FROM academy_prerequisites WHERE version_id=$1::uuid AND prerequisite_version_id=$2::uuid", version, change.PrerequisiteVersionID)
	}
	if err != nil {
		return empty, err
	}
	if err = academyEvent(ctx, tx, actor, "academy/version/"+version, "academy.prerequisite.changed", map[string]string{"version_id": version, "prerequisite_version_id": change.PrerequisiteVersionID, "action": change.Action}); err != nil {
		return empty, err
	}
	out, err := authorPrerequisiteView(ctx, tx, actor, version, "", false)
	if err != nil {
		return empty, err
	}
	return out, tx.Commit()
}
