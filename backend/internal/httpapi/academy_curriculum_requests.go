package httpapi

import (
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/academy"
	"net/http"
	"net/url"
)

type academyCurriculumRequestStore interface {
	AcademyAddModuleWithRequest(string, string, string, academy.Module, string) (academy.Module, error)
	AcademyAddLessonWithRequest(string, string, string, string, academy.Lesson, string) (academy.Lesson, error)
	AcademyReadModuleRequest(string, string, string, string) (academy.Module, error)
	AcademyReadLessonRequest(string, string, string, string, string) (academy.Lesson, error)
}

func requireCurriculumRequest(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Idempotency-Key") == "" {
			academyHTTPError(w, r, academy.ErrInvalid)
			return
		}
		next(w, r)
	}
}
func registerAcademyCurriculumRequests(mux *http.ServeMux, store academyStore, sessions *clientSessionManager, configErr error) {
	handler := func(lesson bool) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			actor, ok := academyIdentity(w, r, sessions, configErr)
			if !ok {
				return
			}
			if r.Header.Get("X-Academy-Identity") != actor {
				academyHTTPError(w, r, academy.ErrDenied)
				return
			}
			owner, ok := store.(academyCurriculumRequestStore)
			if !ok {
				academyHTTPError(w, r, academy.ErrUnavailable)
				return
			}
			q, e := url.ParseQuery(r.URL.RawQuery)
			key := q.Get("request_id")
			course, version, module := r.PathValue("courseID"), r.PathValue("versionID"), r.PathValue("moduleID")
			if e != nil || len(q) != 1 || len(q["request_id"]) != 1 || !academyUUID(key) || !academyUUID(course) || !academyUUID(version) || (lesson && !academyUUID(module)) {
				academyHTTPError(w, r, academy.ErrInvalid)
				return
			}
			var item any
			if lesson {
				item, e = owner.AcademyReadLessonRequest(actor, course, version, module, key)
			} else {
				item, e = owner.AcademyReadModuleRequest(actor, course, version, key)
			}
			if e != nil {
				academyHTTPError(w, r, e)
				return
			}
			w.Header().Set("Cache-Control", "private, no-store")
			writeJSON(w, http.StatusOK, map[string]any{"identity_id": actor, "request_id": key, "course_id": course, "version_id": version, "item": item})
		}
	}
	mux.HandleFunc("GET /v1/academy/courses/{courseID}/versions/{versionID}/modules/confirmed-owner", handler(false))
	mux.HandleFunc("GET /v1/academy/courses/{courseID}/versions/{versionID}/modules/{moduleID}/lessons/confirmed-owner", handler(true))
}
