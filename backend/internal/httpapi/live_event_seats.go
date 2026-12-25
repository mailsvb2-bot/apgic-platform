package httpapi

import (
	"context"
	"net/http"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/liveevents"
)

type liveSeatStore interface {
	ActivateLivePaidReservations(context.Context, string, string) (liveevents.Event, error)
	ReserveLiveEventSeat(context.Context, string, string, string) (liveevents.SeatHold, error)
	MyLiveEventSeat(context.Context, string, string) (*liveevents.SeatHold, error)
	CancelLiveEventSeat(context.Context, string, string) error
}

func registerLiveEventSeats(mux *http.ServeMux, store LiveEventStore, sessions *clientSessionManager, sessionErr error) {
	auth := func(w http.ResponseWriter, r *http.Request) (liveSeatStore, string, bool) {
		if r.Method != "GET" && !liveMutationAllowed(r) {
			liveError(w, r, liveevents.ErrForbidden)
			return nil, "", false
		}
		if sessions == nil || sessionErr != nil {
			writeDemandError(w, r, 503, "CLIENT_SESSION_UNAVAILABLE", "Не настроены защищённые сессии.", false, nil)
			return nil, "", false
		}
		actor, ok := trustedClientIdentity(w, r, sessions, sessionErr, "")
		if !ok {
			return nil, "", false
		}
		seats, ok := store.(liveSeatStore)
		if !ok {
			liveError(w, r, liveevents.ErrUnavailable)
			return nil, "", false
		}
		w.Header().Set("Cache-Control", "private, no-store")
		return seats, actor, true
	}
	mux.HandleFunc("POST /v1/live-events/{eventID}/enable-reservation-only", func(w http.ResponseWriter, r *http.Request) {
		seats, actor, ok := auth(w, r)
		if !ok {
			return
		}
		result, err := seats.ActivateLivePaidReservations(r.Context(), actor, r.PathValue("eventID"))
		if err != nil {
			liveError(w, r, err)
			return
		}
		writeJSON(w, 200, result)
	})
	mux.HandleFunc("POST /v1/live-events/{eventID}/seat-hold", func(w http.ResponseWriter, r *http.Request) {
		seats, actor, ok := auth(w, r)
		if !ok {
			return
		}
		result, err := seats.ReserveLiveEventSeat(r.Context(), actor, r.PathValue("eventID"), r.Header.Get("Idempotency-Key"))
		if err != nil {
			liveError(w, r, err)
			return
		}
		writeJSON(w, 201, result)
	})
	mux.HandleFunc("GET /v1/live-events/{eventID}/seat-hold", func(w http.ResponseWriter, r *http.Request) {
		seats, actor, ok := auth(w, r)
		if !ok {
			return
		}
		result, err := seats.MyLiveEventSeat(r.Context(), actor, r.PathValue("eventID"))
		if err != nil {
			liveError(w, r, err)
			return
		}
		writeJSON(w, 200, map[string]any{"hold": result})
	})
	mux.HandleFunc("DELETE /v1/live-events/{eventID}/seat-hold", func(w http.ResponseWriter, r *http.Request) {
		seats, actor, ok := auth(w, r)
		if !ok {
			return
		}
		if err := seats.CancelLiveEventSeat(r.Context(), actor, r.PathValue("eventID")); err != nil {
			liveError(w, r, err)
			return
		}
		w.WriteHeader(204)
	})
}
