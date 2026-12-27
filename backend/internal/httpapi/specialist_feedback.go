package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/specialist"
)

// A verified client rating is tied to an actually completed live booking.
// No caller can attest completion, pick a specialist or mark it approved.
func registerSpecialistFeedback(mux *http.ServeMux, store specialist.Store,
	sessions *clientSessionManager, sessionConfigErr error) {
	registerBookingServiceReports(mux, store, sessions, sessionConfigErr)
	feedback, _ := store.(specialist.FeedbackStore)
	reader, _ := store.(interface {
		ReadVerifiedFeedback(context.Context, string, string) (specialist.FeedbackView, error)
	})
	identityFence := func(w http.ResponseWriter, r *http.Request, identity string) bool {
		if expected := r.Header.Get("X-Feedback-Identity"); expected != "" && expected != identity {
			writeSpecialistError(w, r, 403, "SPECIALIST_FEEDBACK_DENIED", "Учётная запись изменилась.")
			return false
		}
		return true
	}
	mux.HandleFunc("GET /v1/client/bookings/{id}/specialist-feedback", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		actor, ok := trustedClientIdentity(w, r, sessions, sessionConfigErr, "")
		if !ok || !identityFence(w, r, actor) {
			return
		}
		if r.URL.RawQuery != "" {
			writeSpecialistError(w, r, 400, "SPECIALIST_FEEDBACK_INVALID", "Запись определяется сессией и адресом.")
			return
		}
		if reader == nil {
			writeSpecialistError(w, r, 503, "SPECIALIST_FEEDBACK_UNAVAILABLE", "История оценки недоступна.")
			return
		}
		view, err := reader.ReadVerifiedFeedback(r.Context(), actor, r.PathValue("id"))
		switch {
		case errors.Is(err, specialist.ErrFeedbackInvalid):
			writeSpecialistError(w, r, 400, "SPECIALIST_FEEDBACK_INVALID", "Проверьте запись.")
		case errors.Is(err, specialist.ErrFeedbackNotFound):
			writeSpecialistError(w, r, 404, "SPECIALIST_FEEDBACK_NOT_FOUND", "Запись недоступна.")
		case err != nil:
			writeSpecialistError(w, r, 503, "SPECIALIST_FEEDBACK_UNAVAILABLE", "История оценки недоступна.")
		default:
			writeJSON(w, 200, view)
		}
	})
	mux.HandleFunc("POST /v1/specialist-feedback", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		clientID, ok := trustedClientIdentity(w, r, sessions, sessionConfigErr, "")
		if !ok || !identityFence(w, r, clientID) {
			return
		}
		if feedback == nil {
			writeSpecialistError(w, r, http.StatusServiceUnavailable, "SPECIALIST_FEEDBACK_UNAVAILABLE", "Оценки консультаций сейчас недоступны.")
			return
		}
		var body struct {
			BookingID string `json:"booking_id"`
			Rating    int    `json:"rating"`
		}
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2048))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&body); err != nil {
			writeSpecialistError(w, r, http.StatusBadRequest, "SPECIALIST_FEEDBACK_INVALID", "Укажите завершённую запись и оценку от 1 до 5.")
			return
		}
		var extra any
		if err := decoder.Decode(&extra); err != io.EOF {
			writeSpecialistError(w, r, http.StatusBadRequest, "SPECIALIST_FEEDBACK_INVALID", "Ожидается только один объект оценки.")
			return
		}
		result, err := feedback.SubmitVerifiedFeedback(clientID, body.BookingID, body.Rating)
		switch {
		case errors.Is(err, specialist.ErrFeedbackInvalid):
			writeSpecialistError(w, r, http.StatusBadRequest, "SPECIALIST_FEEDBACK_INVALID", "Проверьте идентификатор записи и оценку.")
		case errors.Is(err, specialist.ErrFeedbackNotEligible):
			writeSpecialistError(w, r, http.StatusConflict, "SPECIALIST_FEEDBACK_NOT_ELIGIBLE", "Оценить можно только собственную завершённую консультацию.")
		case errors.Is(err, specialist.ErrFeedbackDuplicate):
			writeSpecialistError(w, r, http.StatusConflict, "SPECIALIST_FEEDBACK_ALREADY_SUBMITTED", "Оценка этой консультации уже зарегистрирована.")
		case err != nil:
			writeSpecialistError(w, r, http.StatusServiceUnavailable, "SPECIALIST_FEEDBACK_UNAVAILABLE", "Не удалось сохранить оценку.")
		default:
			writeJSON(w, http.StatusCreated, result)
		}
	})
}

func registerBookingServiceReports(mux *http.ServeMux, store specialist.Store, sessions *clientSessionManager, sessionConfigErr error) {
	reports, _ := store.(interface {
		SubmitBookingServiceReport(context.Context, string, string, string, string) (string, error)
		ReadBookingServiceReports(context.Context, string, string, string) (specialist.BookingServiceReportView, error)
	})
	read := func(role string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "private, no-store")
			actor, ok := trustedClientIdentity(w, r, sessions, sessionConfigErr, "")
			if !ok {
				return
			}
			if expected := r.Header.Get("X-Booking-Report-Identity"); (expected != "" && expected != actor) || r.URL.RawQuery != "" {
				writeSpecialistError(w, r, http.StatusForbidden, "BOOKING_REPORT_DENIED", "Запись недоступна.")
				return
			}
			if reports == nil {
				writeSpecialistError(w, r, http.StatusServiceUnavailable, "BOOKING_REPORT_UNAVAILABLE", "История обращений недоступна.")
				return
			}
			view, err := reports.ReadBookingServiceReports(r.Context(), actor, r.PathValue("id"), role)
			if bookingReportFailure(w, r, err) {
				return
			}
			writeJSON(w, http.StatusOK, view)
		}
	}
	submit := func(role string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "private, no-store")
			actor, ok := trustedClientIdentity(w, r, sessions, sessionConfigErr, "")
			if !ok {
				return
			}
			if expected := r.Header.Get("X-Booking-Report-Identity"); (expected != "" && expected != actor) || r.URL.RawQuery != "" {
				writeSpecialistError(w, r, http.StatusForbidden, "BOOKING_REPORT_DENIED", "Запись недоступна.")
				return
			}
			if reports == nil {
				writeSpecialistError(w, r, http.StatusServiceUnavailable, "BOOKING_REPORT_UNAVAILABLE", "Приём обращений недоступен.")
				return
			}
			var body struct {
				BookingID string `json:"booking_id"`
				Kind      string `json:"kind"`
			}
			decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2048))
			decoder.DisallowUnknownFields()
			var extra any
			if decoder.Decode(&body) != nil || decoder.Decode(&extra) != io.EOF {
				writeSpecialistError(w, r, http.StatusBadRequest, "BOOKING_REPORT_INVALID", "Проверьте данные обращения.")
				return
			}
			id, err := reports.SubmitBookingServiceReport(r.Context(), actor, body.BookingID, body.Kind, role)
			if bookingReportFailure(w, r, err) {
				return
			}
			// Do not return a stale RECEIVED after an immutable administrative decision.
			view, err := reports.ReadBookingServiceReports(r.Context(), actor, body.BookingID, role)
			if bookingReportFailure(w, r, err) {
				return
			}
			for _, receipt := range view.Reports {
				if receipt.ID == id {
					writeJSON(w, http.StatusOK, receipt)
					return
				}
			}
			writeSpecialistError(w, r, http.StatusServiceUnavailable, "BOOKING_REPORT_UNAVAILABLE", "Не удалось подтвердить обращение.")
		}
	}
	mux.HandleFunc("GET /v1/client/bookings/{id}/service-reports", read("CLIENT"))
	mux.HandleFunc("POST /v1/booking-service-reports", submit("CLIENT"))
	mux.HandleFunc("GET /v1/specialist/bookings/{id}/technical-reports", read("SPECIALIST"))
	mux.HandleFunc("POST /v1/specialist/booking-technical-reports", submit("SPECIALIST"))
}

func bookingReportFailure(w http.ResponseWriter, r *http.Request, err error) bool {
	switch {
	case errors.Is(err, specialist.ErrFeedbackInvalid):
		writeSpecialistError(w, r, http.StatusBadRequest, "BOOKING_REPORT_INVALID", "Проверьте данные обращения.")
	case errors.Is(err, specialist.ErrFeedbackNotEligible):
		writeSpecialistError(w, r, http.StatusForbidden, "BOOKING_REPORT_DENIED", "Запись недоступна для обращения.")
	case err != nil:
		writeSpecialistError(w, r, http.StatusServiceUnavailable, "BOOKING_REPORT_UNAVAILABLE", "Не удалось подтвердить обращение.")
	default:
		return false
	}
	return true
}
