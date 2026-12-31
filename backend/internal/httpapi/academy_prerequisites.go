package httpapi

import (
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/academy"
	"net/http"
	"net/url"
)

func registerAcademyPrerequisites(mux *http.ServeMux, store academyStore, sessions *clientSessionManager, sessionErr error) {
	type owner interface {
		AcademyAuthorPrerequisites(string, string, string) (academy.AuthorPrerequisites, error)
		AcademyChangeAuthorPrerequisite(string, string, academy.AuthorPrerequisiteChange) (academy.AuthorPrerequisites, error)
	}
	handler := func(write bool) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "private, no-store")
			actor, ok := academyIdentity(w, r, sessions, sessionErr)
			if !ok {
				return
			}
			if r.Header.Get("X-Academy-Identity") != actor {
				academyHTTPError(w, r, academy.ErrDenied)
				return
			}
			q, err := url.ParseQuery(r.URL.RawQuery)
			if err != nil {
				academyHTTPError(w, r, academy.ErrInvalid)
				return
			}
			for name, values := range q {
				if write || name != "after" || len(values) != 1 || !academyUUID(values[0]) {
					academyHTTPError(w, r, academy.ErrInvalid)
					return
				}
			}
			canonical, ok := store.(owner)
			if !ok {
				academyHTTPError(w, r, academy.ErrUnavailable)
				return
			}
			var result academy.AuthorPrerequisites
			if write {
				var change academy.AuthorPrerequisiteChange
				if !academyRead(w, r, &change) {
					return
				}
				result, err = canonical.AcademyChangeAuthorPrerequisite(actor, r.PathValue("versionID"), change)
			} else {
				result, err = canonical.AcademyAuthorPrerequisites(actor, r.PathValue("versionID"), q.Get("after"))
			}
			if err != nil {
				academyHTTPError(w, r, err)
				return
			}
			writeJSON(w, 200, result)
		}
	}
	mux.HandleFunc("GET /v1/academy/versions/{versionID}/prerequisites/confirmed-owner", handler(false))
	mux.HandleFunc("POST /v1/academy/versions/{versionID}/prerequisites/confirmed-owner", handler(true))
}
