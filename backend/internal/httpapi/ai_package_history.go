package httpapi

import (
	"context"
	"errors"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/commerce"
	"net/http"
	"net/url"
	"strconv"
)

type aiPackageHistoryReader interface {
	ReadAIPackageHistory(context.Context, string, string, int) (commerce.AIPackageHistory, error)
}

func registerAIPackageHistory(mux *http.ServeMux, store FinanceStore, sessions *clientSessionManager, sessionConfigErr error) {
	mux.HandleFunc("GET /v1/finance/ai-packages", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if sessions == nil || sessionConfigErr != nil {
			writeDemandError(w, r, 503, "CLIENT_SESSION_UNAVAILABLE", "Сессия клиента недоступна.", false, nil)
			return
		}
		owner, ok := trustedClientIdentity(w, r, sessions, sessionConfigErr, "")
		if !ok {
			return
		}
		history, ok := store.(aiPackageHistoryReader)
		if !ok {
			writeDemandError(w, r, 503, "AI_PACKAGE_HISTORY_UNAVAILABLE", "История пакетов недоступна.", true, nil)
			return
		}
		query, err := url.ParseQuery(r.URL.RawQuery)
		if err != nil {
			writeDemandError(w, r, 400, "AI_PACKAGE_HISTORY_INVALID", "Некорректная страница пакетов.", false, nil)
			return
		}
		for name := range query {
			if name != "limit" && name != "after" {
				writeDemandError(w, r, 400, "AI_PACKAGE_HISTORY_INVALID", "Некорректная страница пакетов.", false, nil)
				return
			}
		}
		limit := 20
		if raw := query.Get("limit"); raw != "" {
			limit, err = strconv.Atoi(raw)
		}
		if err != nil || len(query["limit"]) > 1 || len(query["after"]) > 1 || limit < 1 || limit > 50 {
			writeDemandError(w, r, 400, "AI_PACKAGE_HISTORY_INVALID", "Некорректная страница пакетов.", false, nil)
			return
		}
		data, err := history.ReadAIPackageHistory(r.Context(), owner, query.Get("after"), limit)
		if errors.Is(err, commerce.ErrAIPackageHistoryInvalid) {
			writeDemandError(w, r, 400, "AI_PACKAGE_HISTORY_INVALID", "Некорректная страница пакетов.", false, nil)
			return
		}
		if errors.Is(err, commerce.ErrAIPackageHistoryCursor) {
			writeDemandError(w, r, 404, "AI_PACKAGE_HISTORY_CURSOR_NOT_FOUND", "Страница пакетов не найдена.", false, nil)
			return
		}
		if err != nil {
			writeDemandError(w, r, 503, "AI_PACKAGE_HISTORY_UNAVAILABLE", "История пакетов недоступна.", true, nil)
			return
		}
		if data.IdentityID != owner || data.CheckoutState != commerce.AIPackageCheckoutUnavailable {
			writeDemandError(w, r, 503, "AI_PACKAGE_HISTORY_UNAVAILABLE", "История пакетов недоступна.", true, nil)
			return
		}
		current, ok := trustedClientIdentity(w, r, sessions, sessionConfigErr, "")
		if !ok {
			return
		}
		if current != owner {
			writeDemandError(w, r, 403, "AI_PACKAGE_SCOPE_CHANGED", "Сессия клиента изменилась.", false, nil)
			return
		}
		writeJSON(w, 200, data)
	})
}
