package httpapi

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/finance"
)

type specialistFinanceHistoryReader interface {
	ReadSpecialistFinanceHistory(context.Context, string, string, int) (finance.SpecialistHistory, error)
}

func registerSpecialistFinanceHistory(mux *http.ServeMux, store FinanceStore, sessions *clientSessionManager, sessionConfigErr error) {
	mux.HandleFunc("GET /v1/finance/specialist/orders", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if sessions == nil || sessionConfigErr != nil {
			writeDemandError(w, r, http.StatusServiceUnavailable, "CLIENT_SESSION_UNAVAILABLE", "Сессия клиента недоступна.", false, nil)
			return
		}
		identity, ok := trustedClientIdentity(w, r, sessions, sessionConfigErr, "")
		if !ok {
			return
		}
		history, ok := store.(specialistFinanceHistoryReader)
		if !ok {
			writeDemandError(w, r, http.StatusServiceUnavailable, "FINANCE_HISTORY_UNAVAILABLE", "История расчётов недоступна.", true, nil)
			return
		}
		query, parseErr := url.ParseQuery(r.URL.RawQuery)
		if parseErr != nil {
			writeDemandError(w, r, http.StatusBadRequest, "FINANCE_HISTORY_INVALID", "Некорректная страница истории.", false, nil)
			return
		}
		for key := range query {
			if key != "limit" && key != "after" {
				writeDemandError(w, r, http.StatusBadRequest, "FINANCE_HISTORY_INVALID", "Некорректная страница истории.", false, nil)
				return
			}
		}
		limit := 20
		after := query.Get("after")
		if raw := query.Get("limit"); raw != "" {
			parsed, err := strconv.Atoi(raw)
			if err != nil {
				limit = 0
			} else {
				limit = parsed
			}
		}
		if len(query["limit"]) > 1 || len(query["after"]) > 1 || limit < 1 || limit > 50 {
			writeDemandError(w, r, http.StatusBadRequest, "FINANCE_HISTORY_INVALID", "Некорректная страница истории.", false, nil)
			return
		}
		page, err := history.ReadSpecialistFinanceHistory(r.Context(), identity, after, limit)
		if errors.Is(err, finance.ErrHistoryInvalid) {
			writeDemandError(w, r, http.StatusBadRequest, "FINANCE_HISTORY_INVALID", "Некорректная страница истории.", false, nil)
			return
		}
		if errors.Is(err, finance.ErrHistoryDenied) {
			writeDemandError(w, r, http.StatusForbidden, "FINANCE_HISTORY_DENIED", "История недоступна для этой учётной записи.", false, nil)
			return
		}
		if errors.Is(err, finance.ErrHistoryCursorNotOwned) {
			writeDemandError(w, r, http.StatusNotFound, "FINANCE_HISTORY_CURSOR_NOT_FOUND", "Страница истории не найдена.", false, nil)
			return
		}
		if err != nil {
			writeDemandError(w, r, http.StatusServiceUnavailable, "FINANCE_HISTORY_UNAVAILABLE", "История расчётов недоступна.", true, nil)
			return
		}
		writeJSON(w, http.StatusOK, page)
	})
}
