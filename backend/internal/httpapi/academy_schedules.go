package httpapi

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/academy"
)

type academyScheduleWriter interface {
	AcademySetLessonSchedule(string, string, *time.Time, *time.Time) error
	AcademySetAssessmentLimits(string, string, int, *time.Time) error
}

type academyAuthorLessonPolicyStore interface {
	AcademyAuthorLessonPolicy(string, string) (academy.AuthorLessonPolicy, error)
	AcademySaveAuthorLessonPolicy(string, string, academy.AuthorLessonPolicyChange) (academy.AuthorLessonPolicy, error)
}

func registerAcademySchedules(mux *http.ServeMux, store academyStore, sessions *clientSessionManager, sessionConfigErr error) {
	policyHandler := func(write bool) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "private, no-store")
			actor, ok := academyIdentity(w, r, sessions, sessionConfigErr)
			if !ok {
				return
			}
			if r.Header.Get("X-Academy-Identity") != actor {
				academyHTTPError(w, r, academy.ErrDenied)
				return
			}
			owner, ok := store.(academyAuthorLessonPolicyStore)
			if !ok {
				academyHTTPError(w, r, academy.ErrUnavailable)
				return
			}
			var p academy.AuthorLessonPolicy
			var err error
			if write {
				var raw map[string]json.RawMessage
				if !academyRead(w, r, &raw) {
					return
				}
				keys := []string{"expected_revision", "release_at", "deadline_at", "max_attempts", "submission_deadline"}
				if len(raw) != len(keys) {
					academyHTTPError(w, r, academy.ErrInvalid)
					return
				}
				for _, key := range keys {
					if _, present := raw[key]; !present {
						academyHTTPError(w, r, academy.ErrInvalid)
						return
					}
				}
				data, e := json.Marshal(raw)
				if e != nil {
					academyHTTPError(w, r, academy.ErrInvalid)
					return
				}
				var change academy.AuthorLessonPolicyChange
				if json.Unmarshal(data, &change) != nil {
					academyHTTPError(w, r, academy.ErrInvalid)
					return
				}
				p, err = owner.AcademySaveAuthorLessonPolicy(actor, r.PathValue("lessonID"), change)
			} else {
				p, err = owner.AcademyAuthorLessonPolicy(actor, r.PathValue("lessonID"))
			}
			if err != nil {
				academyHTTPError(w, r, err)
				return
			}
			writeJSON(w, 200, p)
		}
	}
	mux.HandleFunc("GET /v1/academy/lessons/{lessonID}/policy/confirmed-owner", policyHandler(false))
	mux.HandleFunc("POST /v1/academy/lessons/{lessonID}/policy/confirmed-owner", policyHandler(true))
	mux.HandleFunc("POST /v1/academy/lessons/{lessonID}/schedule", func(w http.ResponseWriter, r *http.Request) {
		actor, ok := academyIdentity(w, r, sessions, sessionConfigErr)
		if !ok {
			return
		}
		if expected := r.Header.Get("X-Academy-Identity"); expected != "" && expected != actor {
			academyHTTPError(w, r, academy.ErrDenied)
			return
		}
		id := r.PathValue("lessonID")
		if !academyUUID(id) {
			academyHTTPError(w, r, academy.ErrInvalid)
			return
		}
		writer, ok := store.(academyScheduleWriter)
		if !ok {
			academyHTTPError(w, r, academy.ErrUnavailable)
			return
		}
		var body struct {
			ReleaseAt  *time.Time `json:"release_at"`
			DeadlineAt *time.Time `json:"deadline_at"`
		}
		if !academyRead(w, r, &body) {
			return
		}
		if err := writer.AcademySetLessonSchedule(actor, id, body.ReleaseAt, body.DeadlineAt); err != nil {
			academyHTTPError(w, r, err)
			return
		}
		w.Header().Set("Cache-Control", "private, no-store")
		writeJSON(w, http.StatusOK, map[string]string{"state": "UPDATED"})
	})
	mux.HandleFunc("POST /v1/academy/lessons/{lessonID}/assessment-limits", func(w http.ResponseWriter, r *http.Request) {
		actor, ok := academyIdentity(w, r, sessions, sessionConfigErr)
		if !ok {
			return
		}
		if expected := r.Header.Get("X-Academy-Identity"); expected != "" && expected != actor {
			academyHTTPError(w, r, academy.ErrDenied)
			return
		}
		id := r.PathValue("lessonID")
		if !academyUUID(id) {
			academyHTTPError(w, r, academy.ErrInvalid)
			return
		}
		writer, ok := store.(academyScheduleWriter)
		if !ok {
			academyHTTPError(w, r, academy.ErrUnavailable)
			return
		}
		var body struct {
			MaxAttempts int        `json:"max_attempts"`
			DeadlineAt  *time.Time `json:"submission_deadline"`
		}
		if !academyRead(w, r, &body) {
			return
		}
		if err := writer.AcademySetAssessmentLimits(actor, id, body.MaxAttempts, body.DeadlineAt); err != nil {
			academyHTTPError(w, r, err)
			return
		}
		w.Header().Set("Cache-Control", "private, no-store")
		writeJSON(w, http.StatusOK, map[string]string{"state": "UPDATED"})
	})
}
