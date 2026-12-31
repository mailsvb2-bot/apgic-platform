package runtimepostgres

import (
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/academy"
)

const academyLearnerCohortVisible = `(h.starts_at>statement_timestamp() AND (h.enrollment_closes_at IS NULL OR h.enrollment_closes_at>statement_timestamp()) OR EXISTS(SELECT 1 FROM academy_cohort_memberships m WHERE m.cohort_id=h.id AND m.enrollment_id=$1::uuid))`

// Legacy clients receive the same bounded first page. Existing membership is
// never hidden by historical groups in which the learner did not enroll.
func (c *Checker) AcademyLearnerCohorts(actor, enrollmentID string) ([]academy.Cohort, error) {
	page, err := c.AcademyLearnerCohortPage(actor, enrollmentID, "", "", 100)
	return page.Cohorts, err
}

// One repeatable snapshot binds the selected entitlement, current account,
// cursor and exact group to the canonical enrollment/course version.
func (c *Checker) AcademyLearnerCohortPage(actor, enrollmentID, cursor, selected string, limit int) (academy.LearnerCohortPage, error) {
	out := academy.LearnerCohortPage{IdentityID: actor, EnrollmentID: enrollmentID, Cohorts: []academy.Cohort{}}
	if c == nil || c.db == nil {
		return out, academy.ErrUnavailable
	}
	if !academyMediaUUID(actor) || !academyMediaUUID(enrollmentID) || limit < 1 || limit > 100 || selected != "" && !academyMediaUUID(selected) || cursor != "" && selected != "" {
		return out, academy.ErrInvalid
	}
	if cursor != "" {
		enrollment, bound, ok := strings.Cut(cursor, ".")
		if !ok || enrollment != enrollmentID || !academyMediaUUID(bound) {
			return out, academy.ErrNotFound
		}
		cursor = bound
	}
	ctx, cancel := academyContext()
	defer cancel()
	tx, err := c.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	var state string
	var allowed bool
	err = tx.QueryRowContext(ctx, `SELECT e.version_id::text,e.state,academy_entitlement_is_active(e.entitlement_id)
 FROM academy_enrollments e WHERE e.id=$1::uuid AND e.identity_id=$2::uuid
 AND NOT apgic_account_restricted(e.identity_id) AND NOT EXISTS(SELECT 1 FROM delete_account_requests d WHERE d.identity_id=e.identity_id AND d.state<>'REQUESTED')`, enrollmentID, actor).Scan(&out.VersionID, &state, &allowed)
	if errors.Is(err, sql.ErrNoRows) {
		return out, academy.ErrNotFound
	}
	if err != nil {
		return out, err
	}
	if !allowed || (state != "ACTIVE" && state != "COMPLETED") {
		return out, academy.ErrEntitlement
	}
	if cursor != "" {
		var exists bool
		err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM academy_cohorts h WHERE h.id=$1::uuid AND h.version_id=$2::uuid)`, cursor, out.VersionID).Scan(&exists)
		if err != nil {
			return out, err
		}
		if !exists {
			return out, academy.ErrNotFound
		}
	}
	// Expose only unmet versioned course metadata for this exact enrollment.
	// Use precisely the same historical completion predicate as the join owner.
	prerequisiteRows, err := tx.QueryContext(ctx, `SELECT c.id::text,v.id::text,
 CASE WHEN v.state='PUBLISHED' THEN COALESCE(NULLIF(v.title_snapshot,''),c.title) ELSE 'Недоступный курс' END,v.version_no
 FROM academy_prerequisites r JOIN academy_course_versions v ON v.id=r.prerequisite_version_id
 JOIN academy_courses c ON c.id=v.course_id
 WHERE r.version_id=$1::uuid AND NOT EXISTS(SELECT 1 FROM academy_enrollments prior
 WHERE prior.identity_id=$2::uuid AND prior.version_id=r.prerequisite_version_id AND prior.state='COMPLETED') ORDER BY v.id`, out.VersionID, actor)
	if err != nil {
		return out, err
	}
	unmet, err := scanPrerequisites(prerequisiteRows)
	if err != nil {
		return out, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT h.id::text,h.version_id::text,h.title,COALESCE(h.capacity,0),
 (SELECT count(*) FROM academy_cohort_memberships m WHERE m.cohort_id=h.id),h.starts_at,h.enrollment_closes_at,
 EXISTS(SELECT 1 FROM academy_cohort_memberships m WHERE m.cohort_id=h.id AND m.enrollment_id=$1::uuid),
 EXISTS(SELECT 1 FROM academy_cohort_memberships m WHERE m.enrollment_id=$1::uuid AND m.cohort_id<>h.id),
 NOT EXISTS(SELECT 1 FROM academy_prerequisites p WHERE p.version_id=h.version_id AND NOT EXISTS(SELECT 1 FROM academy_enrollments prior WHERE prior.identity_id=$6::uuid AND prior.version_id=p.prerequisite_version_id AND prior.state='COMPLETED'))
 FROM academy_cohorts h WHERE h.version_id=$2::uuid AND
 ((NULLIF($3,'') IS NOT NULL AND h.id=NULLIF($3,'')::uuid) OR (NULLIF($3,'') IS NULL AND `+academyLearnerCohortVisible+`))
 AND (NULLIF($4,'') IS NULL OR (COALESCE(h.starts_at,'infinity'::timestamptz),h.id) >
 (SELECT COALESCE(a.starts_at,'infinity'::timestamptz),a.id FROM academy_cohorts a WHERE a.id=NULLIF($4,'')::uuid))
 ORDER BY COALESCE(h.starts_at,'infinity'::timestamptz),h.id LIMIT $5`, enrollmentID, out.VersionID, selected, cursor, limit+1, actor)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var item academy.Cohort
		var starts, closes sql.NullTime
		var otherMembership, prerequisitesComplete bool
		if err = rows.Scan(&item.ID, &item.VersionID, &item.Label, &item.Capacity, &item.Members, &starts, &closes, &item.IsMember, &otherMembership, &prerequisitesComplete); err != nil {
			return out, err
		}
		if starts.Valid {
			item.StartsAt = &starts.Time
		}
		if closes.Valid {
			item.EnrollmentClosesAt = &closes.Time
		}
		canJoin := state == "ACTIVE" && !item.IsMember && !otherMembership && academy.AuthorizeCohortAdmission(academy.CohortPolicy{Capacity: item.Capacity, Enrolled: item.Members, StartsAt: starts.Time, EnrollmentClosesAt: closes.Time, PrerequisitesRequired: !prerequisitesComplete}, academy.CohortAdmissionFacts{Now: time.Now().UTC(), EntitlementActive: allowed, PrerequisitesComplete: prerequisitesComplete}) == nil
		item.CanJoin = &canJoin
		if !prerequisitesComplete {
			item.UnmetPrerequisites = unmet
		}
		out.Cohorts = append(out.Cohorts, item)
	}
	if err = rows.Err(); err != nil {
		return out, err
	}
	rows.Close()
	if selected != "" && len(out.Cohorts) != 1 {
		return out, academy.ErrNotFound
	}
	if len(out.Cohorts) > limit {
		out.NextCursor = enrollmentID + "." + out.Cohorts[limit-1].ID
		out.Cohorts = out.Cohorts[:limit]
	}
	if err = tx.Commit(); err != nil {
		return out, err
	}
	return out, nil
}
