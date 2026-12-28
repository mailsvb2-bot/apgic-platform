package httpapi

import (
	"context"
	"errors"
	"net/http"
	"net/url"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/clientpersonal"
)

func registerBookingNoticePage(mux *http.ServeMux, store clientPersonalStore, sessions *clientSessionManager, configErr error) {
	mux.HandleFunc("GET /v1/client/booking-notices/history", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		identity, ok := requiredClientSessionIdentity(w, r, sessions, configErr)
		if !ok {
			return
		}
		if r.Header.Get("X-Booking-Notice-Identity") != identity {
			writeDemandError(w, r, 403, "BOOKING_NOTICE_DENIED", "Учётная запись изменилась.", false, nil)
			return
		}
		query, err := url.ParseQuery(r.URL.RawQuery)
		role, cursor := query.Get("role"), query.Get("after")
		if err != nil || len(query["role"]) != 1 || len(query["after"]) > 1 || len(query) > 2 ||
			(len(query) == 2 && !query.Has("after")) || !clientpersonal.ValidBookingNoticeHistoryRequest(role, cursor) {
			writeDemandError(w, r, 400, "BOOKING_NOTICE_QUERY_INVALID", "Некорректная страница уведомлений.", false, nil)
			return
		}
		reader, ok := store.(interface {
			ReadBookingNoticeHistory(context.Context, string, string, string) (clientpersonal.BookingNoticeHistoryPage, error)
		})
		if !ok {
			writeClientPersonalUnavailable(w, r)
			return
		}
		page, err := reader.ReadBookingNoticeHistory(r.Context(), identity, role, cursor)
		if errors.Is(err, clientpersonal.ErrBookingNoticeDenied) {
			writeDemandError(w, r, 403, "BOOKING_NOTICE_DENIED", "История недоступна для этой учётной записи.", false, nil)
			return
		}
		if errors.Is(err, clientpersonal.ErrBookingNoticeCursor) {
			writeDemandError(w, r, 404, "BOOKING_NOTICE_CURSOR_NOT_FOUND", "Страница недоступна.", false, nil)
			return
		}
		if err != nil {
			writeClientPersonalUnavailable(w, r)
			return
		}
		writeJSON(w, 200, page)
	})
}
