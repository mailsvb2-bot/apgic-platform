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
type freeLiveRegistrationHistoryReader interface {
	ReadFreeLiveRegistrationHistory(context.Context, string, string, int) (liveevents.FreeRegistrationHistory, error)
}

func registerLiveEventPurchaseHistory(mux *http.ServeMux, store LiveEventStore, sessions *clientSessionManager, sessionErr error) {
	registerOwnedLiveHistory(mux, "GET /v1/live-events/me/purchases", sessions, sessionErr,
		func(ctx context.Context, actor, after string, limit int) (liveevents.PurchaseHistory, error) {
			if reader, ok := store.(liveEventPurchaseHistoryReader); ok {
				return reader.ReadLiveEventPurchaseHistory(ctx, actor, after, limit)
			}
			return liveevents.PurchaseHistory{}, liveevents.ErrUnavailable
		}, func(history liveevents.PurchaseHistory) string { return history.IdentityID })
	mux.HandleFunc("GET /v1/live-events/me/purchases/{holdID}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		if sessions == nil || sessionErr != nil {
			writeDemandError(w, r, 503, "CLIENT_SESSION_UNAVAILABLE", "Сессия клиента недоступна.", false, nil)
			return
		}
		actor, ok := trustedClientIdentity(w, r, sessions, sessionErr, "")
		if !ok {
			return
		}
		if r.Header.Get("X-Live-Identity") != actor {
			liveError(w, r, liveevents.ErrForbidden)
			return
		}
		if r.URL.RawQuery != "" {
			liveError(w, r, liveevents.ErrInvalid)
			return
		}
		reader, ok := store.(interface {
			ReadLiveEventPurchaseDetail(context.Context, string, string) (liveevents.PurchaseDetail, error)
		})
		if !ok {
			liveError(w, r, liveevents.ErrUnavailable)
			return
		}
		detail, err := reader.ReadLiveEventPurchaseDetail(r.Context(), actor, r.PathValue("holdID"))
		if err != nil {
			liveError(w, r, err)
			return
		}
		if detail.IdentityID != actor || detail.Item.ID != r.PathValue("holdID") {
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
		writeJSON(w, 200, detail)
	})
}
func registerFreeLiveRegistrationHistory(mux *http.ServeMux, store LiveEventStore, sessions *clientSessionManager, sessionErr error) {
	registerOwnedLiveHistory(mux, "GET /v1/live-events/me/registrations", sessions, sessionErr,
		func(ctx context.Context, actor, after string, limit int) (liveevents.FreeRegistrationHistory, error) {
			if reader, ok := store.(freeLiveRegistrationHistoryReader); ok {
				return reader.ReadFreeLiveRegistrationHistory(ctx, actor, after, limit)
			}
			return liveevents.FreeRegistrationHistory{}, liveevents.ErrUnavailable
		}, func(history liveevents.FreeRegistrationHistory) string { return history.IdentityID })
}

// Both paid and free views use exactly the same signed account, cursor,
// no-store and post-read identity boundary; only the underlying canonical
// projection differs. Neither endpoint has any mutation capability.
func registerOwnedLiveHistory[T any](mux *http.ServeMux, path string, sessions *clientSessionManager, sessionErr error, read func(context.Context, string, string, int) (T, error), identity func(T) string) {
	mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		if sessions == nil || sessionErr != nil {
			writeDemandError(w, r, 503, "CLIENT_SESSION_UNAVAILABLE", "Сессия клиента недоступна.", false, nil)
			return
		}
		actor, ok := trustedClientIdentity(w, r, sessions, sessionErr, "")
		if !ok {
			return
		}
		if expected := r.Header.Get("X-Live-Identity"); expected != "" && expected != actor {
			liveError(w, r, liveevents.ErrForbidden)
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
		history, err := read(r.Context(), actor, p.Get("after"), limit)
		if err != nil {
			liveError(w, r, err)
			return
		}
		if identity(history) != actor {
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
