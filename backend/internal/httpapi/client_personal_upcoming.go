package httpapi

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/clientpersonal"
)

type clientUpcomingReader interface {
	ReadClientUpcoming(context.Context, string, *clientpersonal.HistoryCursor, time.Time) (clientpersonal.UpcomingPage, error)
	ReadClientUpcomingBooking(context.Context, string, string, time.Time) (clientpersonal.UpcomingBooking, error)
}

func registerClientUpcoming(mux *http.ServeMux, store clientPersonalStore, sessions *clientSessionManager, configErr error, now func() time.Time) {
	const path = "/v1/client/personal/upcoming"
	owner := func(w http.ResponseWriter, r *http.Request) (string, clientUpcomingReader, bool) {
		w.Header().Set("Cache-Control", "private, no-store")
		actor, ok := requiredClientSessionIdentity(w, r, sessions, configErr)
		if !ok {
			return "", nil, false
		}
		if r.Header.Get("X-Client-Personal-Identity") != actor {
			writeDemandError(w, r, 403, "PERSONAL_SESSION_CHANGED", "Аккаунт изменился.", false, nil)
			return "", nil, false
		}
		reader, ok := store.(clientUpcomingReader)
		if !ok {
			writeClientPersonalUnavailable(w, r)
			return "", nil, false
		}
		return actor, reader, true
	}
	failed := func(w http.ResponseWriter, r *http.Request, err error) {
		switch {
		case errors.Is(err, clientpersonal.ErrIdentityNotFound):
			writeDemandError(w, r, 403, "PERSONAL_SESSION_CHANGED", "Аккаунт недоступен.", false, nil)
		case errors.Is(err, clientpersonal.ErrUpcomingChanged):
			writeDemandError(w, r, 409, "PERSONAL_UPCOMING_CHANGED", "Предстоящие записи изменились. Обновите список.", false, nil)
		case errors.Is(err, clientpersonal.ErrInvalidCursor):
			writeDemandError(w, r, 400, "PERSONAL_CURSOR_INVALID", "Страница недействительна.", false, nil)
		default:
			writeClientPersonalUnavailable(w, r)
		}
	}
	mux.HandleFunc("GET "+path+"/confirmed-owner", func(w http.ResponseWriter, r *http.Request) {
		actor, reader, ok := owner(w, r)
		if !ok {
			return
		}
		q, err := url.ParseQuery(r.URL.RawQuery)
		if err != nil || len(q) > 1 || len(q) == 1 && (!q.Has("after") || len(q["after"]) != 1 || q.Get("after") == "") {
			failed(w, r, clientpersonal.ErrInvalidCursor)
			return
		}
		cursor, err := clientpersonal.DecodeCursor(q.Get("after"))
		if err != nil {
			failed(w, r, err)
			return
		}
		page, err := reader.ReadClientUpcoming(r.Context(), actor, cursor, now())
		if err != nil {
			failed(w, r, err)
			return
		}
		if page.IdentityID != actor {
			writeClientPersonalUnavailable(w, r)
			return
		}
		writeJSON(w, 200, page)
	})
	mux.HandleFunc("GET "+path+"/{bookingID}/confirmed-owner", func(w http.ResponseWriter, r *http.Request) {
		actor, reader, ok := owner(w, r)
		if !ok {
			return
		}
		if r.URL.RawQuery != "" {
			failed(w, r, clientpersonal.ErrInvalidCursor)
			return
		}
		result, err := reader.ReadClientUpcomingBooking(r.Context(), actor, r.PathValue("bookingID"), now())
		if err != nil {
			failed(w, r, err)
			return
		}
		if result.IdentityID != actor || result.Item != nil && result.Item.ID != r.PathValue("bookingID") {
			writeClientPersonalUnavailable(w, r)
			return
		}
		writeJSON(w, 200, result)
	})
}
