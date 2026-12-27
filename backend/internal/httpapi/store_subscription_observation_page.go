package httpapi

import (
	"context"
	"errors"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/commerce"
	"net/http"
	"net/url"
	"strconv"
)

func registerStoreSubscriptionObservationPage(mux *http.ServeMux, store FinanceStore, sessions *clientSessionManager, sessionConfigErr error) {
	mux.HandleFunc("GET /v1/finance/subscriptions/{entitlementID}/observations", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		if sessions == nil || sessionConfigErr != nil {
			writeDemandError(w, r, 503, "CLIENT_SESSION_UNAVAILABLE", "Сессия клиента недоступна.", false, nil)
			return
		}
		owner, ok := trustedClientIdentity(w, r, sessions, sessionConfigErr, r.Header.Get("X-Subscription-Identity"))
		if !ok {
			return
		}
		if r.Header.Get("X-Subscription-Identity") == "" {
			writeDemandError(w, r, 403, "SUBSCRIPTION_SCOPE_CHANGED", "Сессия клиента изменилась.", false, nil)
			return
		}
		q, err := url.ParseQuery(r.URL.RawQuery)
		limit := 10
		if err == nil {
			if raw := q.Get("limit"); raw != "" {
				limit, err = strconv.Atoi(raw)
			}
		}
		invalid := err != nil || len(q["limit"]) > 1 || len(q["after"]) > 1 || limit < 1 || limit > 50
		for key := range q {
			if key != "limit" && key != "after" {
				invalid = true
			}
		}
		if invalid {
			writeDemandError(w, r, 400, "SUBSCRIPTION_HISTORY_INVALID", "Некорректная страница подписки.", false, nil)
			return
		}
		reader, supported := store.(interface {
			ReadStoreSubscriptionObservationPage(context.Context, string, string, string, int) (commerce.StoreSubscriptionObservationPage, error)
		})
		if !supported {
			writeDemandError(w, r, 503, "SUBSCRIPTION_HISTORY_UNAVAILABLE", "История подписки недоступна.", true, nil)
			return
		}
		out, err := reader.ReadStoreSubscriptionObservationPage(r.Context(), owner, r.PathValue("entitlementID"), q.Get("after"), limit)
		switch {
		case errors.Is(err, commerce.ErrSubscriptionHistoryForbidden):
			writeDemandError(w, r, 403, "SUBSCRIPTION_SCOPE_CHANGED", "Доступ к истории ограничен.", false, nil)
		case errors.Is(err, commerce.ErrSubscriptionHistoryInvalid):
			writeDemandError(w, r, 400, "SUBSCRIPTION_HISTORY_INVALID", "Некорректная страница подписки.", false, nil)
		case errors.Is(err, commerce.ErrSubscriptionHistoryCursor):
			writeDemandError(w, r, 404, "SUBSCRIPTION_HISTORY_CURSOR_NOT_FOUND", "Подписка или страница не найдена.", false, nil)
		case err != nil || out.IdentityID != owner || out.EntitlementID != r.PathValue("entitlementID"):
			writeDemandError(w, r, 503, "SUBSCRIPTION_HISTORY_UNAVAILABLE", "История подписки недоступна.", true, nil)
		default:
			current, ok := trustedClientIdentity(w, r, sessions, sessionConfigErr, owner)
			if !ok {
				return
			}
			if current != owner {
				writeDemandError(w, r, 403, "SUBSCRIPTION_SCOPE_CHANGED", "Сессия клиента изменилась.", false, nil)
				return
			}
			writeJSON(w, 200, out)
		}
	})
}
