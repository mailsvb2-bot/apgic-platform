package runtimepostgres

import (
	"database/sql"
	"errors"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/academy"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/persistentid"
	"strings"
)

const curriculumModuleSQL = `SELECT m.id::text,m.version_id::text,m.ordinal,m.title FROM academy_modules m JOIN academy_course_versions v ON v.id=m.version_id JOIN academy_courses c ON c.id=v.course_id WHERE c.author_id=$1::uuid AND c.id=$2::uuid AND v.id=$3::uuid AND NOT apgic_account_restricted(c.author_id) AND NOT EXISTS(SELECT 1 FROM delete_account_requests d WHERE d.identity_id=c.author_id AND d.state<>'REQUESTED')`
const curriculumLessonSQL = `SELECT l.id::text,l.module_id::text,l.ordinal,l.title,l.kind,l.body,COALESCE(l.media_asset_ref,''),COALESCE(a.passing_score,0),COALESCE(a.rubric_version,'') FROM academy_lessons l JOIN academy_modules m ON m.id=l.module_id JOIN academy_course_versions v ON v.id=m.version_id JOIN academy_courses c ON c.id=v.course_id LEFT JOIN academy_assessments a ON a.lesson_id=l.id WHERE c.author_id=$1::uuid AND c.id=$2::uuid AND v.id=$3::uuid AND m.id=$4::uuid AND NOT apgic_account_restricted(c.author_id) AND NOT EXISTS(SELECT 1 FROM delete_account_requests d WHERE d.identity_id=c.author_id AND d.state<>'REQUESTED')`

func curriculumRequestID(actor, kind, request string) (string, error) {
	if request == "" {
		return academyID()
	}
	if !academyMediaUUID(actor) || !academyMediaUUID(request) {
		return "", academy.ErrInvalid
	}
	return persistentid.FromRef("academy/author-curriculum/"+kind+"/"+strings.ToLower(actor), strings.ToLower(request))
}
func scanCurriculumModule(r interface{ Scan(...any) error }) (m academy.Module, e error) {
	e = r.Scan(&m.ID, &m.VersionID, &m.Ordinal, &m.Title)
	return
}
func scanCurriculumLesson(r interface{ Scan(...any) error }) (l academy.Lesson, e error) {
	e = r.Scan(&l.ID, &l.ModuleID, &l.Ordinal, &l.Title, &l.Kind, &l.Body, &l.MediaAssetRef, &l.PassingScore, &l.RubricVersion)
	return
}
func curriculumLessonMatches(a, b academy.Lesson) bool {
	return a.Ordinal == b.Ordinal && a.Title == b.Title && a.Kind == b.Kind && a.Body == b.Body && a.MediaAssetRef == b.MediaAssetRef && a.PassingScore == b.PassingScore && a.RubricVersion == b.RubricVersion
}
func (c *Checker) AcademyReadModuleRequest(actor, course, version, key string) (academy.Module, error) {
	if c == nil || c.db == nil {
		return academy.Module{}, academy.ErrUnavailable
	}
	if !academyMediaUUID(course) || !academyMediaUUID(version) || !academyMediaUUID(key) {
		return academy.Module{}, academy.ErrInvalid
	}
	id, e := curriculumRequestID(actor, "module", key)
	if e != nil {
		return academy.Module{}, e
	}
	ctx, cancel := academyContext()
	defer cancel()
	m, e := scanCurriculumModule(c.db.QueryRowContext(ctx, curriculumModuleSQL+" AND m.id=$4::uuid", actor, course, version, id))
	if errors.Is(e, sql.ErrNoRows) {
		e = academy.ErrNotFound
	}
	return m, e
}
func (c *Checker) AcademyReadLessonRequest(actor, course, version, module, key string) (academy.Lesson, error) {
	if c == nil || c.db == nil {
		return academy.Lesson{}, academy.ErrUnavailable
	}
	if !academyMediaUUID(course) || !academyMediaUUID(version) || !academyMediaUUID(module) || !academyMediaUUID(key) {
		return academy.Lesson{}, academy.ErrInvalid
	}
	id, e := curriculumRequestID(actor, "lesson", key)
	if e != nil {
		return academy.Lesson{}, e
	}
	ctx, cancel := academyContext()
	defer cancel()
	l, e := scanCurriculumLesson(c.db.QueryRowContext(ctx, curriculumLessonSQL+" AND l.id=$5::uuid", actor, course, version, module, id))
	if errors.Is(e, sql.ErrNoRows) {
		e = academy.ErrNotFound
	}
	return l, e
}
