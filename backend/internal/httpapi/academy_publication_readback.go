package httpapi

import (
	"net/http"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/academy"
)

// The strict route delegates publishing to the existing Academy mutation owner.
// Exact readback also works for an older committed version after a new draft.
func registerAcademyPublicationReadback(mux *http.ServeMux, store academyStore, sessions *clientSessionManager, configErr error) {
	handler := func(w http.ResponseWriter, r *http.Request) {
		actor, ok := academyIdentity(w, r, sessions, configErr)
		if !ok {
			return
		}
		if r.Header.Get("X-Academy-Identity") != actor {
			academyHTTPError(w, r, academy.ErrDenied)
			return
		}
		owner, ok := store.(interface {
			AcademyPublicationState(string, string, string) (string, error)
		})
		if !ok {
			academyHTTPError(w, r, academy.ErrUnavailable)
			return
		}
		if r.URL.RawQuery != "" {
			academyHTTPError(w, r, academy.ErrInvalid)
			return
		}
		course, version := r.PathValue("courseID"), r.PathValue("versionID")
		if r.Method == http.MethodPost {
			var input struct{}
			if !academyRead(w, r, &input) {
				return
			}
		}
		state, err := owner.AcademyPublicationState(actor, course, version)
		if err != nil {
			academyHTTPError(w, r, err)
			return
		}
		if r.Method == http.MethodPost && state != "PUBLISHED" {
			if state != "DRAFT" {
				academyHTTPError(w, r, academy.ErrState)
				return
			}
			if _, err = store.AcademyPublish(actor, course, version); err != nil {
				// A competing identical version publication may already have committed.
				// The existing immutable owner still determines the resulting state.
				state, readErr := owner.AcademyPublicationState(actor, course, version)
				if readErr != nil || state != "PUBLISHED" {
					academyHTTPError(w, r, err)
					return
				}
			}
			state, err = owner.AcademyPublicationState(actor, course, version)
			if err != nil {
				academyHTTPError(w, r, err)
				return
			}
			if state != "PUBLISHED" {
				academyHTTPError(w, r, academy.ErrState)
				return
			}
		}
		w.Header().Set("Cache-Control", "private, no-store")
		writeJSON(w, http.StatusOK, map[string]any{"identity_id": actor, "course_id": course, "version_id": version, "state": state})
	}
	mux.HandleFunc("GET /v1/academy/courses/{courseID}/versions/{versionID}/publish/confirmed-owner", handler)
	mux.HandleFunc("POST /v1/academy/courses/{courseID}/versions/{versionID}/publish/confirmed-owner", handler)
}
