package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/academy"
)

// Export is a complete, owner-scoped read projection of the canonical Academy
// snapshot, not an aggregation of independently capped cabinet list requests.
type academyHistoryReader interface {
	AcademyLearningHistoryExport(context.Context, string) (academy.LearningHistoryExport, error)
}

func registerAcademyHistoryExport(mux *http.ServeMux, store academyStore, sessions *clientSessionManager, sessionConfigErr error) {
	mux.HandleFunc("GET /v1/academy/me/history/export", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		if store == nil {
			academyHTTPError(w, r, academy.ErrUnavailable)
			return
		}
		actor, ok := academyIdentity(w, r, sessions, sessionConfigErr)
		if !ok {
			return
		}
		if expected := r.Header.Get("X-Academy-History-Identity"); expected != "" && expected != actor {
			academyHTTPError(w, r, academy.ErrDenied)
			return
		}
		reader, ok := store.(academyHistoryReader)
		if !ok {
			academyHTTPError(w, r, academy.ErrUnavailable)
			return
		}
		export, err := reader.AcademyLearningHistoryExport(r.Context(), actor)
		tooLarge := func() {
			writeDemandError(w, r, http.StatusRequestEntityTooLarge, "ACADEMY_HISTORY_EXPORT_TOO_LARGE", "История превышает предел полного экспорта. Неполный файл не создан.", false, nil)
		}
		if errors.Is(err, academy.ErrLearningHistoryTooLarge) {
			tooLarge()
			return
		}
		if err != nil {
			academyHTTPError(w, r, err)
			return
		}
		if export.IdentityID != actor || export.SchemaVersion != academy.LearningHistoryVersion || !export.Complete || export.GeneratedAt.IsZero() || export.Enrollments == nil {
			academyHTTPError(w, r, academy.ErrUnavailable)
			return
		}
		count := 0
		if len(export.Enrollments) > academy.LearningHistoryMaxEnrollments {
			tooLarge()
			return
		}
		for _, record := range export.Enrollments {
			count += len(record.Attempts)
			if count > academy.LearningHistoryMaxAttempts {
				tooLarge()
				return
			}
		}
		payload, err := json.Marshal(export)
		if err != nil {
			academyHTTPError(w, r, err)
			return
		}
		if len(payload) > academy.LearningHistoryMaxBytes {
			tooLarge()
			return
		}
		w.Header().Set("Content-Disposition", "attachment; filename=apgic-academy-history.json")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(payload)
	})
}
