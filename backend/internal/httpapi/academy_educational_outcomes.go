package httpapi

import (
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/academy"
	"net/http"
)

func registerAcademyEducationalOutcomes(mux *http.ServeMux, store academyStore, sessions *clientSessionManager, sessionConfigErr error) {
	mux.HandleFunc("GET /v1/academy/review/history", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		actor, ok := academyIdentity(w, r, sessions, sessionConfigErr)
		if !ok {
			return
		}
		if expected := r.Header.Get("X-Academy-Identity"); expected != "" && expected != actor {
			academyHTTPError(w, r, academy.ErrDenied)
			return
		}
		q := r.URL.Query()
		kind, after, selected := q.Get("kind"), q.Get("after"), q.Get("selected")
		for name, values := range q {
			if (name != "kind" && name != "after" && name != "selected") || len(values) != 1 || values[0] == "" {
				academyHTTPError(w, r, academy.ErrInvalid)
				return
			}
		}
		if (kind != "GRADE" && kind != "APPEAL") || (after != "" && !academyUUID(after)) || (selected != "" && !academyUUID(selected)) || (after != "" && selected != "") {
			academyHTTPError(w, r, academy.ErrInvalid)
			return
		}
		reader, ok := store.(interface {
			AcademyEducationalOutcomes(string, string, string, string, int) (academy.EducationalOutcomePage, error)
		})
		if !ok {
			academyHTTPError(w, r, academy.ErrUnavailable)
			return
		}
		page, err := reader.AcademyEducationalOutcomes(actor, kind, after, selected, 10)
		if err != nil {
			academyHTTPError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, page)
	})
}
