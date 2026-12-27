package httpapi

import (
	"context"
	"errors"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/commerce"
	"net/http"
	"net/url"
	"strconv"
)

type subscriptionHistoryReader interface {
	ReadStoreSubscriptionHistory(context.Context, string, string, int) (commerce.StoreSubscriptionHistory, error)
}

func registerStoreSubscriptionHistory(mux *http.ServeMux, store FinanceStore, sessions *clientSessionManager, sessionConfigErr error) {
	registerStoreSubscriptionObservationPage(mux, store, sessions, sessionConfigErr)
	mux.HandleFunc("GET /v1/finance/subscriptions", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if sessions == nil || sessionConfigErr != nil {
			writeDemandError(w, r, http.StatusServiceUnavailable, "CLIENT_SESSION_UNAVAILABLE", "Сессия клиента недоступна.", false, nil)
			return
		}
		owner, ok := trustedClientIdentity(w, r, sessions, sessionConfigErr, "")
		if !ok {
			return
		}
		history, ok := store.(subscriptionHistoryReader)
		if !ok {
			writeDemandError(w, r, http.StatusServiceUnavailable, "SUBSCRIPTION_HISTORY_UNAVAILABLE", "История подписок недоступна.", true, nil)
			return
		}
		query, err := url.ParseQuery(r.URL.RawQuery)
		if err != nil {
			writeDemandError(w, r, http.StatusBadRequest, "SUBSCRIPTION_HISTORY_INVALID", "Некорректная страница подписок.", false, nil)
			return
		}
		for name := range query {
			if name != "limit" && name != "after" {
				writeDemandError(w, r, http.StatusBadRequest, "SUBSCRIPTION_HISTORY_INVALID", "Некорректная страница подписок.", false, nil)
				return
			}
		}
		limit := 20
		if raw := query.Get("limit"); raw != "" {
			limit, err = strconv.Atoi(raw)
		}
		if err != nil || len(query["limit"]) > 1 || len(query["after"]) > 1 || limit < 1 || limit > 50 {
			writeDemandError(w, r, http.StatusBadRequest, "SUBSCRIPTION_HISTORY_INVALID", "Некорректная страница подписок.", false, nil)
			return
		}
		out, err := history.ReadStoreSubscriptionHistory(r.Context(), owner, query.Get("after"), limit)
		if errors.Is(err, commerce.ErrSubscriptionHistoryForbidden) {
			writeDemandError(w, r, 403, "SUBSCRIPTION_SCOPE_CHANGED", "Доступ к подпискам ограничен.", false, nil)
			return
		}
		if errors.Is(err, commerce.ErrSubscriptionHistoryInvalid) {
			writeDemandError(w, r, http.StatusBadRequest, "SUBSCRIPTION_HISTORY_INVALID", "Некорректная страница подписок.", false, nil)
			return
		}
		if errors.Is(err, commerce.ErrSubscriptionHistoryCursor) {
			writeDemandError(w, r, http.StatusNotFound, "SUBSCRIPTION_HISTORY_CURSOR_NOT_FOUND", "Страница подписок не найдена.", false, nil)
			return
		}
		if err != nil || out.IdentityID != owner {
			writeDemandError(w, r, http.StatusServiceUnavailable, "SUBSCRIPTION_HISTORY_UNAVAILABLE", "История подписок недоступна.", true, nil)
			return
		}
		current, ok := trustedClientIdentity(w, r, sessions, sessionConfigErr, "")
		if !ok {
			return
		}
		if current != owner {
			writeDemandError(w, r, http.StatusForbidden, "SUBSCRIPTION_SCOPE_CHANGED", "Сессия клиента изменилась.", false, nil)
			return
		}
		writeJSON(w, http.StatusOK, out)
	})
}
