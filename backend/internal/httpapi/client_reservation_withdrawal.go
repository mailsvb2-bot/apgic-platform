package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/specialist"
	"io"
	"net/http"
	"net/url"
)

type clientReservationOwner interface {
	ReadClientReservationWithdrawal(context.Context, string, string) (specialist.ReservationWithdrawal, error)
	ListClientReservations(context.Context, string) ([]specialist.ReservationWithdrawal, error)
	WithdrawClientReservation(context.Context, string, string, string) (specialist.ReservationWithdrawal, error)
}

func registerClientReservationWithdrawal(mux *http.ServeMux, store specialist.Store, sessions *clientSessionManager, sessionErr error) {
	auth := func(w http.ResponseWriter, r *http.Request) (clientReservationOwner, string, bool) {
		w.Header().Set("Cache-Control", "private, no-store")
		actor, ok := requiredClientSessionIdentity(w, r, sessions, sessionErr)
		if !ok {
			return nil, "", false
		}
		if expected := r.Header.Get("X-Reservation-Identity"); expected != "" && expected != actor {
			writeSpecialistError(w, r, 403, "RESERVATION_DENIED", "Сессия изменена.")
			return nil, "", false
		}
		if r.URL.Path != "/v1/client/reservations" && r.Method != "GET" && r.URL.RawQuery != "" {
			writeSpecialistError(w, r, 400, "RESERVATION_INVALID", "Неверные параметры.")
			return nil, "", false
		}
		owner, ok := store.(clientReservationOwner)
		if !ok {
			writeSpecialistError(w, r, 503, "RESERVATION_UNAVAILABLE", "Резервирование недоступно.")
			return nil, "", false
		}
		return owner, actor, true
	}
	fail := func(w http.ResponseWriter, r *http.Request, err error) bool {
		switch {
		case errors.Is(err, specialist.ErrOfferNotAuthorized):
			writeSpecialistError(w, r, 404, "RESERVATION_NOT_FOUND", "Резервирование недоступно.")
		case errors.Is(err, specialist.ErrSlotInvalid):
			writeSpecialistError(w, r, 400, "RESERVATION_INVALID", "Неверные параметры.")
		case errors.Is(err, specialist.ErrSlotConflict):
			writeSpecialistError(w, r, 409, "RESERVATION_CONFLICT", "Резерв изменился или требует проверки администратором.")
		case err != nil:
			writeSpecialistError(w, r, 503, "RESERVATION_UNAVAILABLE", "Не удалось подтвердить состояние.")
		default:
			return false
		}
		return true
	}
	mux.HandleFunc("GET /v1/client/reservations", func(w http.ResponseWriter, r *http.Request) {
		owner, actor, ok := auth(w, r)
		if !ok {
			return
		}
		q, queryErr := url.ParseQuery(r.URL.RawQuery)
		after := q.Get("after")
		if queryErr != nil || len(q) > 1 || len(q) > 0 && (len(q["after"]) != 1 || after == "") {
			writeSpecialistError(w, r, 400, "RESERVATION_INVALID", "Неверные параметры.")
			return
		}
		if pager, ok := owner.(interface {
			ClientReservationPage(context.Context, string, string) (specialist.ReservationPage, error)
		}); ok {
			page, err := pager.ClientReservationPage(r.Context(), actor, after)
			if fail(w, r, err) {
				return
			}
			writeJSON(w, 200, map[string]any{"identity_id": actor, "items": page.Items, "next_cursor": page.NextCursor})
			return
		}
		if after != "" {
			writeSpecialistError(w, r, 503, "RESERVATION_UNAVAILABLE", "Продолжение списка недоступно.")
			return
		}
		result, err := owner.ListClientReservations(r.Context(), actor)
		if fail(w, r, err) {
			return
		}
		writeJSON(w, 200, map[string]any{"identity_id": actor, "items": result})
	})
	mux.HandleFunc("GET /v1/client/reservations/{id}/withdrawal", func(w http.ResponseWriter, r *http.Request) {
		owner, actor, ok := auth(w, r)
		if !ok {
			return
		}
		q, queryErr := url.ParseQuery(r.URL.RawQuery)
		if queryErr != nil || len(q) > 1 || len(q) > 0 && (len(q["receipt_revision"]) != 1 || q.Get("receipt_revision") == "") {
			writeSpecialistError(w, r, 400, "RESERVATION_INVALID", "Неверные параметры.")
			return
		}
		var result specialist.ReservationWithdrawal
		var err error
		if revision := q.Get("receipt_revision"); revision != "" {
			reader, supported := owner.(interface {
				ReadClientReservationWithdrawalReceipt(context.Context, string, string, string) (specialist.ReservationWithdrawal, error)
			})
			if !supported {
				writeSpecialistError(w, r, 503, "RESERVATION_UNAVAILABLE", "Подтверждение недоступно.")
				return
			}
			result, err = reader.ReadClientReservationWithdrawalReceipt(r.Context(), actor, r.PathValue("id"), revision)
		} else {
			result, err = owner.ReadClientReservationWithdrawal(r.Context(), actor, r.PathValue("id"))
		}
		if fail(w, r, err) {
			return
		}
		writeJSON(w, 200, result)
	})
	mux.HandleFunc("POST /v1/client/reservations/{id}/withdrawal", func(w http.ResponseWriter, r *http.Request) {
		owner, actor, ok := auth(w, r)
		if !ok {
			return
		}
		var body struct {
			Revision string `json:"revision"`
		}
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2048))
		decoder.DisallowUnknownFields()
		if decoder.Decode(&body) != nil || decoder.Decode(new(any)) != io.EOF {
			writeSpecialistError(w, r, 400, "RESERVATION_INVALID", "Неверные параметры.")
			return
		}
		result, err := owner.WithdrawClientReservation(r.Context(), actor, r.PathValue("id"), body.Revision)
		if fail(w, r, err) {
			return
		}
		writeJSON(w, 200, result)
	})
}
