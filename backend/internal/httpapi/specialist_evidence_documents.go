package httpapi

import (
	"context"
	"errors"
	"io"
	"net/http"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/specialist"
)

type evidenceDocumentStore interface {
	SubmitEvidenceDocument(string, string, string, []byte) (specialist.Profile, error)
	ReadEvidenceDocument(context.Context, string, string, bool) (string, []byte, error)
}

func registerSpecialistEvidenceDocuments(mux *http.ServeMux, store specialist.Store, sessions *clientSessionManager, sessionErr error) {
	documents, supported := store.(evidenceDocumentStore)
	if !supported {
		return
	}
	// Bound simultaneous buffered uploads, independent of request size.
	slots := make(chan struct{}, 4)
	registerSpecialistOnboardingRoute(mux, "POST", "/v1/specialist/evidence/document", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if !accountPairOrigin(r) {
			writeSpecialistError(w, r, 403, "ORIGIN_DENIED", "Недопустимый источник запроса.")
			return
		}
		actor, ok := specialistOnboardingIdentity(w, r, sessions, sessionErr)
		if !ok {
			return
		}
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
		default:
			writeSpecialistError(w, r, 429, "DOCUMENT_UPLOAD_BUSY", "Повторите загрузку позже.")
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, specialist.MaxEvidenceDocumentBytes)
		defer r.Body.Close()
		payload, err := io.ReadAll(r.Body)
		if err != nil {
			writeSpecialistError(w, r, 400, "DOCUMENT_SIZE_INVALID", "Размер файла не должен превышать 5 МБ.")
			return
		}
		profile, err := documents.SubmitEvidenceDocument(actor, r.URL.Query().Get("topic_id"), r.URL.Query().Get("kind"), payload)
		if err != nil {
			if errors.Is(err, specialist.ErrOfferNotAuthorized) {
				writeSpecialistError(w, r, 403, "DOCUMENT_DENIED", "Доступ запрещён.")
				return
			}
			writeSpecialistFailure(w, r, err)
			return
		}
		writeJSON(w, 201, profile)
	})
	read := func(moderator bool) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "private, no-store")
			actor, ok := trustedClientIdentity(w, r, sessions, sessionErr, "")
			if !ok {
				return
			}
			media, payload, err := documents.ReadEvidenceDocument(r.Context(), actor, r.PathValue("id"), moderator)
			if err != nil {
				if errors.Is(err, specialist.ErrOfferNotAuthorized) {
					writeSpecialistError(w, r, 404, "DOCUMENT_UNAVAILABLE", "Документ недоступен.")
				} else {
					writeSpecialistError(w, r, 503, "DOCUMENT_UNAVAILABLE", "Документ временно недоступен.")
				}
				return
			}
			extension := map[string]string{"application/pdf": ".pdf", "image/jpeg": ".jpg", "image/png": ".png"}[media]
			if extension == "" {
				writeSpecialistError(w, r, 503, "DOCUMENT_UNAVAILABLE", "Документ временно недоступен.")
				return
			}
			w.Header().Set("Content-Type", media)
			w.Header().Set("Content-Disposition", "attachment; filename=qualification-document"+extension)
			w.Header().Set("X-Content-Type-Options", "nosniff")
			w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
			_, _ = w.Write(payload)
		}
	}
	mux.HandleFunc("GET /v1/specialist/evidence/{id}/document", read(false))
	mux.HandleFunc("GET /v1/admin/specialists/evidence/{id}/document", read(true))
}
