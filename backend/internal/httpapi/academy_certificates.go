package httpapi

import (
	"net/http"
	"net/url"
	"strconv"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/academy"
)

// Certificate history is a read-only projection over the existing Academy
// owner. It never reissues credentials or bypasses revoked learning access.
func registerAcademyLearnerCertificates(mux *http.ServeMux, store academyStore, sessions *clientSessionManager, sessionConfigErr error) {
	mux.HandleFunc("GET /v1/academy/me/certificates", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		if store == nil {
			academyHTTPError(w, r, academy.ErrUnavailable)
			return
		}
		actor, ok := academyIdentity(w, r, sessions, sessionConfigErr)
		if !ok {
			return
		}
		expected := r.Header.Get("X-Academy-Identity")
		if expected != "" && expected != actor {
			academyHTTPError(w, r, academy.ErrDenied)
			return
		}
		q, err := url.ParseQuery(r.URL.RawQuery)
		if err != nil {
			academyHTTPError(w, r, academy.ErrInvalid)
			return
		}
		for field, values := range q {
			if (field != "after" && field != "limit") || len(values) != 1 || values[0] == "" {
				academyHTTPError(w, r, academy.ErrInvalid)
				return
			}
		}
		after, limit := q.Get("after"), 100
		if value := q.Get("limit"); value != "" {
			limit, err = strconv.Atoi(value)
			if err != nil || limit < 1 || limit > 100 {
				academyHTTPError(w, r, academy.ErrInvalid)
				return
			}
		}
		if after != "" && !academyUUID(after) {
			academyHTTPError(w, r, academy.ErrInvalid)
			return
		}
		if after != "" && expected != actor {
			academyHTTPError(w, r, academy.ErrDenied)
			return
		}
		if reader, ok := store.(interface {
			AcademyMyCertificatePage(string, string, int) (academy.LearnerCertificatePage, error)
		}); ok {
			page, err := reader.AcademyMyCertificatePage(actor, after, limit)
			if err != nil {
				academyHTTPError(w, r, err)
				return
			}
			writeJSON(w, http.StatusOK, page)
			return
		}
		if len(q) > 0 {
			academyHTTPError(w, r, academy.ErrUnavailable)
			return
		}
		reader, ok := store.(interface {
			AcademyMyCertificates(string) ([]academy.LearnerCertificate, error)
		})
		if !ok {
			academyHTTPError(w, r, academy.ErrUnavailable)
			return
		}
		certificates, err := reader.AcademyMyCertificates(actor)
		if err != nil {
			academyHTTPError(w, r, err)
			return
		}
		w.Header().Set("Cache-Control", "private, no-store")
		writeJSON(w, http.StatusOK, map[string]any{"certificates": certificates})
	})
	mux.HandleFunc("GET /v1/academy/enrollments/{enrollmentID}/certificate", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		if store == nil {
			academyHTTPError(w, r, academy.ErrUnavailable)
			return
		}
		actor, ok := academyIdentity(w, r, sessions, sessionConfigErr)
		if !ok {
			return
		}
		if expected := r.Header.Get("X-Academy-Identity"); expected != "" && expected != actor {
			academyHTTPError(w, r, academy.ErrDenied)
			return
		}
		reader, ok := store.(interface {
			AcademyEnrollmentCertificate(string, string) (academy.LearnerCertificate, error)
		})
		if !ok {
			academyHTTPError(w, r, academy.ErrUnavailable)
			return
		}
		certificate, err := reader.AcademyEnrollmentCertificate(actor, r.PathValue("enrollmentID"))
		if err != nil {
			academyHTTPError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, struct {
			academy.LearnerCertificate
			IdentityID string `json:"identity_id"`
		}{LearnerCertificate: certificate, IdentityID: actor})
	})
}
