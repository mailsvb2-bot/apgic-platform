package httpapi

import (
	"context"
	"net/http"
	"net/url"
	"strconv"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/liveevents"
)

type liveEventPurchaseHistoryReader interface {
	ReadLiveEventPurchaseHistory(context.Context, string, string, int) (liveevents.PurchaseHistory, error)
}

func registerLiveEventPurchaseHistory(mux *http.ServeMux, store LiveEventStore, sessions *clientSessionManager, sessionErr error) {
	mux.HandleFunc("GET /v1/live-events/me/purchases", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		if sessions == nil || sessionErr != nil {
			writeDemandError(w, r, 503, "CLIENT_SESSION_UNAVAILABLE", "Сессия клиента недоступна.", false, nil)
			return
		}
		actor, ok := trustedClientIdentity(w, r, sessions, sessionErr, "")
		if !ok {
			return
		}
		reader, ok := store.(liveEventPurchaseHistoryReader)
		if !ok {
			liveError(w, r, liveevents.ErrUnavailable)
			return
		}
		p, err := url.ParseQuery(r.URL.RawQuery)
		if err != nil {
			liveError(w, r, liveevents.ErrInvalid)
			return
		}
		for name := range p {
			if name != "limit" && name != "after" {
				liveError(w, r, liveevents.ErrInvalid)
				return
			}
		}
		limit := 20
		if p.Get("limit") != "" {
			limit, err = strconv.Atoi(p.Get("limit"))
		}
		if err != nil || limit < 1 || limit > 50 || len(p["limit"]) > 1 || len(p["after"]) > 1 {
			liveError(w, r, liveevents.ErrInvalid)
			return
		}
		history, err := reader.ReadLiveEventPurchaseHistory(r.Context(), actor, p.Get("after"), limit)
		if err != nil {
			liveError(w, r, err)
			return
		}
		if history.IdentityID != actor {
			liveError(w, r, liveevents.ErrUnavailable)
			return
		}
		current, ok := trustedClientIdentity(w, r, sessions, sessionErr, "")
		if !ok {
			return
		}
		if current != actor {
			liveError(w, r, liveevents.ErrForbidden)
			return
		}
		writeJSON(w, http.StatusOK, history)
	})
}
