package httpapi

import (
	"context"
	"errors"
	"net/http"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/clientpersonal"
)

type bookingNoticeReader interface {
	ReadBookingNotices(context.Context, string) (clientpersonal.BookingNoticePage, error)
}

func registerBookingNoticeHistory(mux *http.ServeMux, store clientPersonalStore, sessions *clientSessionManager, sessionConfigErr error) {
	registerBookingNoticePage(mux, store, sessions, sessionConfigErr)
	mux.HandleFunc("GET /v1/client/booking-notices", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		identity, ok := requiredClientSessionIdentity(w, r, sessions, sessionConfigErr)
		if !ok {
			return
		}
		if r.URL.RawQuery != "" {
			writeDemandError(w, r, 400, "BOOKING_NOTICE_QUERY_INVALID", "История определяется подтверждённой сессией.", false, nil)
			return
		}
		if expected := r.Header.Get("X-Booking-Notice-Identity"); expected != "" && expected != identity {
			writeDemandError(w, r, 403, "BOOKING_NOTICE_DENIED", "Учётная запись изменилась.", false, nil)
			return
		}
		reader, ok := store.(bookingNoticeReader)
		if !ok {
			writeClientPersonalUnavailable(w, r)
			return
		}
		page, err := reader.ReadBookingNotices(r.Context(), identity)
		if errors.Is(err, clientpersonal.ErrBookingNoticeDenied) {
			writeDemandError(w, r, 403, "BOOKING_NOTICE_DENIED", "История недоступна для этой учётной записи.", false, nil)
			return
		}
		if err != nil {
			writeClientPersonalUnavailable(w, r)
			return
		}
		writeJSON(w, 200, page)
	})
}
