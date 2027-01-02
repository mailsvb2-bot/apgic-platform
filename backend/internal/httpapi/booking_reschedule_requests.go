package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/calendar"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/persistentid"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/specialist"
)

type participantRescheduler interface {
	ProposeBookingReschedule(context.Context, string, string, string, time.Time) (specialist.RescheduleRequest, error)
	ReadBookingRescheduleRequests(context.Context, string, string) (specialist.RescheduleSnapshot, error)
	DecideBookingReschedule(context.Context, string, string, string, string) (specialist.RescheduleRequest, error)
}

func registerBookingRescheduleRequests(mux *http.ServeMux, store specialist.Store, sessions *clientSessionManager, sessionErr error) {
	auth := func(w http.ResponseWriter, r *http.Request) (participantRescheduler, string, bool) {
		w.Header().Set("Cache-Control", "private, no-store")
		actor, ok := requiredClientSessionIdentity(w, r, sessions, sessionErr)
		if !ok {
			return nil, "", false
		}
		owner, ok := store.(participantRescheduler)
		if !ok {
			writeSpecialistError(w, r, 503, "RESCHEDULE_UNAVAILABLE", "Перенос записи недоступен.")
			return nil, "", false
		}
		return owner, actor, true
	}
	decode := func(w http.ResponseWriter, r *http.Request, body any) bool {
		d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
		d.DisallowUnknownFields()
		if d.Decode(body) != nil || d.Decode(new(any)) != io.EOF {
			writeSpecialistError(w, r, 400, "RESCHEDULE_INVALID", "Проверьте параметры переноса.")
			return false
		}
		return true
	}
	fail := func(w http.ResponseWriter, r *http.Request, err error) {
		switch {
		case errors.Is(err, specialist.ErrOfferNotAuthorized):
			writeSpecialistError(w, r, 404, "RESCHEDULE_NOT_FOUND", "Запись или предложение недоступны.")
		case errors.Is(err, specialist.ErrSlotInvalid):
			writeSpecialistError(w, r, 400, "RESCHEDULE_INVALID", "Укажите корректные дату и время.")
		case errors.Is(err, specialist.ErrSlotConflict):
			writeSpecialistError(w, r, 409, "RESCHEDULE_CONFLICT", "Время недоступно или запись уже изменилась.")
		default:
			writeSpecialistFailure(w, r, err)
		}
	}
	mux.HandleFunc("GET /v1/bookings/{id}/calendar.ics", func(w http.ResponseWriter, r *http.Request) {
		owner, actor, ok := auth(w, r)
		if !ok {
			return
		}
		// A selected authenticated browser snapshot may fence the account
		// that is allowed to read it. Existing signed direct reads remain
		// supported; the header itself never authenticates a participant.
		if expected := r.Header.Get("X-Client-Personal-Identity"); expected != "" && expected != actor {
			writeDemandError(w, r, 403, "PERSONAL_SESSION_CHANGED", "Аккаунт изменился. Обновите кабинет.", false, nil)
			return
		}
		exporter, ok := owner.(interface {
			ReadBookingCalendarExport(context.Context, string, string) (calendar.BookingExport, error)
		})
		if !ok {
			writeSpecialistError(w, r, 503, "CALENDAR_UNAVAILABLE", "Экспорт календаря недоступен.")
			return
		}
		snapshot, err := exporter.ReadBookingCalendarExport(r.Context(), actor, r.PathValue("id"))
		if err != nil {
			fail(w, r, err)
			return
		}
		payload, err := calendar.RenderBookingICS(snapshot, time.Now().UTC())
		if err != nil {
			writeSpecialistError(w, r, 409, "CALENDAR_NOT_EXPORTABLE", "Экспорт доступен для действующей подтверждённой записи.")
			return
		}
		w.Header().Set("Content-Type", "text/calendar; charset=utf-8")
		w.Header().Set("Content-Disposition", "attachment; filename=apgic-appointment.ics")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, payload)
	})
	mux.HandleFunc("GET /v1/bookings/{id}/reschedule-requests", func(w http.ResponseWriter, r *http.Request) {
		owner, actor, ok := auth(w, r)
		if !ok {
			return
		}
		query, parseErr := url.ParseQuery(r.URL.RawQuery)
		receipts, specified := query["receipt_id"]
		if parseErr != nil || (specified && (len(receipts) != 1 || receipts[0] == "")) {
			fail(w, r, specialist.ErrSlotInvalid)
			return
		}
		var rows specialist.RescheduleSnapshot
		var err error
		if specified {
			pinned, supported := owner.(interface {
				ReadBookingRescheduleRequestsWithReceipt(context.Context, string, string, string) (specialist.RescheduleSnapshot, error)
			})
			if !supported {
				writeSpecialistError(w, r, 503, "RESCHEDULE_UNAVAILABLE", "Перенос записи недоступен.")
				return
			}
			rows, err = pinned.ReadBookingRescheduleRequestsWithReceipt(r.Context(), actor, r.PathValue("id"), receipts[0])
		} else {
			rows, err = owner.ReadBookingRescheduleRequests(r.Context(), actor, r.PathValue("id"))
		}
		if err != nil {
			fail(w, r, err)
			return
		}
		writeJSON(w, 200, rows)
	})
	mux.HandleFunc("GET /v1/bookings/{id}/reschedule-requests/key", func(w http.ResponseWriter, r *http.Request) {
		owner, actor, ok := auth(w, r)
		if !ok {
			return
		}
		if _, err := owner.ReadBookingRescheduleRequests(r.Context(), actor, r.PathValue("id")); err != nil {
			fail(w, r, err)
			return
		}
		id, err := persistentid.New()
		if err != nil {
			fail(w, r, err)
			return
		}
		writeJSON(w, 200, map[string]string{"request_key": id})
	})
	mux.HandleFunc("POST /v1/bookings/{id}/reschedule-requests", func(w http.ResponseWriter, r *http.Request) {
		owner, actor, ok := auth(w, r)
		if !ok {
			return
		}
		var body struct {
			ProposedStart         time.Time  `json:"proposed_start"`
			ExpectedOriginalStart *time.Time `json:"expected_original_start"`
			ExpectedOriginalEnd   *time.Time `json:"expected_original_end"`
		}
		if !decode(w, r, &body) {
			return
		}
		var out specialist.RescheduleRequest
		var err error
		if (body.ExpectedOriginalStart == nil) != (body.ExpectedOriginalEnd == nil) {
			fail(w, r, specialist.ErrSlotInvalid)
			return
		}
		if body.ExpectedOriginalStart != nil {
			conditional, supported := owner.(interface {
				ProposeBookingRescheduleExpected(context.Context, string, string, string, time.Time, time.Time, time.Time) (specialist.RescheduleRequest, error)
			})
			if !supported {
				writeSpecialistError(w, r, 503, "RESCHEDULE_UNAVAILABLE", "Перенос записи недоступен.")
				return
			}
			out, err = conditional.ProposeBookingRescheduleExpected(r.Context(), actor, r.PathValue("id"), r.Header.Get("Idempotency-Key"), body.ProposedStart, *body.ExpectedOriginalStart, *body.ExpectedOriginalEnd)
		} else {
			out, err = owner.ProposeBookingReschedule(r.Context(), actor, r.PathValue("id"), r.Header.Get("Idempotency-Key"), body.ProposedStart)
		}
		if err != nil {
			fail(w, r, err)
			return
		}
		writeJSON(w, 201, out)
	})
	mux.HandleFunc("POST /v1/bookings/{id}/reschedule-requests/{request}/decision", func(w http.ResponseWriter, r *http.Request) {
		owner, actor, ok := auth(w, r)
		if !ok {
			return
		}
		var body struct {
			Decision string `json:"decision"`
		}
		if !decode(w, r, &body) {
			return
		}
		out, err := owner.DecideBookingReschedule(r.Context(), actor, r.PathValue("id"), r.PathValue("request"), body.Decision)
		if err != nil {
			fail(w, r, err)
			return
		}
		writeJSON(w, 200, out)
	})
}
