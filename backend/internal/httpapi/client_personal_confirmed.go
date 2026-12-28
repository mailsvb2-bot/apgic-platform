package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/clientpersonal"
)

func registerConfirmedClientPersonal(mux *http.ServeMux, store clientPersonalStore, sessions *clientSessionManager, configErr error) {
	registerClientPersonalCheckInRoute(mux, "POST /v1/client/personal/check-ins/confirmed-owner", true, store, sessions, configErr)
	mux.HandleFunc("PUT /v1/client/personal/preferences/confirmed-owner", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		identity, ok := requiredClientSessionIdentity(w, r, sessions, configErr)
		if !ok {
			return
		}
		if r.Header.Get("X-Client-Personal-Identity") != identity {
			writeDemandError(w, r, 403, "PERSONAL_SESSION_CHANGED", "Аккаунт изменился. Обновите кабинет.", false, nil)
			return
		}
		owner, ok := store.(interface {
			UpdateClientPersonalPreferencesExpected(context.Context, string, clientpersonal.Preferences, clientpersonal.Preferences) (clientpersonal.Preferences, error)
		})
		if !ok {
			writeClientPersonalUnavailable(w, r)
			return
		}
		var input struct {
			Expected    *clientpersonal.Preferences `json:"expected"`
			Preferences *clientpersonal.Preferences `json:"preferences"`
		}
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192))
		dec.DisallowUnknownFields()
		var extra any
		if dec.Decode(&input) != nil || !errors.Is(dec.Decode(&extra), io.EOF) ||
			input.Expected == nil || input.Preferences == nil || input.Preferences.UpdatedAt != nil ||
			clientpersonal.ValidatePreferences(*input.Expected) != nil || clientpersonal.ValidatePreferences(*input.Preferences) != nil {
			writeDemandError(w, r, 400, "PERSONAL_PREFERENCES_INVALID", "Проверьте настройки и исходную версию.", false, nil)
			return
		}
		updated, err := owner.UpdateClientPersonalPreferencesExpected(r.Context(), identity, *input.Expected, *input.Preferences)
		switch {
		case errors.Is(err, clientpersonal.ErrIdentityNotFound):
			writeDemandError(w, r, 403, "PERSONAL_SESSION_CHANGED", "Аккаунт недоступен.", false, nil)
		case errors.Is(err, clientpersonal.ErrPersonalChanged):
			writeDemandError(w, r, 409, "PERSONAL_PREFERENCES_CHANGED", "Настройки уже изменились. Обновите кабинет.", false, nil)
		case err != nil:
			writeClientPersonalUnavailable(w, r)
		default:
			writeJSON(w, 200, updated)
		}
	})
	mux.HandleFunc("GET /v1/client/personal/check-ins/{bookingID}/confirmed-owner", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		identity, ok := requiredClientSessionIdentity(w, r, sessions, configErr)
		if !ok {
			return
		}
		if r.Header.Get("X-Client-Personal-Identity") != identity {
			writeDemandError(w, r, 403, "PERSONAL_SESSION_CHANGED", "Аккаунт изменился. Обновите кабинет.", false, nil)
			return
		}
		booking := r.PathValue("bookingID")
		if clientpersonal.ValidateCheckIn(clientpersonal.CheckInInput{BookingID: booking, ProgressCode: "UNSURE"}) != nil {
			writeDemandError(w, r, 400, "CHECK_IN_INVALID", "Проверьте запись.", false, nil)
			return
		}
		owner, ok := store.(interface {
			ReadClientCheckIn(context.Context, string, string) (clientpersonal.CheckIn, error)
		})
		if !ok {
			writeClientPersonalUnavailable(w, r)
			return
		}
		row, err := owner.ReadClientCheckIn(r.Context(), identity, booking)
		if errors.Is(err, clientpersonal.ErrCheckInNotEligible) {
			writeDemandError(w, r, 404, "CHECK_IN_NOT_AVAILABLE", "Ответ не найден.", false, nil)
			return
		}
		if err != nil {
			writeClientPersonalUnavailable(w, r)
			return
		}
		writeJSON(w, 200, row)
	})
}
