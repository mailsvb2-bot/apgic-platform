package httpapi

import (
	"net/http"
	"net/url"
	"strconv"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/academy"
)

func registerAcademySellerBankHistory(mux *http.ServeMux, store academyStore, sessions *clientSessionManager, sessionErr error) {
	mux.HandleFunc("GET /v1/academy/author/bank/orders", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		actor, ok := academyIdentity(w, r, sessions, sessionErr)
		if !ok {
			return
		}
		q, err := url.ParseQuery(r.URL.RawQuery)
		if err != nil {
			academyHTTPError(w, r, academy.ErrInvalid)
			return
		}
		for field, values := range q {
			if (field != "limit" && field != "cursor") || len(values) != 1 {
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
		if limit < 1 || limit > 50 || (cursor != "" && !academyUUID(cursor)) {
			academyHTTPError(w, r, academy.ErrInvalid)
			return
		}
		reader, ok := store.(interface {
			AcademySellerBankHistory(string, string, int) (academy.SellerBankOrderHistory, error)
		})
		if !ok {
			academyHTTPError(w, r, academy.ErrUnavailable)
			return
		}
		history, err := reader.AcademySellerBankHistory(actor, cursor, limit)
		if err != nil {
			academyHTTPError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, history)
	})
}
