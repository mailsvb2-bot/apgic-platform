package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/demand"
)

func registerWaitlist(mux *http.ServeMux, service *demand.Service, sessions *clientSessionManager, configErr error) {
	auth := func(w http.ResponseWriter, r *http.Request) (string, bool) {
		w.Header().Set("Cache-Control", "private, no-store")
		owner, ok := requiredClientSessionIdentity(w, r, sessions, configErr)
		if !ok {
			return "", false
		}
		if expected := r.Header.Get("X-Waitlist-Identity"); expected != "" && expected != owner {
			writeDemandError(w, r, 403, "WAITLIST_DENIED", "Учётная запись изменилась.", false, nil)
			return "", false
		}
		return owner, true
	}
	decode := func(w http.ResponseWriter, r *http.Request, target any) bool {
		d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
		d.DisallowUnknownFields()
		return d.Decode(target) == nil && d.Decode(new(any)) == io.EOF
	}
	fail := func(w http.ResponseWriter, r *http.Request, err error) {
		switch {
		case errors.Is(err, demand.ErrWaitlistInvalid):
			writeDemandError(w, r, 400, "WAITLIST_INVALID", "Проверьте параметры ожидания.", false, nil)
		case errors.Is(err, demand.ErrWaitlistNotFound):
			writeDemandError(w, r, 404, "WAITLIST_NOT_FOUND", "Запрос ожидания не найден.", false, nil)
		case errors.Is(err, demand.ErrWaitlistDenied):
			writeDemandError(w, r, 403, "WAITLIST_DENIED", "Лист ожидания недоступен для этой учётной записи.", false, nil)
		case errors.Is(err, demand.ErrWaitlistUnavailable):
			writeDemandError(w, r, 503, "WAITLIST_UNAVAILABLE", "Лист ожидания недоступен.", true, nil)
		default:
			writeDemandFailure(w, r, err)
		}
	}
	mux.HandleFunc("GET /v1/client/waitlist", func(w http.ResponseWriter, r *http.Request) {
		owner, ok := auth(w, r)
		if !ok {
			return
		}
		if r.URL.RawQuery != "" {
			fail(w, r, demand.ErrWaitlistInvalid)
			return
		}
		result, err := service.Waitlist(r.Context(), owner)
		if err != nil {
			fail(w, r, err)
			return
		}
		writeJSON(w, 200, map[string]any{"identity_id": owner, "entries": result})
	})
	mux.HandleFunc("POST /v1/client/waitlist", func(w http.ResponseWriter, r *http.Request) {
		owner, ok := auth(w, r)
		if !ok {
			return
		}
		var req demand.WaitRequest
		if !decode(w, r, &req) || req.ID != "" || req.Rescheduled || req.AvailabilityNotifiedAt != nil || req.AvailabilityNotice != nil {
			fail(w, r, demand.ErrWaitlistInvalid)
			return
		}
		result, err := service.JoinWaitlist(r.Context(), owner, req)
		if err != nil {
			fail(w, r, err)
			return
		}
		writeJSON(w, 201, result)
	})
	mux.HandleFunc("DELETE /v1/client/waitlist/{id}", func(w http.ResponseWriter, r *http.Request) {
		owner, ok := auth(w, r)
		if !ok {
			return
		}
		if err := service.LeaveWaitlist(r.Context(), owner, r.PathValue("id")); err != nil {
			fail(w, r, err)
			return
		}
		w.WriteHeader(204)
	})
	mux.HandleFunc("POST /v1/client/waitlist/{id}/reschedule", func(w http.ResponseWriter, r *http.Request) {
		owner, ok := auth(w, r)
		if !ok {
			return
		}
		var req struct {
			SlotID string `json:"slot_id"`
		}
		if !decode(w, r, &req) || req.SlotID == "" {
			fail(w, r, demand.ErrWaitlistInvalid)
			return
		}
		status, err := service.RescheduleWaitlist(r.Context(), owner, r.PathValue("id"), req.SlotID)
		if err != nil {
			fail(w, r, err)
			return
		}
		writeJSON(w, 200, status)
	})
	mux.HandleFunc("POST /v1/client/waitlist/{id}/accept", func(w http.ResponseWriter, r *http.Request) {
		owner, ok := auth(w, r)
		if !ok {
			return
		}
		var req struct {
			SlotID string `json:"slot_id"`
		}
		if !decode(w, r, &req) || req.SlotID == "" {
			fail(w, r, demand.ErrWaitlistInvalid)
			return
		}
		hold, err := service.AcceptWaitlist(r.Context(), owner, r.PathValue("id"), req.SlotID)
		if err != nil {
			fail(w, r, err)
			return
		}
		writeJSON(w, 201, hold)
	})
}
