package runtimepostgres

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/academy"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/persistentid"
)

const academyTimeout = 5 * time.Second

// These SQL predicates are shared by learner readback and mutation preflight.
// PostgreSQL's immutable published schedules and insertion triggers remain the
// final authority at the actual write boundary (including deadline races).
const academyScheduleOpenSQL = `(sc.release_at IS NULL OR now()>=sc.release_at)
 AND (sc.deadline_at IS NULL OR now()<sc.deadline_at)`
const academyAssessmentOpenSQL = `(` + academyScheduleOpenSQL + `
 AND (l.kind<>'ASSESSMENT' OR limits.submission_deadline IS NULL
      OR now()<limits.submission_deadline))`

func academyID() (string, error) { return persistentid.New() }
func academyToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}
func academyContext() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), academyTimeout)
}

func academyEvent(ctx context.Context, tx *sql.Tx, actor, resource, eventType string, payload any) error {
	id, err := academyID()
	if err != nil {
		return err
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	// The common event spine must observe a non-null, strictly ordered version.
	// Lock the aggregate for the whole transaction before assigning its next
	// sequence; multiple lesson submissions can otherwise race each other.
	if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 7319))`, resource); err != nil {
		return fmt.Errorf("academy outbox ordering lock: %w", err)
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO outbox_events
 (event_id,event_type,schema_version,aggregate_ref,aggregate_version,correlation_id,idempotency_key,occurred_at,producer,payload)
 VALUES ($1::uuid,$2,'academy-event-v1',$3,
 (SELECT COALESCE(MAX(aggregate_version),0)+1 FROM outbox_events WHERE aggregate_ref=$3),
 $1,$2||'/'||$3||'/'||$1::text,now(),'apgic-academy',$4::jsonb)`,
		id, eventType, resource, string(raw))
	if err != nil {
		return fmt.Errorf("academy outbox: %w", err)
	}
	// A bounded event contains only identity references and state, never lesson content.
	return nil
}
func academyBegin(c *Checker) (context.Context, context.CancelFunc, *sql.Tx, error) {
	ctx, cancel := academyContext()
	if c == nil || c.db == nil {
		return ctx, cancel, nil, academy.ErrUnavailable
	}
	tx, err := c.db.BeginTx(ctx, nil)
	return ctx, cancel, tx, err
}
func academyAuthor(ctx context.Context, tx *sql.Tx, actor, courseID string) (bool, error) {
	var author string
	err := tx.QueryRowContext(ctx, `SELECT author_id::text FROM academy_courses WHERE id=$1::uuid FOR UPDATE`, courseID).Scan(&author)
	if errors.Is(err, sql.ErrNoRows) {
		return false, academy.ErrNotFound
	}
	return author == actor, err
}

// academyOwnedProduct proves the canonical Commerce owner without requiring the
// underlying product to be offered for sale. Publication does not mutate Commerce.
func academyOwnedProduct(ctx context.Context, tx *sql.Tx, actor, productID string) (bool, error) {
	var active bool
	if err := tx.QueryRowContext(ctx, `SELECT apgic_lock_product_author_scope($1::uuid)`, productID).Scan(&active); err != nil || !active {
		return false, err
	}
	var allowed bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(
 SELECT 1 FROM products p WHERE p.id=$2::uuid AND
 ((p.owner_type='IDENTITY' AND p.owner_id=$1::uuid)
 OR (p.owner_type='ORGANIZATION' AND EXISTS (
 SELECT 1 FROM organization_ownerships o
 JOIN organizations org ON org.id=o.organization_id AND org.status='ACTIVE'
 JOIN organization_memberships m
 ON m.organization_id=o.organization_id AND m.identity_id=o.identity_id
 WHERE o.organization_id=p.owner_id AND o.identity_id=$1::uuid
 AND o.status='ACTIVE' AND m.status='ACTIVE'
 AND NOT apgic_account_restricted(o.identity_id)
 AND NOT EXISTS(SELECT 1 FROM delete_account_requests d WHERE d.identity_id=o.identity_id AND d.state<>'REQUESTED')
 ))))`, actor, productID).Scan(&allowed)
	return allowed, err
}

func academyPublishedProductOwner(ctx context.Context, tx *sql.Tx, actor, productID string) (bool, error) {
	var active bool
	if err := tx.QueryRowContext(ctx, `SELECT apgic_lock_product_author_scope($1::uuid)`, productID).Scan(&active); err != nil || !active {
		return false, err
	}
	var allowed bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(
 SELECT 1 FROM products p WHERE p.id=$2::uuid AND `+academyPublishedProductEligibility+`
 )`, actor, productID).Scan(&allowed)
	return allowed, err
}
func (c *Checker) AcademyCreateCourse(actor string, input academy.Course) (academy.Course, error) {
	input.Title = strings.TrimSpace(input.Title)
	if actor == "" || !academy.ValidCourseTitle(input.Title) || input.ProductID == "" {
		return academy.Course{}, academy.ErrInvalid
	}
	ctx, cancel, tx, err := academyBegin(c)
	defer cancel()
	if err != nil {
		return academy.Course{}, err
	}
	defer tx.Rollback()
	// Serialize retries by canonical UUID, not by caller-supplied spelling.
	// PostgreSQL accepts uppercase and alternate UUID representations for the
	// same Commerce product; those must never acquire different locks.
	if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('academy/course/product/' || ($1::uuid)::text, 84173))`, input.ProductID); err != nil {
		return academy.Course{}, err
	}
	owner, err := academyPublishedProductOwner(ctx, tx, actor, input.ProductID)
	if err != nil {
		return academy.Course{}, err
	}
	if !owner {
		return academy.Course{}, academy.ErrDenied
	}
	// Reuse the original course after an uncertain HTTP response. Never create
	// a second course or replay academy.course.created for the same product.
	var existing academy.Course
	err = tx.QueryRowContext(ctx, `SELECT c.id::text,c.product_id::text,c.author_id::text,
	 c.title,c.description,c.state,v.id::text,v.version_no
	 FROM academy_courses c
	 JOIN LATERAL (SELECT id,version_no FROM academy_course_versions
	 WHERE course_id=c.id ORDER BY version_no DESC LIMIT 1) v ON true
	 WHERE c.product_id=$1::uuid`, input.ProductID).Scan(
		&existing.ID, &existing.ProductID, &existing.AuthorID, &existing.Title,
		&existing.Description, &existing.State, &existing.VersionID, &existing.VersionNo)
	if err == nil {
		if existing.AuthorID != actor {
			return academy.Course{}, academy.ErrDenied
		}
		if existing.Title != input.Title || existing.Description != input.Description {
			return academy.Course{}, academy.ErrConflict
		}
		return existing, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return academy.Course{}, err
	}
	courseID, err := academyID()
	if err != nil {
		return academy.Course{}, err
	}
	versionID, err := academyID()
	if err != nil {
		return academy.Course{}, err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO academy_courses(id,product_id,author_id,title,description)
 VALUES($1::uuid,$2::uuid,$3::uuid,$4,$5)`, courseID, input.ProductID, actor, input.Title, input.Description)
	if err != nil {
		return academy.Course{}, fmt.Errorf("create academy course: %w", err)
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO academy_course_versions(id,course_id,version_no)
 VALUES($1::uuid,$2::uuid,1)`, versionID, courseID)
	if err != nil {
		return academy.Course{}, err
	}
	if err = academyEvent(ctx, tx, actor, "academy/course/"+courseID, "academy.course.created", map[string]string{"author_id": actor, "version_id": versionID}); err != nil {
		return academy.Course{}, err
	}
	if err = tx.Commit(); err != nil {
		return academy.Course{}, err
	}
	return academy.Course{ID: courseID, ProductID: input.ProductID, Title: input.Title, Description: input.Description, AuthorID: actor, State: "DRAFT", VersionID: versionID, VersionNo: 1}, nil
}
func (c *Checker) AcademyNewVersion(actor, courseID string) (academy.Course, error) {
	return c.academyNewVersion(actor, courseID, "")
}

// AcademyNewVersionFrom binds the existing version owner to the exact
// published version seen by the author. The course row lock serializes
// publication, draft creation and the source comparison.
func (c *Checker) AcademyNewVersionFrom(actor, courseID, sourceVersionID string) (academy.Course, error) {
	if !academyMediaUUID(sourceVersionID) {
		return academy.Course{}, academy.ErrInvalid
	}
	return c.academyNewVersion(actor, courseID, sourceVersionID)
}
func (c *Checker) academyNewVersion(actor, courseID, sourceVersionID string) (academy.Course, error) {
	ctx, cancel, tx, err := academyBegin(c)
	defer cancel()
	if err != nil {
		return academy.Course{}, err
	}
	defer tx.Rollback()
	owner, err := academyAuthor(ctx, tx, actor, courseID)
	if err != nil {
		return academy.Course{}, err
	}
	if !owner {
		return academy.Course{}, academy.ErrDenied
	}
	if sourceVersionID != "" {
		var latestVersionID, versionState, courseState string
		err = tx.QueryRowContext(ctx, `SELECT v.id::text,v.state,c.state FROM academy_course_versions v
 JOIN academy_courses c ON c.id=v.course_id WHERE c.id=$1::uuid ORDER BY v.version_no DESC LIMIT 1`, courseID).Scan(&latestVersionID, &versionState, &courseState)
		if errors.Is(err, sql.ErrNoRows) {
			return academy.Course{}, academy.ErrConflict
		}
		if err != nil {
			return academy.Course{}, err
		}
		if latestVersionID != sourceVersionID || versionState != "PUBLISHED" || courseState != "PUBLISHED" {
			return academy.Course{}, academy.ErrConflict
		}
	}
	var draftExists bool
	err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM academy_course_versions WHERE course_id=$1::uuid AND state='DRAFT')`, courseID).Scan(&draftExists)
	if err != nil {
		return academy.Course{}, err
	}
	if draftExists {
		return academy.Course{}, academy.ErrState
	}
	var no int
	err = tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(version_no),0)+1 FROM academy_course_versions WHERE course_id=$1::uuid`, courseID).Scan(&no)
	if err != nil {
		return academy.Course{}, err
	}
	id, err := academyID()
	if err != nil {
		return academy.Course{}, err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO academy_course_versions(id,course_id,version_no) VALUES($1::uuid,$2::uuid,$3)`, id, courseID, no)
	if err != nil {
		return academy.Course{}, err
	}
	if err = academyEvent(ctx, tx, actor, "academy/course/"+courseID, "academy.version.drafted", map[string]any{"version_id": id, "version_no": no}); err != nil {
		return academy.Course{}, err
	}
	if err = tx.Commit(); err != nil {
		return academy.Course{}, err
	}
	return academy.Course{ID: courseID, VersionID: id, VersionNo: no, State: "DRAFT"}, nil
}
func (c *Checker) AcademyAddModule(actor, courseID, versionID string, m academy.Module) (academy.Module, error) {
	return c.AcademyAddModuleWithRequest(actor, courseID, versionID, m, "")
}
func (c *Checker) AcademyAddModuleWithRequest(actor, courseID, versionID string, m academy.Module, request string) (academy.Module, error) {
	if m.Ordinal < 1 || strings.TrimSpace(m.Title) == "" {
		return academy.Module{}, academy.ErrInvalid
	}
	ctx, cancel, tx, err := academyBegin(c)
	defer cancel()
	if err != nil {
		return academy.Module{}, err
	}
	defer tx.Rollback()
	owner, err := academyAuthor(ctx, tx, actor, courseID)
	if err != nil {
		return academy.Module{}, err
	}
	if !owner {
		return academy.Module{}, academy.ErrDenied
	}
	var state string
	err = tx.QueryRowContext(ctx, `SELECT state FROM academy_course_versions WHERE id=$1::uuid AND course_id=$2::uuid FOR UPDATE`, versionID, courseID).Scan(&state)
	if errors.Is(err, sql.ErrNoRows) {
		return academy.Module{}, academy.ErrNotFound
	}
	if err != nil {
		return academy.Module{}, err
	}
	if state != "DRAFT" {
		return academy.Module{}, academy.ErrState
	}
	id, err := curriculumRequestID(actor, "module", request)
	if err != nil {
		return academy.Module{}, err
	}
	m.Title = strings.TrimSpace(m.Title)
	if request != "" {
		var allowed bool
		if e := tx.QueryRowContext(ctx, `SELECT NOT apgic_account_restricted($1::uuid) AND NOT EXISTS(SELECT 1 FROM delete_account_requests d WHERE d.identity_id=$1::uuid AND d.state<>'REQUESTED')`, actor).Scan(&allowed); e != nil {
			return academy.Module{}, e
		}
		if !allowed {
			return academy.Module{}, academy.ErrDenied
		}
		existing, e := scanCurriculumModule(tx.QueryRowContext(ctx, curriculumModuleSQL+" AND m.id=$4::uuid", actor, courseID, versionID, id))
		if e == nil {
			if existing.Ordinal != m.Ordinal || existing.Title != m.Title {
				return academy.Module{}, academy.ErrConflict
			}
			return existing, tx.Commit()
		}
		if !errors.Is(e, sql.ErrNoRows) {
			return academy.Module{}, e
		}
		var occupied bool
		if e = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM academy_modules WHERE version_id=$1::uuid AND ordinal=$2)`, versionID, m.Ordinal).Scan(&occupied); e != nil {
			return academy.Module{}, e
		}
		if occupied {
			return academy.Module{}, academy.ErrConflict
		}
	}

	result, err := tx.ExecContext(ctx, `INSERT INTO academy_modules(id,version_id,ordinal,title)VALUES($1::uuid,$2::uuid,$3,$4) ON CONFLICT DO NOTHING`, id, versionID, m.Ordinal, strings.TrimSpace(m.Title))
	if err != nil {
		return academy.Module{}, err
	}
	if n, e := result.RowsAffected(); e != nil {
		return academy.Module{}, e
	} else if n != 1 {
		return academy.Module{}, academy.ErrConflict
	}

	if err = academyEvent(ctx, tx, actor, "academy/version/"+versionID, "academy.module.added", map[string]any{"module_id": id, "ordinal": m.Ordinal}); err != nil {
		return academy.Module{}, err
	}
	if err = tx.Commit(); err != nil {
		return academy.Module{}, err
	}
	m.ID = id
	m.VersionID = versionID
	return m, nil
}
func (c *Checker) AcademyAddLesson(actor, courseID, versionID, moduleID string, l academy.Lesson) (academy.Lesson, error) {
	return c.AcademyAddLessonWithRequest(actor, courseID, versionID, moduleID, l, "")
}
func (c *Checker) AcademyAddLessonWithRequest(actor, courseID, versionID, moduleID string, l academy.Lesson, request string) (academy.Lesson, error) {
	if request != "" && l.Kind != academy.Assessment && (l.PassingScore != 0 || l.RubricVersion != "") {
		return academy.Lesson{}, academy.ErrInvalid
	}
	if err := academy.ValidateLesson(l); err != nil {
		return academy.Lesson{}, err
	}
	ctx, cancel, tx, err := academyBegin(c)
	defer cancel()
	if err != nil {
		return academy.Lesson{}, err
	}
	defer tx.Rollback()
	owner, err := academyAuthor(ctx, tx, actor, courseID)
	if err != nil {
		return academy.Lesson{}, err
	}
	if !owner {
		return academy.Lesson{}, academy.ErrDenied
	}
	var state string
	err = tx.QueryRowContext(ctx, `SELECT v.state FROM academy_course_versions v
  JOIN academy_modules m ON m.version_id=v.id
  WHERE m.id=$1::uuid AND v.id=$2::uuid AND v.course_id=$3::uuid FOR UPDATE OF v`, moduleID, versionID, courseID).Scan(&state)
	if errors.Is(err, sql.ErrNoRows) {
		return academy.Lesson{}, academy.ErrNotFound
	}
	if err != nil {
		return academy.Lesson{}, err
	}
	if state != "DRAFT" {
		return academy.Lesson{}, academy.ErrState
	}
	id, err := curriculumRequestID(actor, "lesson", request)
	if err != nil {
		return academy.Lesson{}, err
	}
	l.Title = strings.TrimSpace(l.Title)
	if request != "" {
		var allowed bool
		if e := tx.QueryRowContext(ctx, `SELECT NOT apgic_account_restricted($1::uuid) AND NOT EXISTS(SELECT 1 FROM delete_account_requests d WHERE d.identity_id=$1::uuid AND d.state<>'REQUESTED')`, actor).Scan(&allowed); e != nil {
			return academy.Lesson{}, e
		}
		if !allowed {
			return academy.Lesson{}, academy.ErrDenied
		}
		existing, e := scanCurriculumLesson(tx.QueryRowContext(ctx, curriculumLessonSQL+" AND l.id=$5::uuid", actor, courseID, versionID, moduleID, id))
		if e == nil {
			if !curriculumLessonMatches(existing, l) {
				return academy.Lesson{}, academy.ErrConflict
			}
			return existing, tx.Commit()
		}
		if !errors.Is(e, sql.ErrNoRows) {
			return academy.Lesson{}, e
		}
		var occupied bool
		if e = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM academy_lessons WHERE module_id=$1::uuid AND ordinal=$2)`, moduleID, l.Ordinal).Scan(&occupied); e != nil {
			return academy.Lesson{}, e
		}
		if occupied {
			return academy.Lesson{}, academy.ErrConflict
		}
	}

	result, err := tx.ExecContext(ctx, `INSERT INTO academy_lessons(id,module_id,ordinal,title,kind,body,media_asset_ref)
 VALUES($1::uuid,$2::uuid,$3,$4,$5,$6,NULLIF($7,'')) ON CONFLICT DO NOTHING`, id, moduleID, l.Ordinal, strings.TrimSpace(l.Title), string(l.Kind), l.Body, l.MediaAssetRef)
	if err != nil {
		return academy.Lesson{}, err
	}
	if n, e := result.RowsAffected(); e != nil {
		return academy.Lesson{}, e
	} else if n != 1 {
		return academy.Lesson{}, academy.ErrConflict
	}

	if l.Kind == academy.Assessment {
		_, err = tx.ExecContext(ctx, `INSERT INTO academy_assessments(lesson_id,passing_score,rubric_version)
  VALUES($1::uuid,$2,$3)`, id, l.PassingScore, l.RubricVersion)
		if err != nil {
			return academy.Lesson{}, err
		}
	}
	if err = academyEvent(ctx, tx, actor, "academy/version/"+versionID, "academy.lesson.added", map[string]any{"lesson_id": id, "kind": l.Kind}); err != nil {
		return academy.Lesson{}, err
	}
	if err = tx.Commit(); err != nil {
		return academy.Lesson{}, err
	}
	l.ID = id
	l.ModuleID = moduleID
	return l, nil
}

// AcademyDeclareOriginalRights signs a snapshot of an ORIGINAL-work curriculum.
func (c *Checker) AcademyDeclareOriginalRights(actor, courseID, versionID, provenanceRef string) (academy.OriginalRightsDeclaration, error) {
	provenanceRef = strings.TrimSpace(provenanceRef)
	if provenanceRef == "" {
		return academy.OriginalRightsDeclaration{}, academy.ErrInvalid
	}
	ctx, cancel, tx, err := academyBegin(c)
	defer cancel()
	if err != nil {
		return academy.OriginalRightsDeclaration{}, err
	}
	defer tx.Rollback()
	isAuthor, err := academyAuthor(ctx, tx, actor, courseID)
	if err != nil {
		return academy.OriginalRightsDeclaration{}, err
	}
	if !isAuthor {
		return academy.OriginalRightsDeclaration{}, academy.ErrDenied
	}
	var state, fingerprint string
	err = tx.QueryRowContext(ctx, `SELECT state,academy_curriculum_fingerprint(id)
 FROM academy_course_versions WHERE course_id=$1::uuid AND id=$2::uuid FOR UPDATE`,
		courseID, versionID).Scan(&state, &fingerprint)
	if errors.Is(err, sql.ErrNoRows) {
		return academy.OriginalRightsDeclaration{}, academy.ErrNotFound
	}
	if err != nil {
		return academy.OriginalRightsDeclaration{}, err
	}
	if state != "DRAFT" {
		return academy.OriginalRightsDeclaration{}, academy.ErrState
	}
	// A retry of the signed acknowledgement must return the same immutable
	// evidence, not issue another record or report a misleading 503.
	var existing academy.OriginalRightsDeclaration
	err = tx.QueryRowContext(ctx, `SELECT id::text,provenance_ref,policy_version,attested_at
 FROM academy_original_rights WHERE version_id=$1::uuid
 AND author_id=$2::uuid AND curriculum_sha256=$3`,
		versionID, actor, fingerprint).Scan(&existing.ID, &existing.ProvenanceRef,
		&existing.PolicyVersion, &existing.AttestedAt)
	if err == nil {
		existing.VersionID = versionID
		existing.CurriculumSHA256 = fingerprint
		return existing, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return academy.OriginalRightsDeclaration{}, err
	}
	id, err := academyID()
	if err != nil {
		return academy.OriginalRightsDeclaration{}, err
	}
	var attestedAt time.Time
	err = tx.QueryRowContext(ctx, `INSERT INTO academy_original_rights
 (id,version_id,author_id,rights_basis,provenance_ref,policy_version,curriculum_sha256)
 VALUES ($1::uuid,$2::uuid,$3::uuid,'ORIGINAL_AUTHOR_DECLARATION',$4,
 'academy-original-rights-v1',$5) RETURNING attested_at`,
		id, versionID, actor, provenanceRef, fingerprint).Scan(&attestedAt)
	if err != nil {
		return academy.OriginalRightsDeclaration{}, err
	}
	if err = academyEvent(ctx, tx, actor, "academy/version/"+versionID,
		"academy.original_rights.attested", map[string]string{
			"version_id": versionID, "curriculum_sha256": fingerprint,
		}); err != nil {
		return academy.OriginalRightsDeclaration{}, err
	}
	if err = tx.Commit(); err != nil {
		return academy.OriginalRightsDeclaration{}, err
	}
	return academy.OriginalRightsDeclaration{
		ID: id, VersionID: versionID, CurriculumSHA256: fingerprint,
		PolicyVersion: "academy-original-rights-v1", ProvenanceRef: provenanceRef,
		AttestedAt: attestedAt,
	}, nil
}

func (c *Checker) AcademyPublish(actor, courseID, versionID string) (academy.Course, error) {
	ctx, cancel, tx, err := academyBegin(c)
	defer cancel()
	if err != nil {
		return academy.Course{}, err
	}
	defer tx.Rollback()
	owner, err := academyAuthor(ctx, tx, actor, courseID)
	if err != nil {
		return academy.Course{}, err
	}
	if !owner {
		return academy.Course{}, academy.ErrDenied
	}
	var pID, title, description, state string
	var no int
	err = tx.QueryRowContext(ctx, `SELECT c.product_id::text,c.title,c.description,v.state,v.version_no
 FROM academy_courses c JOIN academy_course_versions v ON v.course_id=c.id
 WHERE c.id=$1::uuid AND v.id=$2::uuid FOR UPDATE OF v`, courseID, versionID).Scan(&pID, &title, &description, &state, &no)
	if errors.Is(err, sql.ErrNoRows) {
		return academy.Course{}, academy.ErrNotFound
	}
	if err != nil {
		return academy.Course{}, err
	}
	if state != "DRAFT" {
		return academy.Course{}, academy.ErrState
	}
	// Publishing is author-owned curriculum release, NOT commercialization.
	// Video readiness is checked at the learner admission/stream boundary.
	// This allows course authoring to finish before any students or sales exist.
	var attested bool
	err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM academy_original_rights
  WHERE version_id=$1::uuid AND author_id=$2::uuid
   AND curriculum_sha256=academy_curriculum_fingerprint($1::uuid))`, versionID, actor).Scan(&attested)
	if err != nil {
		return academy.Course{}, err
	}
	if !attested {
		return academy.Course{}, academy.ErrState
	}
	allowed, err := academyOwnedProduct(ctx, tx, actor, pID)
	if err != nil {
		return academy.Course{}, err
	}
	if !allowed {
		return academy.Course{}, academy.ErrDenied
	}
	result, err := tx.ExecContext(ctx, `UPDATE academy_course_versions SET state='PUBLISHED',published_at=now(),title_snapshot=$2,description_snapshot=$3
 WHERE id=$1::uuid AND state='DRAFT' AND EXISTS (
 SELECT 1 FROM academy_lessons l JOIN academy_modules m ON m.id=l.module_id WHERE m.version_id=$1::uuid)`, versionID, title, description)
	if err != nil {
		return academy.Course{}, err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return academy.Course{}, err
	}
	if n != 1 {
		return academy.Course{}, academy.ErrState
	}
	if _, err = tx.ExecContext(ctx, `UPDATE academy_courses SET state='PUBLISHED' WHERE id=$1::uuid`, courseID); err != nil {
		return academy.Course{}, err
	}
	if err = academyEvent(ctx, tx, actor, "academy/course/"+courseID, "academy.version.published", map[string]any{"version_id": versionID, "version_no": no}); err != nil {
		return academy.Course{}, err
	}
	if err = tx.Commit(); err != nil {
		return academy.Course{}, err
	}
	return academy.Course{ID: courseID, ProductID: pID, Title: title, Description: description, AuthorID: actor, VersionID: versionID, VersionNo: no, State: "PUBLISHED"}, nil
}
func (c *Checker) AcademyCatalog() ([]academy.Course, error) {
	page, err := c.AcademyCatalogPage("", "", 100)
	return page.Courses, err
}
func (c *Checker) AcademyEnroll(actor, courseID string) (academy.Enrollment, error) {
	return c.academyEnroll(actor, courseID, "", "", "", false)
}

// AcademyEnrollPurchased is the existing enrollment owner with an additional
// exact historical-order fence. No free grant or other purchase may substitute.
func (c *Checker) AcademyEnrollPurchased(actor, courseID, orderID, entitlementID string) (academy.Enrollment, error) {
	if !academyMediaUUID(actor) || !academyMediaUUID(courseID) || !academyMediaUUID(orderID) || !academyMediaUUID(entitlementID) {
		return academy.Enrollment{}, academy.ErrInvalid
	}
	return c.academyEnroll(actor, courseID, orderID, entitlementID, "", false)
}

// AcademyReadPurchasedEnrollment reconciles an ambiguous enrollment POST using the
// identical purchase/version admission predicate but never grants or writes.
func (c *Checker) AcademyReadPurchasedEnrollment(actor, courseID, orderID, entitlementID string) (academy.Enrollment, error) {
	if !academyMediaUUID(actor) || !academyMediaUUID(courseID) || !academyMediaUUID(orderID) || !academyMediaUUID(entitlementID) {
		return academy.Enrollment{}, academy.ErrInvalid
	}
	return c.academyEnroll(actor, courseID, orderID, entitlementID, "", true)
}

// AcademyEnrollFree confirms the exact current version selected in the public
// catalog. The original owner still owns grants, enrollment and the outbox.
func (c *Checker) AcademyEnrollFree(actor, courseID, versionID string) (academy.Enrollment, error) {
	if !academyMediaUUID(actor) || !academyMediaUUID(courseID) || !academyMediaUUID(versionID) {
		return academy.Enrollment{}, academy.ErrInvalid
	}
	return c.academyEnroll(actor, courseID, "", "", versionID, false)
}

// AcademyReadFreeEnrollment reads only the existing exact free enrollment,
// including a historical version after a subsequent publication or price change.
func (c *Checker) AcademyReadFreeEnrollment(actor, courseID, versionID string) (academy.Enrollment, error) {
	if !academyMediaUUID(actor) || !academyMediaUUID(courseID) || !academyMediaUUID(versionID) {
		return academy.Enrollment{}, academy.ErrInvalid
	}
	return c.academyEnroll(actor, courseID, "", "", versionID, true)
}
func (c *Checker) academyEnroll(actor, courseID, orderID, expectedEntitlement, expectedVersion string, readOnly bool) (academy.Enrollment, error) {
	if actor == "" {
		return academy.Enrollment{}, academy.ErrDenied
	}
	ctx, cancel := academyContext()
	defer cancel()
	if c == nil || c.db == nil {
		return academy.Enrollment{}, academy.ErrUnavailable
	}
	var options *sql.TxOptions
	if readOnly {
		options = &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead}
	}
	tx, err := c.db.BeginTx(ctx, options)
	if err != nil {
		return academy.Enrollment{}, err
	}
	defer tx.Rollback()
	// Serialize two enroll requests from the same learner and course. On replay,
	// read the already persisted entitlement rather than inventing a new basis.
	if !readOnly {
		if _, err = tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(hashtext($1),hashtext($2))", actor, courseID); err != nil {
			return academy.Enrollment{}, err
		}
	}
	if orderID != "" {
		historical, e := academyHistoricalPurchasedEnrollment(ctx, tx, actor, courseID, orderID, expectedEntitlement, expectedVersion)
		if readOnly || !errors.Is(e, academy.ErrNotFound) {
			return historical, e
		}
		if expectedVersion != "" {
			// A selected newer version is not permission to overwrite or replace an
			// already confirmed original purchase. Explicit historical recovery uses GET.
			if _, e = academyHistoricalPurchasedEnrollment(ctx, tx, actor, courseID, orderID, expectedEntitlement, ""); !errors.Is(e, academy.ErrNotFound) {
				if e == nil || errors.Is(e, academy.ErrConflict) {
					return academy.Enrollment{}, academy.ErrConflict
				}
				return academy.Enrollment{}, e
			}
			if e = academyRequireCurrentPurchasedVersion(ctx, tx, courseID, expectedVersion); e != nil {
				return academy.Enrollment{}, e
			}
		}
	}
	if expectedVersion != "" && orderID == "" {
		// Course publication, offer changes and new-version creation all lock this
		// canonical course row. Read the selected latest version only afterwards.
		var allowed bool
		err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM identities i WHERE id=$1::uuid
 AND NOT apgic_account_restricted(i.id)
 AND NOT EXISTS(SELECT 1 FROM delete_account_requests d WHERE d.identity_id=i.id AND d.state<>'REQUESTED'))`, actor).Scan(&allowed)
		if err != nil {
			return academy.Enrollment{}, err
		}
		if !allowed {
			return academy.Enrollment{}, academy.ErrDenied
		}
		if readOnly {
			// A durable enrollment is the receipt, not the current offer/version.
			// Historical free entitlements remain valid until explicitly revoked.
			var e academy.Enrollment
			var active bool
			err = tx.QueryRowContext(ctx, `SELECT e.id::text,e.entitlement_id::text,e.state,e.enrolled_at,e.completed_at,
 academy_entitlement_is_active(e.entitlement_id)
 FROM academy_enrollments e JOIN academy_course_versions v ON v.id=e.version_id
 JOIN academy_courses c ON c.id=v.course_id
 JOIN store_entitlements t ON t.id=e.entitlement_id AND t.identity_id=e.identity_id
   AND t.product_ref=c.product_id::text AND t.kind='FREE'
 WHERE e.identity_id=$1::uuid AND c.id=$2::uuid AND v.id=$3::uuid`, actor, courseID, expectedVersion).
				Scan(&e.ID, &e.EntitlementID, &e.State, &e.EnrolledAt, &e.CompletedAt, &active)
			if errors.Is(err, sql.ErrNoRows) {
				return academy.Enrollment{}, academy.ErrNotFound
			}
			if err != nil {
				return academy.Enrollment{}, err
			}
			if !active {
				return academy.Enrollment{}, academy.ErrEntitlement
			}
			if e.State != "ACTIVE" && e.State != "COMPLETED" {
				return academy.Enrollment{}, academy.ErrState
			}
			e.CourseID, e.VersionID, e.IdentityID, e.AccessState = courseID, expectedVersion, actor, "ACTIVE"
			return e, nil
		}
		var locked string
		err = tx.QueryRowContext(ctx, `SELECT id::text FROM academy_courses WHERE id=$1::uuid FOR UPDATE`, courseID).Scan(&locked)
		if errors.Is(err, sql.ErrNoRows) {
			return academy.Enrollment{}, academy.ErrNotFound
		}
		if err != nil {
			return academy.Enrollment{}, err
		}
		var latest string
		err = tx.QueryRowContext(ctx, `SELECT id::text FROM academy_course_versions
 WHERE course_id=$1::uuid AND state='PUBLISHED' ORDER BY version_no DESC LIMIT 1`, courseID).Scan(&latest)
		if errors.Is(err, sql.ErrNoRows) {
			return academy.Enrollment{}, academy.ErrConflict
		}
		if err != nil {
			return academy.Enrollment{}, err
		}
		if latest != expectedVersion {
			return academy.Enrollment{}, academy.ErrConflict
		}
	}
	// A published VIDEO curriculum is not automatically cleared for learner
	// delivery. The same admission predicate governs enrollment and discovery.
	if err = academyConfigureLearnerVideoRelease(ctx, tx); err != nil {
		return academy.Enrollment{}, err
	}
	// A free course has an explicit non-cash grant in the SAME entitlement
	// registry used by paid courses. Never manufacture a payment verification.
	if orderID == "" && !readOnly {
		var freeProductID, freeVersionID string
		err = tx.QueryRowContext(ctx, `SELECT c.product_id::text,v.id::text
 FROM academy_courses c
 JOIN commerce_product_access_terms terms ON terms.product_id=c.product_id
 JOIN academy_course_versions v ON v.course_id=c.id AND v.state='PUBLISHED'
 WHERE c.id=$1::uuid AND c.state='PUBLISHED'
 AND terms.access_mode='FREE' AND terms.price_minor=0
 AND apgic_lock_product_scope(c.product_id)
 AND academy_video_learner_delivery_ready(v.id)
 ORDER BY v.version_no DESC LIMIT 1`, courseID).Scan(&freeProductID, &freeVersionID)
		if expectedVersion != "" {
			if errors.Is(err, sql.ErrNoRows) {
				return academy.Enrollment{}, academy.ErrEntitlement
			}
			if err != nil {
				return academy.Enrollment{}, err
			}
			if freeVersionID != expectedVersion {
				return academy.Enrollment{}, academy.ErrConflict
			}
		}
		if err == nil {
			grantID, idErr := academyID()
			if idErr != nil {
				return academy.Enrollment{}, idErr
			}
			_, err = tx.ExecContext(ctx, `INSERT INTO store_entitlements(
 id,identity_id,product_ref,kind,state,verification_id,activated_at,updated_at)
 VALUES($1::uuid,$2::uuid,$3,'FREE','ACTIVE',NULL,now(),now())
 ON CONFLICT(identity_id,product_ref) WHERE kind='FREE' DO NOTHING`,
				grantID, actor, freeProductID)
			if err != nil {
				return academy.Enrollment{}, err
			}
		} else if !errors.Is(err, sql.ErrNoRows) {
			return academy.Enrollment{}, err
		}
	}
	var versionID, entitlementID string
	query := `SELECT v.id::text,t.id::text ` + academyVerifiedEnrollmentFrom + ` AND c.id=$2::uuid`
	args := []any{actor, courseID}
	if expectedVersion != "" && orderID == "" {
		query += ` AND v.id=$3::uuid AND t.kind='FREE' AND terms.access_mode='FREE' AND terms.price_minor=0`
		args = append(args, expectedVersion)
	}
	if orderID != "" {
		// Use the very same canonical bank evidence joins as the order history.
		// Hold the selected entitlement until the enrollment is committed; a
		// concurrent confirmed revocation cannot substitute another entitlement.
		query += ` AND t.id=$4::uuid AND NOT apgic_account_restricted(t.identity_id)
 AND NOT EXISTS(SELECT 1 FROM delete_account_requests d WHERE d.identity_id=t.identity_id AND d.state<>'REQUESTED')
 AND EXISTS(SELECT 1 FROM orders o ` + academyDirectAttemptJoin + academyDirectCaptureJoin + academyDirectRefundJoin + `
 WHERE o.id=$3::uuid AND o.direct_buyer_identity_id=$1::uuid AND o.booking_id IS NULL
 AND o.product_id=c.product_id AND o.offer_ref='academy/course/'||c.id::text
 AND capture.verification_id=t.verification_id AND pa.state='SUCCEEDED'
 AND coalesce(refund.state,'') NOT IN ('REQUESTED','SENT','PENDING','AMBIGUOUS','SUCCEEDED'))`
		args = append(args, orderID, expectedEntitlement)
		if expectedVersion != "" {
			query += ` AND v.id=$5::uuid`
			args = append(args, expectedVersion)
		}
	}
	query += ` ORDER BY v.version_no DESC LIMIT 1`
	if (orderID != "" || expectedVersion != "") && !readOnly {
		query += ` FOR SHARE OF t`
	}
	err = tx.QueryRowContext(ctx, query, args...).Scan(&versionID, &entitlementID)
	if errors.Is(err, sql.ErrNoRows) {
		return academy.Enrollment{}, academy.ErrEntitlement
	}
	if err != nil {
		return academy.Enrollment{}, err
	}
	var e academy.Enrollment
	var boundAccessActive bool
	enrollmentQuery := `SELECT id::text,state,enrolled_at,completed_at,entitlement_id::text,
 academy_entitlement_is_active(entitlement_id)
 FROM academy_enrollments WHERE identity_id=$1::uuid AND version_id=$2::uuid`
	if !readOnly {
		enrollmentQuery += ` FOR UPDATE`
	}
	err = tx.QueryRowContext(ctx, enrollmentQuery, actor, versionID).Scan(&e.ID, &e.State, &e.EnrolledAt, &e.CompletedAt, &e.EntitlementID, &boundAccessActive)
	if err == nil {
		// An independently verified newer purchase cannot silently reactivate
		// an immutable historical enrollment bound to a refunded purchase.
		// A future repurchase policy must preserve both purchase evidences.
		if !boundAccessActive || (expectedEntitlement != "" && e.EntitlementID != expectedEntitlement) || (expectedVersion != "" && e.EntitlementID != entitlementID) {
			return academy.Enrollment{}, academy.ErrEntitlement
		}
		if e.State != "ACTIVE" && e.State != "COMPLETED" {
			return academy.Enrollment{}, academy.ErrState
		}
		e.VersionID = versionID
		e.CourseID = courseID
		e.IdentityID = actor
		e.AccessState = "ACTIVE"
		return e, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return academy.Enrollment{}, err
	}
	if readOnly {
		return academy.Enrollment{}, academy.ErrNotFound
	}
	id, err := academyID()
	if err != nil {
		return academy.Enrollment{}, err
	}
	err = tx.QueryRowContext(ctx, `INSERT INTO academy_enrollments(id,identity_id,version_id,entitlement_id)
 VALUES($1::uuid,$2::uuid,$3::uuid,$4::uuid) RETURNING enrolled_at`, id, actor, versionID, entitlementID).Scan(&e.EnrolledAt)
	if err != nil {
		return academy.Enrollment{}, err
	}
	if err = academyEvent(ctx, tx, actor, "academy/enrollment/"+id, "academy.enrollment.created", map[string]string{"version_id": versionID}); err != nil {
		return academy.Enrollment{}, err
	}
	if err = tx.Commit(); err != nil {
		return academy.Enrollment{}, err
	}
	e.ID = id
	e.CourseID = courseID
	e.IdentityID = actor
	e.VersionID = versionID
	e.EntitlementID = entitlementID
	e.State = "ACTIVE"
	e.AccessState = "ACTIVE"
	return e, nil
}
func (c *Checker) AcademyLearning(actor, enrollmentID string) ([]academy.Lesson, error) {
	if c == nil || c.db == nil {
		return nil, academy.ErrUnavailable
	}
	ctx, cancel := academyContext()
	defer cancel()
	rows, err := c.db.QueryContext(ctx, `SELECT l.id::text,l.module_id::text,l.ordinal,l.title,l.kind,
 CASE WHEN availability.allowed THEN l.body ELSE '' END,
 CASE WHEN availability.allowed THEN COALESCE(l.media_asset_ref,'') ELSE '' END,
 COALESCE(a.passing_score,0),COALESCE(a.rubric_version,''),
 (p.enrollment_id IS NOT NULL), availability.allowed
 FROM academy_enrollments e JOIN store_entitlements t ON t.id=e.entitlement_id
 JOIN academy_modules m ON m.version_id=e.version_id
 JOIN academy_lessons l ON l.module_id=m.id
 LEFT JOIN academy_assessments a ON a.lesson_id=l.id
 LEFT JOIN academy_lesson_schedules sc ON sc.lesson_id=l.id
 LEFT JOIN academy_assessment_limits limits ON limits.lesson_id=l.id
 LEFT JOIN academy_progress p ON p.enrollment_id=e.id AND p.lesson_id=l.id
 CROSS JOIN LATERAL (SELECT (`+academyAssessmentOpenSQL+`) AS allowed) availability
 WHERE e.id=$1::uuid AND e.identity_id=$2::uuid
 AND e.state IN ('ACTIVE','COMPLETED') AND academy_entitlement_is_active(t.id)
 ORDER BY m.ordinal,l.ordinal`, enrollmentID, actor)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	lessons := []academy.Lesson{}
	for rows.Next() {
		var l academy.Lesson
		if err = rows.Scan(&l.ID, &l.ModuleID, &l.Ordinal, &l.Title, &l.Kind, &l.Body, &l.MediaAssetRef, &l.PassingScore, &l.RubricVersion, &l.Completed, &l.Available); err != nil {
			return nil, err
		}
		// VIDEO references are opaque media asset identifiers, never signed delivery grants.
		lessons = append(lessons, l)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	if len(lessons) == 0 {
		return nil, academy.ErrEntitlement
	}
	return lessons, nil
}
func (c *Checker) AcademyMarkProgress(actor, enrollmentID, lessonID string) error {
	ctx, cancel, tx, err := academyBegin(c)
	defer cancel()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var kind, versionID, entitlementState, enrollmentState string
	var lessonOpen bool
	err = tx.QueryRowContext(ctx, `SELECT l.kind,e.version_id::text,CASE WHEN academy_entitlement_is_active(t.id) THEN 'ACTIVE' ELSE 'REVOKED' END,e.state,
 (`+academyScheduleOpenSQL+`)
 FROM academy_enrollments e JOIN store_entitlements t ON t.id=e.entitlement_id
 JOIN academy_modules m ON m.version_id=e.version_id
 JOIN academy_lessons l ON l.module_id=m.id
 LEFT JOIN academy_lesson_schedules sc ON sc.lesson_id=l.id
 WHERE e.id=$1::uuid AND e.identity_id=$2::uuid AND l.id=$3::uuid
 FOR UPDATE OF e`, enrollmentID, actor, lessonID).Scan(&kind, &versionID, &entitlementState, &enrollmentState, &lessonOpen)
	if errors.Is(err, sql.ErrNoRows) {
		return academy.ErrNotFound
	}
	if err != nil {
		return err
	}
	if entitlementState != "ACTIVE" {
		return academy.ErrEntitlement
	}
	if enrollmentState != "ACTIVE" || !lessonOpen {
		return academy.ErrState
	}
	var passed bool
	if kind == string(academy.Assessment) {
		err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM academy_attempts WHERE enrollment_id=$1::uuid AND lesson_id=$2::uuid AND result='PASSED')`, enrollmentID, lessonID).Scan(&passed)
		if err != nil {
			return err
		}
	}
	// For VIDEO, the browser's ended flag is not evidence. Only a complete
	// set of server-recorded, fingerprint-bound byte deliveries for every
	// assigned media file can authorize a learner's explicit acknowledgement.
	var directDeliveryComplete bool
	if kind == string(academy.Video) {
		directDeliveryComplete, err = academyDirectVideoDeliveryCompleteTx(ctx, tx, enrollmentID, lessonID)
		if err != nil {
			return err
		}
	}
	if err = academy.CanMarkProgress(academy.LessonKind(kind), passed, directDeliveryComplete); err != nil {
		return err
	}
	id, err := academyID()
	if err != nil {
		return err
	}
	evidenceRef := "learning/progress/" + id
	if kind == string(academy.Video) {
		evidenceRef = "academy/direct-delivery-v1/" + id
	}
	result, err := tx.ExecContext(ctx, `INSERT INTO academy_progress(enrollment_id,lesson_id,evidence_ref)
 VALUES($1::uuid,$2::uuid,$3) ON CONFLICT DO NOTHING`, enrollmentID, lessonID, evidenceRef)
	if err != nil {
		return err
	}
	changed, _ := result.RowsAffected()
	if changed == 1 {
		if err = academyEvent(ctx, tx, actor, "academy/enrollment/"+enrollmentID, "academy.lesson.completed", map[string]string{"lesson_id": lessonID, "version_id": versionID}); err != nil {
			return err
		}
	}
	return tx.Commit()
}
func (c *Checker) AcademyComplete(actor, enrollmentID string) (academy.Certificate, error) {
	ctx, cancel, tx, err := academyBegin(c)
	defer cancel()
	if err != nil {
		return academy.Certificate{}, err
	}
	defer tx.Rollback()
	var versionID, enrollmentState, entitlementState string
	err = tx.QueryRowContext(ctx, `SELECT e.version_id::text,e.state,CASE WHEN academy_entitlement_is_active(t.id) THEN 'ACTIVE' ELSE 'REVOKED' END FROM academy_enrollments e
 JOIN store_entitlements t ON t.id=e.entitlement_id
 WHERE e.id=$1::uuid AND e.identity_id=$2::uuid
 AND NOT apgic_account_restricted(e.identity_id)
 AND NOT EXISTS(SELECT 1 FROM delete_account_requests d WHERE d.identity_id=e.identity_id AND d.state<>'REQUESTED')
 FOR UPDATE OF e`, enrollmentID, actor).Scan(&versionID, &enrollmentState, &entitlementState)
	if errors.Is(err, sql.ErrNoRows) {
		return academy.Certificate{}, academy.ErrNotFound
	}
	if err != nil {
		return academy.Certificate{}, err
	}
	var cert academy.Certificate
	err = tx.QueryRowContext(ctx, `SELECT id::text,verification_token,state,issued_at FROM academy_certificates WHERE enrollment_id=$1::uuid`, enrollmentID).Scan(&cert.ID, &cert.VerificationToken, &cert.State, &cert.IssuedAt)
	if err == nil {
		cert.EnrollmentID = enrollmentID
		cert.VersionID = versionID
		cert.VerificationURL = "/v1/academy/certificates/verify/" + cert.VerificationToken
		cert.EvidenceCandidateState = academy.EvidenceCandidateStatus
		return cert, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return academy.Certificate{}, err
	}
	var total, completed int
	err = tx.QueryRowContext(ctx, `SELECT count(*),count(p.lesson_id)
 FROM academy_modules m JOIN academy_lessons l ON l.module_id=m.id
 LEFT JOIN academy_progress p ON p.lesson_id=l.id AND p.enrollment_id=$1::uuid
 WHERE m.version_id=$2::uuid`, enrollmentID, versionID).Scan(&total, &completed)
	if err != nil {
		return academy.Certificate{}, err
	}
	if err = academy.CanIssueCertificate(total, completed, entitlementState == "ACTIVE", enrollmentState == "ACTIVE"); err != nil {
		return academy.Certificate{}, err
	}
	_, err = tx.ExecContext(ctx, `UPDATE academy_enrollments SET state='COMPLETED',completed_at=now() WHERE id=$1::uuid`, enrollmentID)
	if err != nil {
		return academy.Certificate{}, err
	}
	certID, err := academyID()
	if err != nil {
		return academy.Certificate{}, err
	}
	token, err := academyToken()
	if err != nil {
		return academy.Certificate{}, err
	}
	evID, err := academyID()
	if err != nil {
		return academy.Certificate{}, err
	}
	err = tx.QueryRowContext(ctx, `INSERT INTO academy_certificates
 (id,enrollment_id,verification_token,completion_evidence_ref)
 VALUES($1::uuid,$2::uuid,$3,$4) RETURNING issued_at`, certID, enrollmentID, token, "academy/completion/"+evID).Scan(&cert.IssuedAt)
	if err != nil {
		return academy.Certificate{}, err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO academy_evidence_candidates(id,certificate_id,candidate_identity_id)
 VALUES($1::uuid,$2::uuid,$3::uuid)`, evID, certID, actor)
	if err != nil {
		return academy.Certificate{}, err
	}
	if err = academyEvent(ctx, tx, actor, "academy/enrollment/"+enrollmentID, "academy.learning.completed", map[string]string{"certificate_id": certID, "version_id": versionID, "qualification_state": academy.EvidenceCandidateStatus}); err != nil {
		return academy.Certificate{}, err
	}
	if err = tx.Commit(); err != nil {
		return academy.Certificate{}, err
	}
	cert.ID = certID
	cert.EnrollmentID = enrollmentID
	cert.VersionID = versionID
	cert.VerificationToken = token
	cert.State = "ACTIVE"
	cert.VerificationURL = "/v1/academy/certificates/verify/" + token
	cert.EvidenceCandidateState = academy.EvidenceCandidateStatus
	return cert, nil
}
func (c *Checker) AcademyVerify(token string) (map[string]any, error) {
	if len(token) < 32 || len(token) > 200 {
		return nil, academy.ErrNotFound
	}
	if c == nil || c.db == nil {
		return nil, academy.ErrUnavailable
	}
	ctx, cancel := academyContext()
	defer cancel()
	var state, courseTitle string
	var versionNo int
	var issuedAt time.Time
	err := c.db.QueryRowContext(ctx, `SELECT cert.state,COALESCE(v.title_snapshot,c.title),v.version_no,cert.issued_at FROM academy_certificates cert
 JOIN academy_enrollments e ON e.id=cert.enrollment_id
 JOIN academy_course_versions v ON v.id=e.version_id JOIN academy_courses c ON c.id=v.course_id
 WHERE cert.verification_token=$1`, token).Scan(&state, &courseTitle, &versionNo, &issuedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, academy.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return map[string]any{"state": state, "course_title": courseTitle, "course_version": versionNo,
		"issued_at": issuedAt, "qualification_status": "NOT_GRANTED"}, nil
}

func (c *Checker) AcademySubmitAttempt(actor, enrollmentID, lessonID, response string) (academy.Attempt, error) {
	return c.academySubmitAttempt(actor, enrollmentID, lessonID, response, 0)
}

// AcademySubmitAttemptExpected uses the canonical attempt ordinal as the
// request's immutable replay boundary. A failed review cannot turn a lost
// acknowledgement of attempt n into a new submission n+1.
func (c *Checker) AcademySubmitAttemptExpected(actor, enrollmentID, lessonID, response string, expected int) (academy.Attempt, error) {
	if expected < 1 || expected > 100 {
		return academy.Attempt{}, academy.ErrInvalid
	}
	return c.academySubmitAttempt(actor, enrollmentID, lessonID, response, expected)
}

func (c *Checker) academySubmitAttempt(actor, enrollmentID, lessonID, response string, expected int) (academy.Attempt, error) {
	response = strings.TrimSpace(response)
	if len(response) < 1 || len(response) > 30000 {
		return academy.Attempt{}, academy.ErrInvalid
	}
	ctx, cancel, tx, err := academyBegin(c)
	defer cancel()
	if err != nil {
		return academy.Attempt{}, err
	}
	defer tx.Rollback()
	var rubric, state, entitlementState string
	var maxAttempts int
	var submissionOpen bool
	err = tx.QueryRowContext(ctx, `SELECT a.rubric_version,e.state,CASE WHEN academy_entitlement_is_active(t.id) THEN 'ACTIVE' ELSE 'REVOKED' END,
 COALESCE(limits.max_attempts,1),
 (`+academyAssessmentOpenSQL+`)
 FROM academy_enrollments e JOIN store_entitlements t ON t.id=e.entitlement_id
 JOIN academy_modules m ON m.version_id=e.version_id
 JOIN academy_lessons l ON l.module_id=m.id JOIN academy_assessments a ON a.lesson_id=l.id
 LEFT JOIN academy_lesson_schedules sc ON sc.lesson_id=l.id
 LEFT JOIN academy_assessment_limits limits ON limits.lesson_id=l.id
 WHERE e.id=$1::uuid AND e.identity_id=$2::uuid AND l.id=$3::uuid
 AND NOT apgic_account_restricted(e.identity_id)
 AND NOT EXISTS(SELECT 1 FROM delete_account_requests d WHERE d.identity_id=e.identity_id AND d.state<>'REQUESTED')
 FOR UPDATE OF e`, enrollmentID, actor, lessonID).Scan(&rubric, &state, &entitlementState, &maxAttempts, &submissionOpen)
	if errors.Is(err, sql.ErrNoRows) {
		return academy.Attempt{}, academy.ErrNotFound
	}
	if err != nil {
		return academy.Attempt{}, err
	}
	if entitlementState != "ACTIVE" {
		return academy.Attempt{}, academy.ErrEntitlement
	}
	if expected > 0 {
		// Read only the exact attempt and compare the normalized original body
		// on the server. Never include assessment content in the receipt.
		prior, readErr := scanAcademyLearnerAttempt(tx.QueryRowContext(ctx, academyAttemptProjectionSQL+
			` WHERE a.enrollment_id=$1::uuid AND a.lesson_id=$2::uuid AND a.attempt_no=$3 AND a.response_text=$4`,
			enrollmentID, lessonID, expected, response))
		if readErr == nil {
			return prior, nil
		}
		if !errors.Is(readErr, sql.ErrNoRows) {
			return academy.Attempt{}, readErr
		}
		var exists bool
		if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM academy_attempts
		 WHERE enrollment_id=$1::uuid AND lesson_id=$2::uuid AND attempt_no=$3)`, enrollmentID, lessonID, expected).Scan(&exists); err != nil {
			return academy.Attempt{}, err
		}
		if exists {
			return academy.Attempt{}, academy.ErrConflict
		}
	}
	if state != "ACTIVE" || !submissionOpen {
		return academy.Attempt{}, academy.ErrState
	}
	// The enrollment row above is locked until commit. Serialize attempt
	// submission and forbid retakes while human grading is pending or
	// after a passing evaluation. Fail closed against concurrent requests.
	var blockingAttempt bool
	var attemptCount int
	err = tx.QueryRowContext(ctx, `SELECT count(*),COALESCE(bool_or(result IN ('PENDING','PASSED')),false)
 FROM academy_attempts
 WHERE enrollment_id=$1::uuid AND lesson_id=$2::uuid`, enrollmentID, lessonID).Scan(&attemptCount, &blockingAttempt)
	if err != nil {
		return academy.Attempt{}, err
	}
	if expected > 0 && expected != attemptCount+1 {
		return academy.Attempt{}, academy.ErrConflict
	}
	if attemptCount >= maxAttempts {
		return academy.Attempt{}, academy.ErrState
	}
	if err = academy.CanSubmitAssessmentAttempt(blockingAttempt); err != nil {
		return academy.Attempt{}, err
	}
	// The enrollment lock serializes submissions; the PostgreSQL trigger
	// independently enforces this exact count+1 sequence at insertion.
	attempts := attemptCount + 1
	id, err := academyID()
	if err != nil {
		return academy.Attempt{}, err
	}
	var submitted time.Time
	err = tx.QueryRowContext(ctx, `INSERT INTO academy_attempts(
 id,enrollment_id,lesson_id,attempt_no,response_text,rubric_version)
 VALUES($1::uuid,$2::uuid,$3::uuid,$4,$5,$6)
 RETURNING submitted_at`, id, enrollmentID, lessonID, attempts, response, rubric).Scan(&submitted)
	if err != nil {
		return academy.Attempt{}, err
	}
	if err = academyEvent(ctx, tx, actor, "academy/enrollment/"+enrollmentID, "academy.assessment.submitted",
		map[string]any{"attempt_id": id, "lesson_id": lessonID, "attempt_no": attempts}); err != nil {
		return academy.Attempt{}, err
	}
	if err = tx.Commit(); err != nil {
		return academy.Attempt{}, err
	}
	return academy.Attempt{ID: id, EnrollmentID: enrollmentID, LessonID: lessonID, AttemptNo: attempts,
		Result: "PENDING", RubricVersion: rubric, SubmittedAt: submitted}, nil
}

func (c *Checker) AcademyEvaluateAttempt(author, attemptID, evidence string, score int) (academy.Attempt, error) {
	if score < 0 || score > 100 || strings.TrimSpace(evidence) == "" {
		return academy.Attempt{}, academy.ErrInvalid
	}
	ctx, cancel, tx, err := academyBegin(c)
	defer cancel()
	if err != nil {
		return academy.Attempt{}, err
	}
	defer tx.Rollback()
	var a academy.Attempt
	var status, entitlementState, enrollmentState string
	var pass int
	var owner string
	var evaluatedBy, priorEvidence sql.NullString
	var priorScore sql.NullInt64
	err = tx.QueryRowContext(ctx, `SELECT a.enrollment_id::text,a.lesson_id::text,a.attempt_no,
 a.rubric_version,a.result,a.submitted_at,assessment.passing_score,
 c.author_id::text,CASE WHEN academy_entitlement_is_active(t.id) THEN 'ACTIVE' ELSE 'REVOKED' END,e.state,
 a.evaluated_by::text,a.evaluation_evidence_ref,a.score,a.evaluated_at
 FROM academy_attempts a
 JOIN academy_assessments assessment ON assessment.lesson_id=a.lesson_id
 JOIN academy_enrollments e ON e.id=a.enrollment_id
 JOIN store_entitlements t ON t.id=e.entitlement_id
 JOIN academy_course_versions v ON v.id=e.version_id
 JOIN academy_courses c ON c.id=v.course_id
 WHERE a.id=$1::uuid FOR UPDATE OF a`, attemptID).Scan(&a.EnrollmentID, &a.LessonID,
		&a.AttemptNo, &a.RubricVersion, &status, &a.SubmittedAt, &pass, &owner, &entitlementState, &enrollmentState,
		&evaluatedBy, &priorEvidence, &priorScore, &a.EvaluatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return academy.Attempt{}, academy.ErrNotFound
	}
	if err != nil {
		return academy.Attempt{}, err
	}
	if owner != author {
		return academy.Attempt{}, academy.ErrDenied
	}
	if entitlementState != "ACTIVE" {
		return academy.Attempt{}, academy.ErrEntitlement
	}
	// Exact replay is a read of the durable evaluation, never a second grade.
	// Current signed author and entitlement checks above still apply, and a
	// completed course can recover its originally committed decision.
	if status != "PENDING" {
		if (enrollmentState != "ACTIVE" && enrollmentState != "COMPLETED") ||
			!evaluatedBy.Valid || evaluatedBy.String != author ||
			!priorEvidence.Valid || priorEvidence.String != evidence ||
			!priorScore.Valid || priorScore.Int64 != int64(score) || a.EvaluatedAt == nil {
			return academy.Attempt{}, academy.ErrState
		}
		a.ID, a.Result, a.Score = attemptID, status, &score
		if err = tx.Commit(); err != nil {
			return academy.Attempt{}, err
		}
		return a, nil
	}
	if enrollmentState != "ACTIVE" {
		return academy.Attempt{}, academy.ErrState
	}
	result := "FAILED"
	if score >= pass {
		result = "PASSED"
	}
	err = tx.QueryRowContext(ctx, `UPDATE academy_attempts
 SET result=$2,score=$3,evaluated_by=$4::uuid,evaluation_evidence_ref=$5,evaluated_at=now()
 WHERE id=$1::uuid AND result='PENDING' RETURNING evaluated_at`,
		attemptID, result, score, author, evidence).Scan(&a.EvaluatedAt)
	if err != nil {
		return academy.Attempt{}, err
	}
	if result == "PASSED" {
		_, err = tx.ExecContext(ctx, `INSERT INTO academy_progress(enrollment_id,lesson_id,evidence_ref)
  VALUES($1::uuid,$2::uuid,$3) ON CONFLICT DO NOTHING`, a.EnrollmentID, a.LessonID, "academy/attempt/"+attemptID)
		if err != nil {
			return academy.Attempt{}, err
		}
	}
	if err = academyEvent(ctx, tx, author, "academy/enrollment/"+a.EnrollmentID, "academy.assessment.evaluated",
		map[string]any{"attempt_id": attemptID, "lesson_id": a.LessonID, "result": result}); err != nil {
		return academy.Attempt{}, err
	}
	if err = tx.Commit(); err != nil {
		return academy.Attempt{}, err
	}
	a.ID = attemptID
	a.Result = result
	a.Score = &score
	return a, nil
}

func (c *Checker) AcademyAuthorCourses(actor string) ([]academy.Course, error) {
	page, err := c.AcademyAuthorCoursePage(actor, "", "", 100)
	return page.Courses, err
}
func (c *Checker) AcademyOutline(actor, courseID, versionID string) (map[string]any, error) {
	ctx, cancel, tx, err := academyBegin(c)
	defer cancel()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var author, state string
	err = tx.QueryRowContext(ctx, `SELECT c.author_id::text,v.state FROM academy_course_versions v
 JOIN academy_courses c ON c.id=v.course_id WHERE c.id=$1::uuid AND v.id=$2::uuid`, courseID, versionID).Scan(&author, &state)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, academy.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if actor != author {
		return nil, academy.ErrDenied
	}
	modules := []academy.Module{}
	lessons := []academy.Lesson{}
	rows, err := tx.QueryContext(ctx, `SELECT id::text,version_id::text,ordinal,title FROM academy_modules
 WHERE version_id=$1::uuid ORDER BY ordinal`, versionID)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var m academy.Module
		if err = rows.Scan(&m.ID, &m.VersionID, &m.Ordinal, &m.Title); err != nil {
			rows.Close()
			return nil, err
		}
		modules = append(modules, m)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	rows, err = tx.QueryContext(ctx, `SELECT l.id::text,l.module_id::text,l.ordinal,l.title,l.kind,l.body,
 COALESCE(l.media_asset_ref,''),COALESCE(a.passing_score,0),COALESCE(a.rubric_version,'')
 FROM academy_modules m JOIN academy_lessons l ON l.module_id=m.id
 LEFT JOIN academy_assessments a ON a.lesson_id=l.id
 WHERE m.version_id=$1::uuid ORDER BY m.ordinal,l.ordinal`, versionID)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var l academy.Lesson
		if err = rows.Scan(&l.ID, &l.ModuleID, &l.Ordinal, &l.Title, &l.Kind, &l.Body, &l.MediaAssetRef, &l.PassingScore, &l.RubricVersion); err != nil {
			rows.Close()
			return nil, err
		}
		lessons = append(lessons, l)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	return map[string]any{"state": state, "version_id": versionID, "modules": modules, "lessons": lessons}, nil
}

// academyMyEnrollmentsSQL must project actionable lesson access, not merely
// the historical captured purchase. A terminal enrollment never reopens via
// an otherwise active Entitlement. Keep this predicate aligned with
// AcademyLearning and the learner certificate projection.
const academyEnrollmentProjectionSQL = `SELECT e.id::text,e.version_id::text,e.state,e.enrolled_at,e.completed_at,
 CASE WHEN e.state IN ('ACTIVE','COMPLETED') AND academy_entitlement_is_active(e.entitlement_id)
   THEN 'ACTIVE' ELSE 'REVOKED' END,
 c.id::text,COALESCE(v.title_snapshot,c.title),v.version_no
 FROM academy_enrollments e
 JOIN academy_course_versions v ON v.id=e.version_id
 JOIN academy_courses c ON c.id=v.course_id
 WHERE e.identity_id=$1::uuid`
const academyMyEnrollmentsSQL = academyEnrollmentProjectionSQL + ` ORDER BY e.enrolled_at DESC,e.id DESC LIMIT 100`

func (c *Checker) AcademyMyEnrollments(actor string) ([]academy.Enrollment, error) {
	if c == nil || c.db == nil {
		return nil, academy.ErrUnavailable
	}
	ctx, cancel := academyContext()
	defer cancel()
	rows, err := c.db.QueryContext(ctx, academyMyEnrollmentsSQL, actor)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []academy.Enrollment{}
	for rows.Next() {
		var e academy.Enrollment
		if err = rows.Scan(&e.ID, &e.VersionID, &e.State, &e.EnrolledAt, &e.CompletedAt, &e.AccessState, &e.CourseID, &e.CourseTitle, &e.VersionNo); err != nil {
			return nil, err
		}
		result = append(result, e)
	}
	return result, rows.Err()
}

func (c *Checker) AcademyPendingReviews(author string) ([]academy.ReviewAttempt, error) {
	page, err := c.AcademyPendingReviewPage(author, "", "", 100)
	return page.Attempts, err
}

// Resolve a continuation against the immutable submission ordering key, not
// current PENDING status. A colleague's completed grade must not strand the
// next page. Both cursor and selected work remain scoped to this author.
func (c *Checker) AcademyPendingReviewPage(author, after, selected string, limit int) (academy.AuthorReviewPage, error) {
	page := academy.AuthorReviewPage{IdentityID: author, Attempts: []academy.ReviewAttempt{}}
	if c == nil || c.db == nil {
		return page, academy.ErrUnavailable
	}
	if !academyMediaUUID(author) || (after != "" && !academyMediaUUID(after)) || (selected != "" && !academyMediaUUID(selected)) || (after != "" && selected != "") || limit < 1 || limit > 100 {
		return page, academy.ErrInvalid
	}
	ctx, cancel := academyContext()
	defer cancel()
	tx, err := c.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return page, err
	}
	defer tx.Rollback()
	var allowed bool
	err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM identities i WHERE id=$1::uuid AND NOT apgic_account_restricted(i.id)
 AND NOT EXISTS(SELECT 1 FROM delete_account_requests d WHERE d.identity_id=i.id AND d.state<>'REQUESTED'))`, author).Scan(&allowed)
	if err != nil {
		return page, err
	}
	if !allowed {
		return page, academy.ErrDenied
	}
	const owned = ` FROM academy_attempts a
 JOIN academy_assessments assessment ON assessment.lesson_id=a.lesson_id
 JOIN academy_lessons l ON l.id=a.lesson_id
 JOIN academy_modules m ON m.id=l.module_id
 JOIN academy_course_versions v ON v.id=m.version_id
 JOIN academy_courses c ON c.id=v.course_id
 JOIN academy_enrollments e ON e.id=a.enrollment_id AND e.version_id=v.id
 WHERE c.author_id=$1::uuid`
	if after != "" {
		err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1`+owned+` AND a.id=$2::uuid)`, author, after).Scan(&allowed)
		if err != nil {
			return page, err
		}
		if !allowed {
			return page, academy.ErrNotFound
		}
	}
	rows, err := tx.QueryContext(ctx, `SELECT a.id::text,a.enrollment_id::text,a.lesson_id::text,
 a.attempt_no,a.response_text,a.submitted_at,a.rubric_version,
 assessment.passing_score,c.title,l.title`+owned+`
 AND a.result='PENDING' AND e.state='ACTIVE' AND academy_entitlement_is_active(e.entitlement_id)
 AND ($2='' OR (a.submitted_at,a.id)>(SELECT submitted_at,id FROM academy_attempts WHERE id=NULLIF($2,'')::uuid))
 AND ($3='' OR a.id=NULLIF($3,'')::uuid)
 ORDER BY a.submitted_at,a.id LIMIT $4`, author, after, selected, limit+1)
	if err != nil {
		return page, err
	}
	defer rows.Close()
	for rows.Next() {
		var item academy.ReviewAttempt
		if err = rows.Scan(&item.AttemptID, &item.EnrollmentID, &item.LessonID, &item.AttemptNo, &item.ResponseText, &item.SubmittedAt, &item.RubricVersion, &item.PassingScore, &item.CourseTitle, &item.LessonTitle); err != nil {
			return page, err
		}
		page.Attempts = append(page.Attempts, item)
	}
	if err = rows.Err(); err != nil {
		return page, err
	}
	if err = rows.Close(); err != nil {
		return page, err
	}
	if selected != "" && len(page.Attempts) != 1 {
		return page, academy.ErrNotFound
	}
	if len(page.Attempts) > limit {
		page.Attempts = page.Attempts[:limit]
		page.NextCursor = page.Attempts[limit-1].AttemptID
	}
	if err = tx.Commit(); err != nil {
		return page, err
	}
	return page, nil
}
