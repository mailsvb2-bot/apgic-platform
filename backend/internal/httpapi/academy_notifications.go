package httpapi

import (
	"context"
	"net/http"
	"net/url"
	"strconv"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/academy"
)

type academyNotificationPreferencesStore interface {
	AcademyNotificationPreferences(string) (academy.NotificationPreferences, error)
	AcademySaveNotificationPreferences(string, academy.NotificationPreferences) (academy.NotificationPreferences, error)
}

func registerAcademyNotificationPreferences(mux *http.ServeMux, store academyStore, sessions *clientSessionManager, sessionConfigErr error) {
	mux.HandleFunc("GET /v1/academy/me/notifications", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		actor, ok := academyIdentity(w, r, sessions, sessionConfigErr)
		if !ok {
			return
		}
		if expected := r.Header.Get("X-Academy-Notification-Identity"); expected != "" && expected != actor {
			academyHTTPError(w, r, academy.ErrDenied)
			return
		}
		owner, ok := store.(academyNotificationPreferencesStore)
		if !ok {
			academyHTTPError(w, r, academy.ErrUnavailable)
			return
		}
		value, err := owner.AcademyNotificationPreferences(actor)
		if err != nil {
			academyHTTPError(w, r, err)
			return
		}
		w.Header().Set("Cache-Control", "private, no-store")
		writeJSON(w, http.StatusOK, value)
	})
	mux.HandleFunc("POST /v1/academy/me/notifications", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		actor, ok := academyIdentity(w, r, sessions, sessionConfigErr)
		if !ok {
			return
		}
		if expected := r.Header.Get("X-Academy-Notification-Identity"); expected != "" && expected != actor {
			academyHTTPError(w, r, academy.ErrDenied)
			return
		}
		owner, ok := store.(academyNotificationPreferencesStore)
		if !ok {
			academyHTTPError(w, r, academy.ErrUnavailable)
			return
		}
		var input academy.NotificationPreferences
		if !academyRead(w, r, &input) {
			return
		}
		value, err := owner.AcademySaveNotificationPreferences(actor, input)
		if err != nil {
			academyHTTPError(w, r, err)
			return
		}
		w.Header().Set("Cache-Control", "private, no-store")
		writeJSON(w, http.StatusOK, value)
	})
	mux.HandleFunc("GET /v1/academy/me/learning-notices", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		actor, ok := academyIdentity(w, r, sessions, sessionConfigErr)
		if !ok {
			return
		}
		if expected := r.Header.Get("X-Academy-Notification-Identity"); expected != "" && expected != actor {
			academyHTTPError(w, r, academy.ErrDenied)
			return
		}
		q, err := url.ParseQuery(r.URL.RawQuery)
		if err != nil {
			academyHTTPError(w, r, academy.ErrInvalid)
			return
		}
		for field, values := range q {
			if (field != "limit" && field != "cursor") || len(values) != 1 || values[0] == "" {
				academyHTTPError(w, r, academy.ErrInvalid)
				return
			}
		}
		cursor, limit := q.Get("cursor"), 20
		if value := q.Get("limit"); value != "" {
			limit, err = strconv.Atoi(value)
			if err != nil {
				academyHTTPError(w, r, academy.ErrInvalid)
				return
			}
		}
		if limit < 1 || limit > 50 || cursor != "" && !academyUUID(cursor) {
			academyHTTPError(w, r, academy.ErrInvalid)
			return
		}
		reader, ok := store.(interface {
			AcademyLearningNotices(context.Context, string, string, int) (academy.LearningNoticePage, error)
		})
		if !ok {
			academyHTTPError(w, r, academy.ErrUnavailable)
			return
		}
		result, err := reader.AcademyLearningNotices(r.Context(), actor, cursor, limit)
		if err != nil {
			academyHTTPError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, result)
	})

}
