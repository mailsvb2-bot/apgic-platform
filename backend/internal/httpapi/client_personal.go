package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/clientpersonal"
)

type clientPersonalStore interface {
	ReadClientPersonal(context.Context, string, int, *clientpersonal.HistoryCursor, time.Time) (clientpersonal.View, error)
	UpdateClientPersonalPreferences(context.Context, string, clientpersonal.Preferences) (clientpersonal.Preferences, error)
	CreateClientCheckIn(context.Context, string, clientpersonal.CheckInInput) (clientpersonal.CheckIn, error)
}

func registerClientPersonal(mux *http.ServeMux, store clientPersonalStore, sessions *clientSessionManager, sessionConfigErr error, now func() time.Time) {
	registerClientPersonalCheckIn(mux, store, sessions, sessionConfigErr)
	registerClientUpcoming(mux, store, sessions, sessionConfigErr, now)
	registerClientRequests(mux, store, sessions, sessionConfigErr, now)
	registerConfirmedClientPersonal(mux, store, sessions, sessionConfigErr)
	registerBookingNoticeHistory(mux, store, sessions, sessionConfigErr)
	registerClientConsultationPurchases(mux, store, sessions, sessionConfigErr)
	registerConsultationPackagePreparation(mux, store, sessions, sessionConfigErr)
	mux.HandleFunc("GET /v1/client/personal", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		identity, ok := requiredClientSessionIdentity(w, r, sessions, sessionConfigErr)
		if !ok {
			return
		}
		if expected := r.Header.Get("X-Client-Personal-Identity"); expected != "" && expected != identity {
			writeDemandError(w, r, 403, "PERSONAL_SESSION_CHANGED", "Аккаунт изменился. Обновите кабинет.", false, nil)
			return
		}
		if store == nil {
			writeClientPersonalUnavailable(w, r)
			return
		}
		if r.URL.Query().Has("identity_id") {
			writeDemandError(w, r, http.StatusBadRequest, "PERSONAL_IDENTITY_NOT_ACCEPTED", "Идентификатор клиента задаётся сессией.", false, nil)
			return
		}
		limit := 20
		if raw := r.URL.Query().Get("limit"); raw != "" {
			n, err := strconv.Atoi(raw)
			if err != nil || n < 1 || n > clientpersonal.MaxHistoryLimit {
				writeDemandError(w, r, http.StatusBadRequest, "PERSONAL_LIMIT_INVALID", "Размер страницы истории недопустим.", false, nil)
				return
			}
			limit = n
		}
		cursor, err := clientpersonal.DecodeCursor(r.URL.Query().Get("history_cursor"))
		if err != nil {
			writeDemandError(w, r, http.StatusBadRequest, "PERSONAL_CURSOR_INVALID", "Курсор истории недействителен.", false, nil)
			return
		}
		view, err := store.ReadClientPersonal(r.Context(), identity, limit, cursor, now())
		if errors.Is(err, clientpersonal.ErrHistoryChanged) {
			writeDemandError(w, r, http.StatusConflict, "PERSONAL_HISTORY_CHANGED", "История изменилась. Обновите список с начала.", false, nil)
			return
		}
		if errors.Is(err, clientpersonal.ErrIdentityNotFound) {
			writeDemandError(w, r, http.StatusNotFound, "PERSONAL_IDENTITY_NOT_FOUND", "Профиль не найден.", false, nil)
			return
		}
		if err != nil {
			writeClientPersonalUnavailable(w, r)
			return
		}
		writeJSON(w, http.StatusOK, view)
	})
	mux.HandleFunc("PUT /v1/client/personal/preferences", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		identity, ok := requiredClientSessionIdentity(w, r, sessions, sessionConfigErr)
		if !ok {
			return
		}
		if store == nil {
			writeClientPersonalUnavailable(w, r)
			return
		}
		var p clientpersonal.Preferences
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&p); err != nil {
			writeDemandError(w, r, http.StatusBadRequest, "PERSONAL_PREFERENCES_INVALID", "Настройки не распознаны.", false, nil)
			return
		}
		var extra any
		if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
			writeDemandError(w, r, http.StatusBadRequest, "PERSONAL_PREFERENCES_INVALID", "Ожидался один объект настроек.", false, nil)
			return
		}
		p.DisplayName = strings.TrimSpace(p.DisplayName)
		if err := clientpersonal.ValidatePreferences(p); err != nil {
			writeDemandError(w, r, http.StatusBadRequest, "PERSONAL_PREFERENCES_INVALID", "Проверьте имя, язык и часовой пояс.", false, nil)
			return
		}
		updated, err := store.UpdateClientPersonalPreferences(r.Context(), identity, p)
		if err != nil {
			writeClientPersonalUnavailable(w, r)
			return
		}
		writeJSON(w, http.StatusOK, updated)
	})
}

// A client-reported signal is not an attestation of provider session completion.
func registerClientPersonalCheckIn(mux *http.ServeMux, store clientPersonalStore, sessions *clientSessionManager, sessionConfigErr error) {
	registerClientPersonalCheckInRoute(mux, "POST /v1/client/personal/check-ins", false, store, sessions, sessionConfigErr)
}

func registerClientPersonalCheckInRoute(mux *http.ServeMux, route string, strict bool, store clientPersonalStore, sessions *clientSessionManager, sessionConfigErr error) {
	mux.HandleFunc(route, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		identity, ok := requiredClientSessionIdentity(w, r, sessions, sessionConfigErr)
		if !ok {
			return
		}
		if store == nil {
			writeClientPersonalUnavailable(w, r)
			return
		}
		if strict && r.Header.Get("X-Client-Personal-Identity") != identity {
			writeDemandError(w, r, 403, "PERSONAL_SESSION_CHANGED", "Аккаунт изменился. Обновите кабинет.", false, nil)
			return
		}
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2048))
		decoder.DisallowUnknownFields()
		var v clientpersonal.CheckInInput
		if err := decoder.Decode(&v); err != nil {
			writeDemandError(w, r, 400, "CHECK_IN_INVALID", "Проверьте ответ.", false, nil)
			return
		}
		var extra any
		if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
			writeDemandError(w, r, 400, "CHECK_IN_INVALID", "Ожидался один ответ.", false, nil)
			return
		}
		if err := clientpersonal.ValidateCheckIn(v); err != nil {
			writeDemandError(w, r, 400, "CHECK_IN_INVALID", "Проверьте оценку.", false, nil)
			return
		}
		record, err := store.CreateClientCheckIn(r.Context(), identity, v)
		switch {
		case errors.Is(err, clientpersonal.ErrIdentityNotFound):
			writeDemandError(w, r, 403, "PERSONAL_SESSION_CHANGED", "Аккаунт недоступен.", false, nil)
			return
		case errors.Is(err, clientpersonal.ErrCheckInNotEligible):
			writeDemandError(w, r, 404, "CHECK_IN_NOT_AVAILABLE", "Завершённая консультация не найдена.", false, nil)
			return
		case errors.Is(err, clientpersonal.ErrCheckInConflict):
			writeDemandError(w, r, 409, "CHECK_IN_ALREADY_RECORDED", "Ответ уже сохранён.", false, nil)
			return
		case err != nil:
			writeClientPersonalUnavailable(w, r)
			return
		}
		status := http.StatusCreated
		if record.Idempotent {
			status = http.StatusOK
		}
		writeJSON(w, status, record)
	})
}

func writeClientPersonalUnavailable(w http.ResponseWriter, r *http.Request) {
	writeDemandError(w, r, http.StatusServiceUnavailable, "PERSONAL_STORE_UNAVAILABLE", "Личный кабинет временно недоступен. Повторите попытку.", true, nil)
}

// Only a signed owner and its expected current view can read this page.
func registerClientConsultationPurchases(mux *http.ServeMux, store clientPersonalStore, sessions *clientSessionManager, sessionConfigErr error) {
	mux.HandleFunc("GET /v1/client/personal/consultation-purchases", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		identity, ok := requiredClientSessionIdentity(w, r, sessions, sessionConfigErr)
		if !ok {
			return
		}
		if r.Header.Get("X-Consultation-Purchase-Identity") != identity {
			writeDemandError(w, r, 403, "CONSULTATION_PURCHASE_SESSION_CHANGED", "Аккаунт изменился. Обновите кабинет.", false, nil)
			return
		}
		owner, ok := store.(interface {
			ReadClientConsultationPurchases(context.Context, string, string, int) (clientpersonal.ConsultationPurchasePage, error)
		})
		if !ok {
			writeClientPersonalUnavailable(w, r)
			return
		}
		q, queryErr := url.ParseQuery(r.URL.RawQuery)
		if queryErr != nil {
			writeDemandError(w, r, 400, "PERSONAL_CURSOR_INVALID", "Страница заказов недействительна.", false, nil)
			return
		}
		if q.Has("identity_id") {
			writeDemandError(w, r, 400, "PERSONAL_IDENTITY_NOT_ACCEPTED", "Идентификатор клиента задаётся сессией.", false, nil)
			return
		}
		if q.Has("booking_id") {
			serveExactConsultationPurchaseRead(w, r, store, identity)
			return
		}
		limit := 20
		var err error
		if raw := q.Get("limit"); raw != "" {
			limit, err = strconv.Atoi(raw)
		}
		after := q.Get("after")
		if err != nil || limit < 1 || limit > clientpersonal.MaxHistoryLimit || !clientpersonal.ValidPurchaseCursor(after) {
			writeDemandError(w, r, 400, "PERSONAL_CURSOR_INVALID", "Страница заказов недействительна.", false, nil)
			return
		}
		page, err := owner.ReadClientConsultationPurchases(r.Context(), identity, after, limit)
		if errors.Is(err, clientpersonal.ErrPurchaseCursorNotOwned) {
			writeDemandError(w, r, 404, "CONSULTATION_PURCHASE_CURSOR_NOT_FOUND", "Страница заказов недоступна.", false, nil)
			return
		}
		if err != nil {
			writeClientPersonalUnavailable(w, r)
			return
		}
		writeJSON(w, 200, page)
	})
}
