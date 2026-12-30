package httpapi

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/clientpersonal"
)

type personalRequestReader interface {
	ReadClientRequestPage(context.Context, string, string, time.Time) (clientpersonal.RequestPage, error)
}

func registerClientRequests(mux *http.ServeMux, store clientPersonalStore, sessions *clientSessionManager, configErr error, now func() time.Time) {
	mux.HandleFunc("GET /v1/client/personal/requests/confirmed-owner", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		actor, ok := requiredClientSessionIdentity(w, r, sessions, configErr)
		if !ok {
			return
		}
		if r.Header.Get("X-Client-Personal-Identity") != actor {
			writeDemandError(w, r, 403, "PERSONAL_SESSION_CHANGED", "Аккаунт изменился.", false, nil)
			return
		}
		q, err := url.ParseQuery(r.URL.RawQuery)
		if err != nil || len(q) > 1 || len(q) == 1 && (!q.Has("after") || len(q["after"]) != 1 || !clientpersonal.ValidRequestCursor(q.Get("after"))) {
			writeDemandError(w, r, 400, "PERSONAL_CURSOR_INVALID", "Страница недействительна.", false, nil)
			return
		}
		reader, ok := store.(personalRequestReader)
		if !ok {
			writeClientPersonalUnavailable(w, r)
			return
		}
		page, err := reader.ReadClientRequestPage(r.Context(), actor, q.Get("after"), now())
		switch {
		case errors.Is(err, clientpersonal.ErrIdentityNotFound):
			writeDemandError(w, r, 403, "PERSONAL_SESSION_CHANGED", "Аккаунт недоступен.", false, nil)
		case errors.Is(err, clientpersonal.ErrRequestCursorChanged):
			writeDemandError(w, r, 409, "PERSONAL_REQUESTS_CHANGED", "Список запросов изменился. Обновите его.", false, nil)
		case errors.Is(err, clientpersonal.ErrInvalidCursor):
			writeDemandError(w, r, 400, "PERSONAL_CURSOR_INVALID", "Страница недействительна.", false, nil)
		case err != nil || page.IdentityID != actor:
			writeClientPersonalUnavailable(w, r)
		default:
			writeJSON(w, 200, page)
		}
	})
}
