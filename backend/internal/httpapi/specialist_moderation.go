package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/audit"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/authz"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/finance"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/persistentid"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/specialist"
)

type specialistModerationStore interface {
	audit.Appender
	ActiveSpecialistModerator(context.Context, string) (bool, error)
	ModerationQueue(context.Context, string) ([]specialist.Profile, error)
	ModerateSpecialist(context.Context, string, string, string, bool, string, [32]byte, time.Time) error
}

func registerSpecialistModeration(mux *http.ServeMux, store specialist.Store, sessions *clientSessionManager, sessionErr error, now func() time.Time, key [32]byte) {
	mux.HandleFunc("POST /v1/admin/finance-contribution/{id}/close", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		actor, ok := trustedClientIdentity(w, r, sessions, sessionErr, "")
		if !ok {
			return
		}
		owner, supported := store.(interface {
			AdminCloseFinanceContribution(context.Context, string, string, string, string, string, [32]byte, time.Time) error
		})
		if !supported || key == ([32]byte{}) {
			writeSpecialistError(w, r, http.StatusServiceUnavailable, "ADMIN_UNAVAILABLE", "Финансовое закрытие недоступно.")
			return
		}
		if r.Header.Get("X-APGIC-Moderation") != "decision-v1" || r.Header.Get("Content-Type") != "application/json" {
			writeSpecialistError(w, r, http.StatusUnsupportedMediaType, "ADMIN_REQUEST_INVALID", "Неверный формат.")
			return
		}
		var body struct {
			Document string `json:"document_ref"`
			Reason   string `json:"reason"`
			Code     string `json:"code"`
		}
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
		decoder.DisallowUnknownFields()
		if decoder.Decode(&body) != nil || decoder.Decode(new(any)) != io.EOF || len(body.Code) != 6 {
			writeSpecialistError(w, r, http.StatusBadRequest, "ADMIN_REQUEST_INVALID", "Укажите комплект документов, основание и код.")
			return
		}
		if err := owner.AdminCloseFinanceContribution(r.Context(), actor, r.PathValue("id"), body.Document, body.Reason, body.Code, key, now().UTC()); err != nil {
			writeBookableSupplyFailure(w, r, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /v1/admin/finance-provider-cost-permissions", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		actor, ok := trustedClientIdentity(w, r, sessions, sessionErr, "")
		if !ok {
			return
		}
		owner, supported := store.(interface {
			AdminSetProviderCostPermission(context.Context, string, string, string, string, string, string, bool, [32]byte, time.Time) error
		})
		if !supported || key == ([32]byte{}) {
			writeSpecialistError(w, r, http.StatusServiceUnavailable, "ADMIN_UNAVAILABLE", "Управление расходными полномочиями недоступно.")
			return
		}
		if r.Header.Get("X-APGIC-Moderation") != "decision-v1" || r.Header.Get("Content-Type") != "application/json" {
			writeSpecialistError(w, r, http.StatusUnsupportedMediaType, "ADMIN_REQUEST_INVALID", "Неверный формат.")
			return
		}
		var body struct {
			Provider   string `json:"provider_id"`
			Settlement string `json:"settlement_id"`
			Category   string `json:"category"`
			Reason     string `json:"reason"`
			Code       string `json:"code"`
			Revoke     *bool  `json:"revoke"`
		}
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
		decoder.DisallowUnknownFields()
		if decoder.Decode(&body) != nil || decoder.Decode(new(any)) != io.EOF || len(body.Code) != 6 || body.Revoke == nil {
			writeSpecialistError(w, r, http.StatusBadRequest, "ADMIN_REQUEST_INVALID", "Укажите поставщика, расчёт, категорию, решение, основание и код.")
			return
		}
		if err := owner.AdminSetProviderCostPermission(r.Context(), actor, body.Provider, body.Settlement, body.Category, body.Reason, body.Code, *body.Revoke, key, now().UTC()); err != nil {
			writeBookableSupplyFailure(w, r, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /v1/admin/academy-market-competencies/{id}/decision", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		actor, ok := trustedClientIdentity(w, r, sessions, sessionErr, "")
		if !ok {
			return
		}
		owner, supported := store.(interface {
			AdminSetAcademyMarketCompetency(context.Context, string, string, string, string, string, bool, [32]byte, time.Time) error
		})
		if !supported || key == ([32]byte{}) {
			writeSpecialistError(w, r, http.StatusServiceUnavailable, "ADMIN_UNAVAILABLE", "Управление компетенциями недоступно.")
			return
		}
		if r.Header.Get("X-APGIC-Moderation") != "decision-v1" || r.Header.Get("Content-Type") != "application/json" {
			writeSpecialistError(w, r, http.StatusUnsupportedMediaType, "ADMIN_REQUEST_INVALID", "Неверный формат.")
			return
		}
		var body struct {
			Topic  string `json:"topic"`
			Reason string `json:"reason"`
			Code   string `json:"code"`
			Revoke *bool  `json:"revoke"`
		}
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
		decoder.DisallowUnknownFields()
		if decoder.Decode(&body) != nil || decoder.Decode(new(any)) != io.EOF || len(body.Code) != 6 || body.Revoke == nil {
			writeSpecialistError(w, r, http.StatusBadRequest, "ADMIN_REQUEST_INVALID", "Укажите направление, решение, основание и код.")
			return
		}
		if err := owner.AdminSetAcademyMarketCompetency(r.Context(), actor, r.PathValue("id"), body.Topic, body.Reason, body.Code, *body.Revoke, key, now().UTC()); err != nil {
			writeBookableSupplyFailure(w, r, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /v1/admin/booking-service-reports/{id}/decision", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		actor, ok := trustedClientIdentity(w, r, sessions, sessionErr, "")
		if !ok {
			return
		}
		owner, supported := store.(interface {
			ReviewBookingServiceReport(context.Context, string, string, string, string, string, [32]byte, time.Time) error
		})
		if !supported || key == ([32]byte{}) {
			writeSpecialistError(w, r, http.StatusServiceUnavailable, "ADMIN_UNAVAILABLE", "Рассмотрение недоступно.")
			return
		}
		if r.Header.Get("X-APGIC-Moderation") != "decision-v1" || r.Header.Get("Content-Type") != "application/json" {
			writeSpecialistError(w, r, http.StatusUnsupportedMediaType, "ADMIN_REQUEST_INVALID", "Неверный формат.")
			return
		}
		var body struct {
			Outcome string `json:"outcome"`
			Reason  string `json:"reason"`
			Code    string `json:"code"`
		}
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
		decoder.DisallowUnknownFields()
		if decoder.Decode(&body) != nil || decoder.Decode(new(any)) != io.EOF || len(body.Code) != 6 {
			writeSpecialistError(w, r, http.StatusBadRequest, "ADMIN_REQUEST_INVALID", "Укажите решение, основание и код.")
			return
		}
		if err := owner.ReviewBookingServiceReport(r.Context(), actor, r.PathValue("id"), body.Outcome, body.Reason, body.Code, key, now().UTC()); err != nil {
			writeBookableSupplyFailure(w, r, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /v1/admin/bookings/{id}/no-show-review", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		actor, ok := trustedClientIdentity(w, r, sessions, sessionErr, "")
		if !ok {
			return
		}
		owner, supported := store.(interface {
			ReviewBookingNoShow(context.Context, string, string, string, string, string, string, string, string, int64, [32]byte, time.Time) error
		})
		if !supported || key == ([32]byte{}) {
			writeSpecialistError(w, r, http.StatusServiceUnavailable, "ADMIN_UNAVAILABLE", "Рассмотрение недоступно.")
			return
		}
		if r.Header.Get("X-APGIC-Moderation") != "decision-v1" || r.Header.Get("Content-Type") != "application/json" {
			writeSpecialistError(w, r, http.StatusUnsupportedMediaType, "ADMIN_REQUEST_INVALID", "Неверный формат.")
			return
		}
		var body struct {
			Responsibility   string `json:"responsibility"`
			ExpectedState    string `json:"expected_state"`
			SourceHash       string `json:"source_hash"`
			DocumentRef      string `json:"document_ref"`
			Reason           string `json:"reason"`
			Code             string `json:"code"`
			ExpectedRevision *int64 `json:"expected_revision"`
		}
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
		decoder.DisallowUnknownFields()
		if decoder.Decode(&body) != nil || decoder.Decode(new(any)) != io.EOF || len(body.Code) != 6 || body.ExpectedRevision == nil || *body.ExpectedRevision < 0 ||
			(body.ExpectedState != "CONFIRMED" && body.ExpectedState != "NO_SHOW") || len(body.SourceHash) != 64 {
			writeSpecialistError(w, r, http.StatusBadRequest, "ADMIN_REQUEST_INVALID", "Укажите решение, основание и код.")
			return
		}
		if err := owner.ReviewBookingNoShow(r.Context(), actor, r.PathValue("id"), body.Responsibility, body.DocumentRef, body.Reason, body.Code, body.ExpectedState, body.SourceHash, *body.ExpectedRevision, key, now().UTC()); err != nil {
			writeBookableSupplyFailure(w, r, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /v1/admin/bookings/{id}/no-show-refund", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		actor, ok := trustedClientIdentity(w, r, sessions, sessionErr, "")
		if !ok {
			return
		}
		owner, supported := store.(interface {
			ApproveBookingNoShowRefund(context.Context, string, string, string, string, int64, [32]byte, time.Time) error
		})
		if !supported || key == ([32]byte{}) {
			writeSpecialistError(w, r, http.StatusServiceUnavailable, "ADMIN_UNAVAILABLE", "Рассмотрение недоступно.")
			return
		}
		if r.Header.Get("X-APGIC-Moderation") != "decision-v1" || r.Header.Get("Content-Type") != "application/json" {
			writeSpecialistError(w, r, http.StatusUnsupportedMediaType, "ADMIN_REQUEST_INVALID", "Неверный формат.")
			return
		}
		var body struct {
			Reason           string `json:"reason"`
			Code             string `json:"code"`
			ExpectedRevision *int64 `json:"expected_revision"`
		}
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
		decoder.DisallowUnknownFields()
		if decoder.Decode(&body) != nil || decoder.Decode(new(any)) != io.EOF || len(body.Code) != 6 || body.ExpectedRevision == nil || *body.ExpectedRevision < 0 {
			writeSpecialistError(w, r, http.StatusBadRequest, "ADMIN_REQUEST_INVALID", "Укажите решение, основание и код.")
			return
		}
		if err := owner.ApproveBookingNoShowRefund(r.Context(), actor, r.PathValue("id"), body.Reason, body.Code, *body.ExpectedRevision, key, now().UTC()); err != nil {
			writeBookableSupplyFailure(w, r, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /v1/admin/bookings/{id}/service-coverage", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		actor, ok := trustedClientIdentity(w, r, sessions, sessionErr, "")
		if !ok {
			return
		}
		owner, supported := store.(interface {
			ReviewBookingServiceCoverage(context.Context, string, string, string, string, string, [32]byte, time.Time) error
		})
		if !supported || key == ([32]byte{}) {
			writeSpecialistError(w, r, http.StatusServiceUnavailable, "ADMIN_UNAVAILABLE", "Рассмотрение недоступно.")
			return
		}
		if r.Header.Get("X-APGIC-Moderation") != "decision-v1" || r.Header.Get("Content-Type") != "application/json" {
			writeSpecialistError(w, r, http.StatusUnsupportedMediaType, "ADMIN_REQUEST_INVALID", "Неверный формат.")
			return
		}
		var body struct {
			DocumentRef string `json:"document_ref"`
			Reason      string `json:"reason"`
			Code        string `json:"code"`
		}
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
		decoder.DisallowUnknownFields()
		if decoder.Decode(&body) != nil || decoder.Decode(new(any)) != io.EOF || len(body.Code) != 6 {
			writeSpecialistError(w, r, http.StatusBadRequest, "ADMIN_REQUEST_INVALID", "Укажите решение, основание и код.")
			return
		}
		if err := owner.ReviewBookingServiceCoverage(r.Context(), actor, r.PathValue("id"), body.DocumentRef, body.Reason, body.Code, key, now().UTC()); err != nil {
			writeBookableSupplyFailure(w, r, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /v1/admin/bookings/{id}/reschedule", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		actor, ok := trustedClientIdentity(w, r, sessions, sessionErr, "")
		if !ok {
			return
		}
		owner, supported := store.(interface {
			AdminRescheduleBooking(context.Context, string, string, string, string, string, string, string, [32]byte, time.Time) error
		})
		if !supported || key == ([32]byte{}) {
			writeSpecialistError(w, r, http.StatusServiceUnavailable, "ADMIN_UNAVAILABLE", "Перенос консультации недоступен.")
			return
		}
		if r.Header.Get("X-APGIC-Moderation") != "decision-v1" || r.Header.Get("Content-Type") != "application/json" {
			writeSpecialistError(w, r, http.StatusUnsupportedMediaType, "ADMIN_REQUEST_INVALID", "Неверный формат.")
			return
		}
		var body struct {
			Source string `json:"source_slot_id"`
			Target string `json:"target_slot_id"`
			Code   string `json:"code"`
			Reason string `json:"reason"`
		}
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
		decoder.DisallowUnknownFields()
		if decoder.Decode(&body) != nil || decoder.Decode(new(any)) != io.EOF || len(body.Code) != 6 || body.Source == "" || body.Target == "" {
			writeSpecialistError(w, r, http.StatusBadRequest, "ADMIN_REQUEST_INVALID", "Укажите новый слот, причину и код.")
			return
		}
		if err := owner.AdminRescheduleBooking(r.Context(), actor, r.PathValue("id"), body.Source, body.Target, body.Code, body.Reason, r.Header.Get("Idempotency-Key"), key, now().UTC()); err != nil {
			writeBookableSupplyFailure(w, r, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /v1/admin/bookings/{id}/cancel", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		actor, ok := trustedClientIdentity(w, r, sessions, sessionErr, "")
		if !ok {
			return
		}
		owner, supported := store.(interface {
			AdminCancelFutureBooking(context.Context, string, string, string, string, [32]byte, time.Time) error
		})
		if !supported || key == ([32]byte{}) {
			writeSpecialistError(w, r, http.StatusServiceUnavailable, "ADMIN_UNAVAILABLE", "Отмена консультации недоступна.")
			return
		}
		if r.Header.Get("X-APGIC-Moderation") != "decision-v1" || r.Header.Get("Content-Type") != "application/json" {
			writeSpecialistError(w, r, http.StatusUnsupportedMediaType, "ADMIN_REQUEST_INVALID", "Неверный формат.")
			return
		}
		var body struct {
			Code   string `json:"code"`
			Reason string `json:"reason"`
		}
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
		decoder.DisallowUnknownFields()
		if decoder.Decode(&body) != nil || decoder.Decode(new(any)) != io.EOF || len(body.Code) != 6 {
			writeSpecialistError(w, r, http.StatusBadRequest, "ADMIN_REQUEST_INVALID", "Укажите причину и код.")
			return
		}
		if err := owner.AdminCancelFutureBooking(r.Context(), actor, r.PathValue("id"), body.Code, body.Reason, key, now().UTC()); err != nil {
			writeBookableSupplyFailure(w, r, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /v1/admin/organizations/{org}/members/{id}/restriction", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		actor, ok := trustedClientIdentity(w, r, sessions, sessionErr, "")
		if !ok {
			return
		}
		owner, supported := store.(interface {
			AdminSetOrganizationMemberSuspended(context.Context, string, string, string, string, string, bool, [32]byte, time.Time) error
		})
		if !supported || key == ([32]byte{}) {
			writeSpecialistError(w, r, http.StatusServiceUnavailable, "ADMIN_UNAVAILABLE", "Управление доступом недоступно.")
			return
		}
		if r.Header.Get("X-APGIC-Moderation") != "decision-v1" || r.Header.Get("Content-Type") != "application/json" {
			writeSpecialistError(w, r, http.StatusUnsupportedMediaType, "ADMIN_REQUEST_INVALID", "Неверный формат.")
			return
		}
		var body struct {
			Restricted *bool  `json:"restricted"`
			Code       string `json:"code"`
			Reason     string `json:"reason"`
		}
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
		decoder.DisallowUnknownFields()
		if decoder.Decode(&body) != nil || decoder.Decode(new(any)) != io.EOF || body.Restricted == nil || len(body.Code) != 6 {
			writeSpecialistError(w, r, http.StatusBadRequest, "ADMIN_REQUEST_INVALID", "Укажите действие, причину и код.")
			return
		}
		if err := owner.AdminSetOrganizationMemberSuspended(r.Context(), actor, r.PathValue("org"), r.PathValue("id"), body.Code, body.Reason, *body.Restricted, key, now().UTC()); err != nil {
			writeBookableSupplyFailure(w, r, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /v1/admin/users/{id}/restriction", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		actor, ok := trustedClientIdentity(w, r, sessions, sessionErr, "")
		if !ok {
			return
		}
		owner, supported := store.(interface {
			AdminSetAccountRestriction(context.Context, string, string, string, string, bool, [32]byte, time.Time) error
		})
		if !supported || key == ([32]byte{}) {
			writeSpecialistError(w, r, http.StatusServiceUnavailable, "ADMIN_UNAVAILABLE", "Управление доступом недоступно.")
			return
		}
		if r.Header.Get("X-APGIC-Moderation") != "decision-v1" || r.Header.Get("Content-Type") != "application/json" {
			writeSpecialistError(w, r, http.StatusUnsupportedMediaType, "ADMIN_REQUEST_INVALID", "Неверный формат.")
			return
		}
		var body struct {
			Restricted *bool  `json:"restricted"`
			Code       string `json:"code"`
			Reason     string `json:"reason"`
		}
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
		decoder.DisallowUnknownFields()
		if decoder.Decode(&body) != nil || decoder.Decode(new(any)) != io.EOF || body.Restricted == nil || len(body.Code) != 6 {
			writeSpecialistError(w, r, http.StatusBadRequest, "ADMIN_REQUEST_INVALID", "Укажите действие, причину и код.")
			return
		}
		if err := owner.AdminSetAccountRestriction(r.Context(), actor, r.PathValue("id"), body.Code, body.Reason, *body.Restricted, key, now().UTC()); err != nil {
			writeBookableSupplyFailure(w, r, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /v1/admin/organizations/{org}/archive", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		actor, ok := trustedClientIdentity(w, r, sessions, sessionErr, "")
		if !ok {
			return
		}
		owner, supported := store.(interface {
			AdminArchiveOrganization(context.Context, string, string, string, string, [32]byte, time.Time) error
		})
		if !supported || key == ([32]byte{}) {
			writeSpecialistError(w, r, http.StatusServiceUnavailable, "ADMIN_UNAVAILABLE", "Управление организациями недоступно.")
			return
		}
		if r.Header.Get("X-APGIC-Moderation") != "decision-v1" || r.Header.Get("Content-Type") != "application/json" {
			writeSpecialistError(w, r, http.StatusUnsupportedMediaType, "ADMIN_REQUEST_INVALID", "Неверный формат.")
			return
		}
		var body struct {
			Code   string `json:"code"`
			Reason string `json:"reason"`
		}
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
		decoder.DisallowUnknownFields()
		if decoder.Decode(&body) != nil || decoder.Decode(new(any)) != io.EOF || len(body.Code) != 6 {
			writeSpecialistError(w, r, http.StatusBadRequest, "ADMIN_REQUEST_INVALID", "Укажите причину и код.")
			return
		}
		if err := owner.AdminArchiveOrganization(r.Context(), actor, r.PathValue("org"), body.Code, body.Reason, key, now().UTC()); err != nil {
			writeBookableSupplyFailure(w, r, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /v1/admin/organizations/{org}/directions/{id}/archive", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		actor, ok := trustedClientIdentity(w, r, sessions, sessionErr, "")
		if !ok {
			return
		}
		owner, supported := store.(interface {
			AdminArchiveOrganizationDirection(context.Context, string, string, string, string, string, [32]byte, time.Time) error
		})
		if !supported || key == ([32]byte{}) {
			writeSpecialistError(w, r, http.StatusServiceUnavailable, "ADMIN_UNAVAILABLE", "Управление организациями недоступно.")
			return
		}
		if r.Header.Get("X-APGIC-Moderation") != "decision-v1" || r.Header.Get("Content-Type") != "application/json" {
			writeSpecialistError(w, r, http.StatusUnsupportedMediaType, "ADMIN_REQUEST_INVALID", "Неверный формат.")
			return
		}
		var body struct {
			Code   string `json:"code"`
			Reason string `json:"reason"`
		}
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
		decoder.DisallowUnknownFields()
		if decoder.Decode(&body) != nil || decoder.Decode(new(any)) != io.EOF || len(body.Code) != 6 {
			writeSpecialistError(w, r, http.StatusBadRequest, "ADMIN_REQUEST_INVALID", "Укажите причину и код.")
			return
		}
		if err := owner.AdminArchiveOrganizationDirection(r.Context(), actor, r.PathValue("org"), r.PathValue("id"), body.Code, body.Reason, key, now().UTC()); err != nil {
			writeBookableSupplyFailure(w, r, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /v1/admin/slots/{id}/change", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		actor, ok := trustedClientIdentity(w, r, sessions, sessionErr, "")
		if !ok {
			return
		}
		owner, supported := store.(interface {
			AdminChangeUnusedSlot(context.Context, string, string, string, string, *time.Time, *time.Time, [32]byte, time.Time) error
		})
		if !supported || key == ([32]byte{}) {
			writeSpecialistError(w, r, http.StatusServiceUnavailable, "ADMIN_UNAVAILABLE", "Управление расписанием недоступно.")
			return
		}
		if r.Header.Get("X-APGIC-Moderation") != "decision-v1" || r.Header.Get("Content-Type") != "application/json" {
			writeSpecialistError(w, r, http.StatusUnsupportedMediaType, "ADMIN_REQUEST_INVALID", "Неверный формат.")
			return
		}
		var body struct {
			Action string     `json:"action"`
			Code   string     `json:"code"`
			Reason string     `json:"reason"`
			Start  *time.Time `json:"starts_at"`
			End    *time.Time `json:"ends_at"`
		}
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
		decoder.DisallowUnknownFields()
		if decoder.Decode(&body) != nil || decoder.Decode(new(any)) != io.EOF || len(body.Code) != 6 ||
			!((body.Action == "delete" && body.Start == nil && body.End == nil) || (body.Action == "move" && body.Start != nil && body.End != nil)) {
			writeSpecialistError(w, r, http.StatusBadRequest, "ADMIN_REQUEST_INVALID", "Укажите действие, причину и код.")
			return
		}
		if err := owner.AdminChangeUnusedSlot(r.Context(), actor, r.PathValue("id"), body.Code, body.Reason, body.Start, body.End, key, now().UTC()); err != nil {
			writeBookableSupplyFailure(w, r, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("GET /v1/admin/records/{kind}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		expected := ""
		if r.PathValue("kind") == "notifications" {
			expected = r.Header.Get("X-APGIC-Admin-Identity")
			values, err := url.ParseQuery(r.URL.RawQuery)
			if err != nil {
				writeSpecialistError(w, r, http.StatusBadRequest, "ADMIN_REQUEST_INVALID", "Неверный фильтр.")
				return
			}
			for name, item := range values {
				if (name != "after" && name != "field" && name != "value") || len(item) != 1 {
					writeSpecialistError(w, r, http.StatusBadRequest, "ADMIN_REQUEST_INVALID", "Неверный фильтр.")
					return
				}
			}
		}
		actor, ok := trustedClientIdentity(w, r, sessions, sessionErr, expected)
		if !ok {
			return
		}
		owner, supported := store.(interface {
			PlatformAdminRecords(context.Context, string, string, string) (json.RawMessage, error)
		})
		if !supported {
			writeSpecialistError(w, r, http.StatusServiceUnavailable, "ADMIN_UNAVAILABLE", "Реестр недоступен.")
			return
		}
		var records json.RawMessage
		var err error
		field, value := r.URL.Query().Get("field"), r.URL.Query().Get("value")
		if field != "" || value != "" {
			filtered, ok := store.(interface {
				PlatformAdminFilteredRecords(context.Context, string, string, string, string, string) (json.RawMessage, error)
			})
			if !ok {
				writeSpecialistError(w, r, http.StatusServiceUnavailable, "ADMIN_UNAVAILABLE", "Фильтрация недоступна.")
				return
			}
			records, err = filtered.PlatformAdminFilteredRecords(r.Context(), actor, r.PathValue("kind"), r.URL.Query().Get("after"), field, value)
		} else {
			records, err = owner.PlatformAdminRecords(r.Context(), actor, r.PathValue("kind"), r.URL.Query().Get("after"))
		}
		if errors.Is(err, specialist.ErrOfferNotAuthorized) {
			writeSpecialistError(w, r, http.StatusForbidden, "ADMIN_DENIED", "Доступ запрещён.")
			return
		}
		if err != nil {
			writeSpecialistError(w, r, http.StatusServiceUnavailable, "ADMIN_UNAVAILABLE", "Реестр недоступен.")
			return
		}
		if r.PathValue("kind") == "notifications" {
			current, ok := trustedClientIdentity(w, r, sessions, sessionErr, actor)
			if !ok || current != actor {
				return
			}
			w.Header().Set("X-APGIC-Admin-Identity", actor)
		}
		writeJSON(w, http.StatusOK, records)
	})
	mux.HandleFunc("GET /v1/admin/finance", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		actor, ok := trustedClientIdentity(w, r, sessions, sessionErr, "")
		if !ok {
			return
		}
		days := 30
		switch r.URL.Query().Get("days") {
		case "7":
			days = 7
		case "", "30":
		case "90":
			days = 90
		default:
			writeSpecialistError(w, r, http.StatusBadRequest, "ADMIN_REQUEST_INVALID", "Недопустимый период.")
			return
		}
		owner, supported := store.(interface {
			PlatformAdminFinance(context.Context, string, int, string) (json.RawMessage, error)
		})
		if !supported {
			writeSpecialistError(w, r, http.StatusServiceUnavailable, "ADMIN_UNAVAILABLE", "Финансовая сводка недоступна.")
			return
		}
		after := r.URL.Query().Get("no_show_after")
		if _, present := r.URL.Query()["no_show_after"]; present && (len(r.URL.Query()["no_show_after"]) != 1 || !academyUUID(after)) {
			writeSpecialistError(w, r, http.StatusBadRequest, "ADMIN_REQUEST_INVALID", "Недопустимая страница истории неявок.")
			return
		}
		result, err := owner.PlatformAdminFinance(r.Context(), actor, days, after)
		if errors.Is(err, finance.ErrNoShowHistoryCursor) {
			writeSpecialistError(w, r, http.StatusConflict, "NO_SHOW_HISTORY_CURSOR_STALE", "История неявок изменилась. Вернитесь к началу списка.")
			return
		}
		if errors.Is(err, specialist.ErrOfferNotAuthorized) {
			writeSpecialistError(w, r, http.StatusForbidden, "ADMIN_DENIED", "Доступ запрещён.")
			return
		}
		if err != nil {
			writeSpecialistError(w, r, http.StatusServiceUnavailable, "ADMIN_UNAVAILABLE", "Финансовая сводка недоступна.")
			return
		}
		writeJSON(w, http.StatusOK, result)
	})
	mux.HandleFunc("GET /v1/admin/operations", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		actor, ok := trustedClientIdentity(w, r, sessions, sessionErr, "")
		if !ok {
			return
		}
		owner, supported := store.(interface {
			PlatformAdminOperations(context.Context, string, string) (json.RawMessage, error)
		})
		if !supported {
			writeSpecialistError(w, r, http.StatusServiceUnavailable, "ADMIN_UNAVAILABLE", "Мониторинг недоступен.")
			return
		}
		after := r.URL.Query().Get("payout_after")
		if after != "" && !academyUUID(after) {
			writeSpecialistError(w, r, http.StatusBadRequest, "ADMIN_REQUEST_INVALID", "Недопустимый указатель страницы.")
			return
		}
		result, err := owner.PlatformAdminOperations(r.Context(), actor, after)
		if errors.Is(err, specialist.ErrOfferNotAuthorized) {
			writeSpecialistError(w, r, http.StatusForbidden, "ADMIN_DENIED", "Доступ запрещён.")
			return
		}
		if err != nil {
			writeSpecialistError(w, r, http.StatusServiceUnavailable, "ADMIN_UNAVAILABLE", "Мониторинг недоступен.")
			return
		}
		writeJSON(w, http.StatusOK, result)
	})
	mux.HandleFunc("GET /v1/admin/finance/payouts/{instructionID}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		actor, ok := trustedClientIdentity(w, r, sessions, sessionErr, "")
		if !ok {
			return
		}
		instructionID := r.PathValue("instructionID")
		if !academyUUID(instructionID) {
			writeSpecialistError(w, r, http.StatusBadRequest, "ADMIN_REQUEST_INVALID", "Недопустимый идентификатор расчёта.")
			return
		}
		owner, supported := store.(interface {
			PlatformAdminPayoutReadback(context.Context, string, string) (json.RawMessage, error)
		})
		if !supported {
			writeSpecialistError(w, r, http.StatusServiceUnavailable, "ADMIN_UNAVAILABLE", "Статус выплаты недоступен.")
			return
		}
		result, err := owner.PlatformAdminPayoutReadback(r.Context(), actor, instructionID)
		if errors.Is(err, specialist.ErrOfferNotAuthorized) {
			writeSpecialistError(w, r, http.StatusForbidden, "ADMIN_DENIED", "Доступ запрещён.")
			return
		}
		if err != nil {
			writeSpecialistError(w, r, http.StatusServiceUnavailable, "ADMIN_UNAVAILABLE", "Статус выплаты недоступен.")
			return
		}
		if result == nil {
			writeSpecialistError(w, r, http.StatusNotFound, "ADMIN_PAYOUT_NOT_FOUND", "Расчёт не найден.")
			return
		}
		writeJSON(w, http.StatusOK, result)
	})
	mux.HandleFunc("POST /v1/admin/operations/{kind}/{id}/retry", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		actor, ok := trustedClientIdentity(w, r, sessions, sessionErr, "")
		if !ok {
			return
		}
		owner, supported := store.(interface {
			AdminPrioritizeRetry(context.Context, string, string, string, string, string, [32]byte, time.Time) error
		})
		if !supported || key == ([32]byte{}) {
			writeSpecialistError(w, r, http.StatusServiceUnavailable, "ADMIN_UNAVAILABLE", "Повтор недоступен.")
			return
		}
		if r.Header.Get("X-APGIC-Moderation") != "decision-v1" || r.Header.Get("Content-Type") != "application/json" {
			writeSpecialistError(w, r, http.StatusUnsupportedMediaType, "ADMIN_REQUEST_INVALID", "Неверный формат.")
			return
		}
		var body struct {
			Code   string `json:"code"`
			Reason string `json:"reason"`
		}
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
		decoder.DisallowUnknownFields()
		if decoder.Decode(&body) != nil || decoder.Decode(new(any)) != io.EOF || len(body.Code) != 6 {
			writeSpecialistError(w, r, http.StatusBadRequest, "ADMIN_REQUEST_INVALID", "Укажите причину и код.")
			return
		}
		if err := owner.AdminPrioritizeRetry(r.Context(), actor, r.PathValue("kind"), r.PathValue("id"), body.Code, body.Reason, key, now().UTC()); err != nil {
			writeBookableSupplyFailure(w, r, err)
			return
		}
		w.WriteHeader(http.StatusAccepted)
	})
	mux.HandleFunc("GET /v1/admin/overview", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		actor, ok := trustedClientIdentity(w, r, sessions, sessionErr, "")
		if !ok {
			return
		}
		owner, supported := store.(interface {
			PlatformAdminOverview(context.Context, string) (map[string]int64, error)
		})
		if !supported {
			writeSpecialistError(w, r, http.StatusServiceUnavailable, "ADMIN_UNAVAILABLE", "Администрирование недоступно.")
			return
		}
		overview, err := owner.PlatformAdminOverview(r.Context(), actor)
		if errors.Is(err, specialist.ErrOfferNotAuthorized) {
			writeSpecialistError(w, r, http.StatusForbidden, "ADMIN_DENIED", "Нет полномочий администратора платформы.")
			return
		}
		if err != nil {
			writeSpecialistError(w, r, http.StatusServiceUnavailable, "ADMIN_UNAVAILABLE", "Сводка недоступна.")
			return
		}
		w.Header().Set("X-APGIC-Admin-Identity", actor)
		writeJSON(w, http.StatusOK, overview)
	})
	mux.HandleFunc("GET /v1/admin/specialists/pending", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		actor, ok := trustedClientIdentity(w, r, sessions, sessionErr, "")
		if !ok {
			return
		}
		owner, supported := store.(specialistModerationStore)
		if !supported {
			writeSpecialistError(w, r, http.StatusServiceUnavailable, "MODERATION_UNAVAILABLE", "Модерация недоступна.")
			return
		}
		granted, err := owner.ActiveSpecialistModerator(r.Context(), actor)
		if err != nil {
			writeSpecialistError(w, r, http.StatusServiceUnavailable, "AUTH_STORE_UNAVAILABLE", "Проверка доступа недоступна.")
			return
		}
		id, err := persistentid.New()
		if err != nil {
			writeSpecialistError(w, r, http.StatusServiceUnavailable, "AUTH_AUDIT_UNAVAILABLE", "Аудит недоступен.")
			return
		}
		const scope = "apgic/specialist-moderation"
		const action = "specialist.moderation.list"
		permissions := map[string]struct{}{}
		if granted {
			permissions[action] = struct{}{}
		}
		result, err := (authz.Evaluator{PolicyVersion: "authz-policy-v1", Appender: owner}).Authorize(authz.Input{
			Principal: authz.Principal{ID: actor, TenantID: scope, Permissions: permissions},
			Resource:  authz.ResourceRef{ID: "pending", TenantID: scope},
			Action:    action, Risk: authz.RiskNormal, Now: now().UTC(),
			CorrelationID: "authz:" + id, AuditRecordID: id,
		})
		if err != nil {
			writeSpecialistError(w, r, http.StatusServiceUnavailable, "AUTH_AUDIT_UNAVAILABLE", "Аудит недоступен.")
			return
		}
		if result.Decision != authz.Allow {
			writeSpecialistError(w, r, http.StatusForbidden, result.ReasonCode, "Доступ запрещён.")
			return
		}
		query, err := url.ParseQuery(r.URL.RawQuery)
		if err != nil {
			writeSpecialistError(w, r, http.StatusBadRequest, "MODERATION_CURSOR_INVALID", "Недопустимая страница очереди.")
			return
		}
		for name, values := range query {
			if name != "after" || len(values) != 1 || values[0] == "" {
				writeSpecialistError(w, r, http.StatusBadRequest, "MODERATION_CURSOR_INVALID", "Недопустимая страница очереди.")
				return
			}
		}
		after := query.Get("after")
		if _, _, err = specialist.ParseModerationCursor(after); err != nil {
			writeSpecialistError(w, r, http.StatusBadRequest, "MODERATION_CURSOR_INVALID", "Недопустимая страница очереди.")
			return
		}
		if pager, ok := owner.(interface {
			ModerationQueuePage(context.Context, string, string) (specialist.ModerationPage, error)
		}); ok {
			page, err := pager.ModerationQueuePage(r.Context(), actor, after)
			if errors.Is(err, specialist.ErrModerationCursorStale) {
				writeSpecialistError(w, r, http.StatusConflict, "MODERATION_CURSOR_STALE", "Очередь изменилась. Обновите список.")
				return
			}
			if err != nil {
				writeBookableSupplyFailure(w, r, err)
				return
			}
			w.Header().Set("X-APGIC-Admin-Identity", actor)
			writeJSON(w, http.StatusOK, page)
			return
		}
		if after != "" {
			writeSpecialistError(w, r, http.StatusServiceUnavailable, "MODERATION_UNAVAILABLE", "Модерация недоступна.")
			return
		}
		profiles, err := owner.ModerationQueue(r.Context(), actor)
		if err != nil {
			writeBookableSupplyFailure(w, r, err)
			return
		}
		w.Header().Set("X-APGIC-Admin-Identity", actor)
		writeJSON(w, http.StatusOK, map[string]any{"profiles": profiles})
	})
	mux.HandleFunc("POST /v1/admin/specialists/{kind}/{id}/decision", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		actor, ok := trustedClientIdentity(w, r, sessions, sessionErr, "")
		if !ok {
			return
		}
		owner, supported := store.(specialistModerationStore)
		if !supported || key == ([32]byte{}) {
			writeSpecialistError(w, r, http.StatusServiceUnavailable, "MODERATION_UNAVAILABLE", "Модерация недоступна.")
			return
		}
		if r.Header.Get("X-APGIC-Moderation") != "decision-v1" || r.Header.Get("Content-Type") != "application/json" {
			writeSpecialistError(w, r, http.StatusUnsupportedMediaType, "MODERATION_REQUEST_INVALID", "Неверный формат.")
			return
		}
		var body struct {
			Approved *bool  `json:"approved"`
			Code     string `json:"code"`
		}
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 512))
		decoder.DisallowUnknownFields()
		var trailing any
		if decoder.Decode(&body) != nil || body.Approved == nil || len(body.Code) != 6 || decoder.Decode(&trailing) != io.EOF {
			writeSpecialistError(w, r, http.StatusBadRequest, "MODERATION_REQUEST_INVALID", "Укажите решение и шестизначный код.")
			return
		}
		err := owner.ModerateSpecialist(r.Context(), actor, r.PathValue("id"), r.PathValue("kind"), *body.Approved, body.Code, key, now().UTC())
		if err != nil {
			if errors.Is(err, specialist.ErrEvidenceInvalid) || errors.Is(err, specialist.ErrProfileInvalid) {
				writeSpecialistError(w, r, http.StatusConflict, "MODERATION_DECISION_CONFLICT", "Заявка изменилась. Обновите очередь.")
				return
			}
			writeBookableSupplyFailure(w, r, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
}
