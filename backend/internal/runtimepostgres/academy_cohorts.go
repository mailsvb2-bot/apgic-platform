package runtimepostgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/academy"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/persistentid"
)

type AcademyCohort = academy.Cohort

func (c *Checker) AcademyListCohorts(actor string) ([]AcademyCohort, error) {
	if c == nil || c.db == nil {
		return nil, academy.ErrUnavailable
	}
	ctx, cancel := context.WithTimeout(context.Background(), academyTimeout)
	defer cancel()
	rows, err := c.db.QueryContext(ctx, `SELECT h.id::text,h.version_id::text,h.title,COALESCE(h.capacity,0),
  (SELECT count(*) FROM academy_cohort_memberships m WHERE m.cohort_id=h.id),
  h.starts_at,h.enrollment_closes_at
  FROM academy_cohorts h JOIN academy_course_versions v ON v.id=h.version_id
  JOIN academy_courses c ON c.id=v.course_id
  WHERE c.author_id=$1::uuid AND NOT apgic_account_restricted(c.author_id)
 AND NOT EXISTS(SELECT 1 FROM delete_account_requests d WHERE d.identity_id=c.author_id AND d.state<>'REQUESTED') ORDER BY h.starts_at,h.id`, actor)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []AcademyCohort{}
	for rows.Next() {
		var x AcademyCohort
		var starts, closes sql.NullTime
		if err = rows.Scan(&x.ID, &x.VersionID, &x.Label, &x.Capacity, &x.Members, &starts, &closes); err != nil {
			return nil, err
		}
		if starts.Valid {
			x.StartsAt = &starts.Time
		}
		if closes.Valid {
			x.EnrollmentClosesAt = &closes.Time
		}
		result = append(result, x)
	}
	return result, rows.Err()
}

func (c *Checker) AcademyCreateCohort(actor, versionID, label string, capacity int, startsAt, enrollmentClosesAt *time.Time) (AcademyCohort, error) {
	return c.AcademyCreateCohortWithRequest(actor, versionID, label, capacity, startsAt, enrollmentClosesAt, "")
}

const authorCohortReadSQL = `SELECT h.id::text,h.version_id::text,h.title,COALESCE(h.capacity,0),
 (SELECT count(*) FROM academy_cohort_memberships m WHERE m.cohort_id=h.id),h.starts_at,h.enrollment_closes_at
 FROM academy_cohorts h JOIN academy_course_versions v ON v.id=h.version_id
 JOIN academy_courses c ON c.id=v.course_id
 WHERE c.author_id=$1::uuid AND h.id=$2::uuid
 AND NOT apgic_account_restricted(c.author_id)
 AND NOT EXISTS(SELECT 1 FROM delete_account_requests d WHERE d.identity_id=c.author_id AND d.state<>'REQUESTED')`

func scanAuthorCohort(row interface{ Scan(...any) error }) (AcademyCohort, error) {
	var item AcademyCohort
	var starts, closes sql.NullTime
	err := row.Scan(&item.ID, &item.VersionID, &item.Label, &item.Capacity, &item.Members, &starts, &closes)
	if starts.Valid {
		item.StartsAt = &starts.Time
	}
	if closes.Valid {
		item.EnrollmentClosesAt = &closes.Time
	}
	return item, err
}
func authorCohortRequestID(actor, requestID string) (string, error) {
	if !academyMediaUUID(actor) || !academyMediaUUID(requestID) {
		return "", academy.ErrInvalid
	}
	return persistentid.FromRef("academy/author-cohort/"+strings.ToLower(actor), strings.ToLower(requestID))
}
func (c *Checker) AcademyReadAuthorCohortRequest(actor, versionID, requestID string) (AcademyCohort, error) {
	if c == nil || c.db == nil {
		return AcademyCohort{}, academy.ErrUnavailable
	}
	id, err := authorCohortRequestID(actor, requestID)
	if err != nil || !academyMediaUUID(versionID) {
		return AcademyCohort{}, academy.ErrInvalid
	}
	ctx, cancel := academyContext()
	defer cancel()
	item, err := scanAuthorCohort(c.db.QueryRowContext(ctx, authorCohortReadSQL+" AND h.version_id=$3::uuid", actor, id, versionID))
	if errors.Is(err, sql.ErrNoRows) {
		return AcademyCohort{}, academy.ErrNotFound
	}
	return item, err
}
func sameCohortTime(a, b *time.Time) bool {
	return a == nil && b == nil || a != nil && b != nil && a.Equal(*b)
}

// Keep the deterministic operation identity in the existing cohort primary key.
// Concurrent retries serialize; a changed payload never creates a second group.
func (c *Checker) AcademyCreateCohortWithRequest(actor, versionID, label string, capacity int, startsAt, enrollmentClosesAt *time.Time, requestID string) (AcademyCohort, error) {
	label = strings.TrimSpace(label)
	if !academyMediaUUID(actor) || !academyMediaUUID(versionID) || len(label) < 1 || len(label) > 160 || capacity < 1 || capacity > 100000 {
		return AcademyCohort{}, academy.ErrInvalid
	}
	ctx, cancel, tx, err := academyBegin(c)
	defer cancel()
	if err != nil {
		return AcademyCohort{}, err
	}
	defer tx.Rollback()
	var state string
	err = tx.QueryRowContext(ctx, `SELECT v.state FROM academy_course_versions v
 JOIN academy_courses c ON c.id=v.course_id WHERE v.id=$1::uuid AND c.author_id=$2::uuid
 AND NOT apgic_account_restricted(c.author_id)
 AND NOT EXISTS(SELECT 1 FROM delete_account_requests d WHERE d.identity_id=c.author_id AND d.state<>'REQUESTED') FOR SHARE OF v`, versionID, actor).Scan(&state)
	if errors.Is(err, sql.ErrNoRows) {
		return AcademyCohort{}, academy.ErrNotFound
	}
	if err != nil {
		return AcademyCohort{}, err
	}
	var id string
	if requestID != "" {
		if startsAt == nil || startsAt.Nanosecond()%1000 != 0 || (enrollmentClosesAt != nil && enrollmentClosesAt.Nanosecond()%1000 != 0) {
			return AcademyCohort{}, academy.ErrInvalid
		}
		id, err = authorCohortRequestID(actor, requestID)
		if err != nil {
			return AcademyCohort{}, err
		}
		if _, err = tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1,0))", "academy/cohort/"+id); err != nil {
			return AcademyCohort{}, err
		}
		existing, e := scanAuthorCohort(tx.QueryRowContext(ctx, authorCohortReadSQL, actor, id))
		if e == nil {
			if existing.VersionID != versionID || existing.Label != label || existing.Capacity != capacity || !sameCohortTime(existing.StartsAt, startsAt) || !sameCohortTime(existing.EnrollmentClosesAt, enrollmentClosesAt) {
				return AcademyCohort{}, academy.ErrConflict
			}
			if e = tx.Commit(); e != nil {
				return AcademyCohort{}, e
			}
			return existing, nil
		}
		if !errors.Is(e, sql.ErrNoRows) {
			return AcademyCohort{}, e
		}
	}
	if state != "PUBLISHED" {
		return AcademyCohort{}, academy.ErrState
	}
	if startsAt == nil || !startsAt.After(time.Now().UTC()) || (enrollmentClosesAt != nil && (enrollmentClosesAt.After(*startsAt) || !enrollmentClosesAt.After(time.Now().UTC()))) {
		return AcademyCohort{}, academy.ErrInvalid
	}
	if id == "" {
		id, err = academyID()
		if err != nil {
			return AcademyCohort{}, err
		}
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO academy_cohorts(id,version_id,title,capacity,starts_at,enrollment_closes_at)
 VALUES($1::uuid,$2::uuid,$3,$4,$5,$6)`, id, versionID, label, capacity, startsAt, enrollmentClosesAt)
	if err != nil {
		return AcademyCohort{}, fmt.Errorf("create academy cohort: %w", err)
	}
	if err = academyEvent(ctx, tx, actor, "academy/cohort/"+id, "academy.cohort.created", map[string]any{"version_id": versionID, "capacity": capacity}); err != nil {
		return AcademyCohort{}, err
	}
	if err = tx.Commit(); err != nil {
		return AcademyCohort{}, err
	}
	return AcademyCohort{ID: id, VersionID: versionID, Label: label, Capacity: capacity, StartsAt: startsAt, EnrollmentClosesAt: enrollmentClosesAt}, nil
}

func (c *Checker) AcademyJoinCohort(actor, cohortID, enrollmentID string) error {
	if actor == "" || cohortID == "" || enrollmentID == "" {
		return academy.ErrInvalid
	}
	ctx, cancel, tx, err := academyBegin(c)
	defer cancel()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	// Lock the canonical cohort row for capacity and schedule decisions.
	// The SQL trigger independently enforces these invariants on direct writes.
	var state string
	var entitlementActive, memberAlready, otherMembership, prerequisitesComplete bool
	var capacity sql.NullInt64
	var startsAt time.Time
	var closesAt sql.NullTime
	var members int
	err = tx.QueryRowContext(ctx, `SELECT e.state, academy_entitlement_is_active(e.entitlement_id),
 h.capacity, h.starts_at, h.enrollment_closes_at,
 (SELECT count(*) FROM academy_cohort_memberships m WHERE m.cohort_id=h.id),
 EXISTS(SELECT 1 FROM academy_cohort_memberships m WHERE m.cohort_id=h.id AND m.enrollment_id=e.id),
 EXISTS(SELECT 1 FROM academy_cohort_memberships m WHERE m.enrollment_id=e.id AND m.cohort_id<>h.id),
 NOT EXISTS(SELECT 1 FROM academy_prerequisites p WHERE p.version_id=h.version_id
   AND NOT EXISTS(SELECT 1 FROM academy_enrollments prior
     WHERE prior.identity_id=e.identity_id AND prior.version_id=p.prerequisite_version_id
       AND prior.state='COMPLETED'))
 FROM academy_cohorts h
 JOIN academy_enrollments e ON e.version_id=h.version_id
 WHERE h.id=$1::uuid AND e.id=$2::uuid AND e.identity_id=$3::uuid
 AND NOT apgic_account_restricted(e.identity_id) AND NOT EXISTS(SELECT 1 FROM delete_account_requests d WHERE d.identity_id=e.identity_id AND d.state<>'REQUESTED')
 FOR UPDATE OF h,e`, cohortID, enrollmentID, actor).Scan(
		&state, &entitlementActive, &capacity, &startsAt, &closesAt,
		&members, &memberAlready, &otherMembership, &prerequisitesComplete)
	if errors.Is(err, sql.ErrNoRows) {
		return academy.ErrEntitlement
	}
	if err != nil {
		return err
	}
	if state != "ACTIVE" || !entitlementActive {
		return academy.ErrEntitlement
	}
	if memberAlready {
		return tx.Commit()
	}
	if otherMembership {
		return academy.ErrConflict
	}
	policy := academy.CohortPolicy{
		Enrolled:              members,
		StartsAt:              startsAt,
		PrerequisitesRequired: !prerequisitesComplete,
	}
	if capacity.Valid {
		policy.Capacity = int(capacity.Int64)
	}
	if closesAt.Valid {
		policy.EnrollmentClosesAt = closesAt.Time
	}
	if err = academy.AuthorizeCohortAdmission(policy, academy.CohortAdmissionFacts{
		Now: time.Now().UTC(), EntitlementActive: entitlementActive,
		PrerequisitesComplete: prerequisitesComplete,
	}); err != nil {
		return academy.ErrState
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO academy_cohort_memberships(cohort_id,enrollment_id)
 VALUES($1::uuid,$2::uuid)`, cohortID, enrollmentID)
	if err != nil {
		return fmt.Errorf("academy cohort admission: %w", err)
	}
	if err = academyEvent(ctx, tx, actor, "academy/cohort/"+cohortID,
		"academy.cohort.joined", map[string]string{"enrollment_id": enrollmentID}); err != nil {
		return err
	}
	return tx.Commit()
}
