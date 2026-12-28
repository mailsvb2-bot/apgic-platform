package httpapi

import (
	"net/http"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/academy"
)

type confirmedAcademyAppealReviewerStore interface {
	AcademyAppealReviewQueue(string) ([]academy.AppealReviewWork, error)
	AcademyReviewAppealReceiptExpected(string, string, string, string, string) (academy.AppealReviewReceipt, error)
	AcademyReadAppealReviewReceipt(string, string) (academy.AppealReviewReceipt, error)
}

func registerConfirmedAcademyAppealReview(mux *http.ServeMux, store academyStore, sessions *clientSessionManager, configErr error) {
	mux.HandleFunc("GET /v1/academy/review/appeals/confirmed-owner", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		actor, ok := academyIdentity(w, r, sessions, configErr)
		if !ok {
			return
		}
		// Bootstrap returns the current signed reviewer, subsequent reads fence it.
		if expected := r.Header.Get("X-Academy-Identity"); expected != "" && expected != actor {
			academyHTTPError(w, r, academy.ErrDenied)
			return
		}
		if r.URL.RawQuery != "" {
			academyHTTPError(w, r, academy.ErrInvalid)
			return
		}
		reviewer, ok := store.(confirmedAcademyAppealReviewerStore)
		if !ok {
			academyHTTPError(w, r, academy.ErrUnavailable)
			return
		}
		items, err := reviewer.AcademyAppealReviewQueue(actor)
		if err != nil {
			academyHTTPError(w, r, err)
			return
		}
		writeJSON(w, 200, map[string]any{"identity_id": actor, "appeals": items})
	})
	for _, method := range []string{"GET", "POST"} {
		mux.HandleFunc(method+" /v1/academy/review/appeals/{appealID}/confirmed-owner", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "private, no-store")
			actor, ok := academyIdentity(w, r, sessions, configErr)
			if !ok {
				return
			}
			if r.Header.Get("X-Academy-Identity") != actor {
				academyHTTPError(w, r, academy.ErrDenied)
				return
			}
			id := r.PathValue("appealID")
			if !academyUUID(id) || r.URL.RawQuery != "" {
				academyHTTPError(w, r, academy.ErrInvalid)
				return
			}
			reviewer, ok := store.(confirmedAcademyAppealReviewerStore)
			if !ok {
				academyHTTPError(w, r, academy.ErrUnavailable)
				return
			}
			var receipt academy.AppealReviewReceipt
			var err error
			if r.Method == "POST" {
				var input struct {
					AttemptID   string `json:"attempt_id"`
					Decision    string `json:"decision"`
					EvidenceRef string `json:"evidence_ref"`
				}
				if !academyRead(w, r, &input) {
					return
				}
				if !academyUUID(input.AttemptID) {
					academyHTTPError(w, r, academy.ErrInvalid)
					return
				}
				receipt, err = reviewer.AcademyReviewAppealReceiptExpected(actor, id, input.AttemptID, input.Decision, input.EvidenceRef)
			} else {
				receipt, err = reviewer.AcademyReadAppealReviewReceipt(actor, id)
			}
			if err != nil {
				academyHTTPError(w, r, err)
				return
			}
			writeJSON(w, 200, map[string]any{"identity_id": actor, "receipt": receipt})
		})
	}
}
