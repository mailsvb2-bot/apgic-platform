package httpapi

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/finance"
)

type specialistFinanceReportReader interface {
	ReadSpecialistFinanceReport(context.Context, string, string, string) (finance.SpecialistReport, error)
}
type specialistFinanceHistoryReader interface {
	ReadSpecialistFinanceHistory(context.Context, string, string, int) (finance.SpecialistHistory, error)
}

func registerSpecialistFinanceHistory(mux *http.ServeMux, store FinanceStore, sessions *clientSessionManager, sessionConfigErr error) {
	mux.HandleFunc("GET /v1/finance/specialist/report", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		if sessions == nil || sessionConfigErr != nil {
			writeDemandError(w, r, 503, "CLIENT_SESSION_UNAVAILABLE", "Сессия клиента недоступна.", false, nil)
			return
		}
		identity, ok := trustedClientIdentity(w, r, sessions, sessionConfigErr, "")
		if !ok {
			return
		}
		if expected := r.Header.Get("X-Finance-Identity"); expected != "" && expected != identity {
			writeDemandError(w, r, 403, "FINANCE_HISTORY_DENIED", "Учётная запись изменилась.", false, nil)
			return
		}
		history, ok := store.(specialistFinanceReportReader)
		if !ok {
			writeDemandError(w, r, 503, "FINANCE_HISTORY_UNAVAILABLE", "Отчёт расчётов недоступен.", true, nil)
			return
		}
		query, err := url.ParseQuery(r.URL.RawQuery)
		if err != nil || len(query) != 2 || len(query["from"]) != 1 || len(query["until"]) != 1 {
			writeDemandError(w, r, 400, "FINANCE_REPORT_INVALID", "Укажите корректный период отчёта UTC.", false, nil)
			return
		}
		if _, _, err = finance.ParseSpecialistReportPeriod(query.Get("from"), query.Get("until")); err != nil {
			writeDemandError(w, r, 400, "FINANCE_REPORT_INVALID", "Укажите корректный период отчёта UTC.", false, nil)
			return
		}
		page, err := history.ReadSpecialistFinanceReport(r.Context(), identity, query.Get("from"), query.Get("until"))
		switch {
		case errors.Is(err, finance.ErrReportInvalid):
			writeDemandError(w, r, 400, "FINANCE_REPORT_INVALID", "Укажите корректный период отчёта UTC.", false, nil)
		case errors.Is(err, finance.ErrHistoryDenied):
			writeDemandError(w, r, 403, "FINANCE_HISTORY_DENIED", "Отчёт недоступен для этой учётной записи.", false, nil)
		case errors.Is(err, finance.ErrReportTooLarge):
			writeDemandError(w, r, 409, "FINANCE_REPORT_TOO_LARGE", "В периоде более 100 заказов. Уменьшите период; отчёт не был усечён.", false, nil)
		case err != nil:
			writeDemandError(w, r, 503, "FINANCE_HISTORY_UNAVAILABLE", "Отчёт расчётов недоступен.", true, nil)
		default:
			writeJSON(w, 200, page)
		}
	})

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
		if expected := r.Header.Get("X-Finance-Identity"); expected != "" && expected != identity {
			writeDemandError(w, r, http.StatusForbidden, "FINANCE_HISTORY_DENIED", "Учётная запись изменилась.", false, nil)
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
