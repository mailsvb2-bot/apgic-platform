package httpapi

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/communication"
)

type ConsultationJoinStore interface {
	PrepareCommunicationJoin(context.Context, string, string, string, string, string, time.Time) (*communication.JoinPreparation, error)
	RecordCommunicationJoin(context.Context, string, string, string, communication.JoinPreparation, communication.IssuedRoomGrant, time.Time) error
}
type ConsultationJoinOptions struct {
	Store              ConsultationJoinStore
	Issuer             communication.RoomIssuer
	ProviderInstanceID string
	PolicyVersion      string
}

func registerConsultationJoin(mux *http.ServeMux, config ConsultationJoinOptions, sessions *clientSessionManager, sessionErr error, now func() time.Time) {
	mux.HandleFunc("POST /v1/consultations/{bookingID}/join", func(w http.ResponseWriter, r *http.Request) {
		if !consultationUUID.MatchString(r.PathValue("bookingID")) {
			writeDemandError(w, r, http.StatusBadRequest, "CONSULT_BOOKING_ID_INVALID", "Некорректная запись.", false, nil)
			return
		}
		identity, ok := trustedConsultationIdentity(w, r, sessions, sessionErr)
		if !ok {
			return
		}
		if r.Header.Get("X-APGIC-Request") != "consultation-v1" {
			writeDemandError(w, r, http.StatusForbidden, "COMM_JOIN_ORIGIN_INVALID", "Недоверенный запрос подключения.", false, nil)
			return
		}
		if config.Store == nil || config.Issuer == nil || !consultationUUID.MatchString(config.ProviderInstanceID) ||
			strings.TrimSpace(config.PolicyVersion) == "" {
			writeDemandError(w, r, http.StatusServiceUnavailable, "COMM_PROVIDER_UNAVAILABLE", "Провайдер консультации пока не подключён.", false, nil)
			return
		}
		key := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
		if len(key) < 16 || len(key) > 128 || strings.ContainsAny(key, " \t\r\n") {
			writeDemandError(w, r, http.StatusBadRequest, "COMM_JOIN_KEY_INVALID", "Нужен уникальный ключ подключения.", false, nil)
			return
		}
		stamp := now().UTC()
		decision, err := config.Store.PrepareCommunicationJoin(r.Context(), r.PathValue("bookingID"), identity,
			config.ProviderInstanceID, config.PolicyVersion, key, stamp)
		switch {
		case errors.Is(err, communication.ErrRoomIssuerUnavailable):
			writeDemandError(w, r, http.StatusServiceUnavailable, "COMM_PROVIDER_UNAVAILABLE", "Сервис связи не подготовлен.", true, nil)
			return
		case err != nil:
			writeDemandError(w, r, http.StatusServiceUnavailable, "COMM_JOIN_UNAVAILABLE", "Проверка входа временно недоступна.", true, nil)
			return
		case decision == nil:
			consultationHidden(w, r)
			return
		case decision.Decision.Decision != communication.Allow || decision.Decision.CredentialRequest == nil:
			writeDemandError(w, r, http.StatusForbidden, decision.Decision.ReasonCode, "Вход на консультацию пока недоступен.", false, nil)
			return
		}
		providerRequest, err := decision.ProviderRequest()
		if err != nil {
			writeDemandError(w, r, http.StatusForbidden, "COMM_JOIN_AUTHORITY_CHANGED", "Доступ к консультации изменился. Проверьте запись и повторите вход.", false, nil)
			return
		}
		grant, err := config.Issuer.IssueRoomJoin(r.Context(), providerRequest)
		if err != nil {
			writeDemandError(w, r, http.StatusServiceUnavailable, "COMM_ISSUER_FAILED", "Комната связи временно недоступна. Повторная оплата не нужна.", true, nil)
			return
		}
		// Issuing a credential crosses an external boundary. The session, booking,
		// participant and entitlement may have changed during that call. Reuse
		// the canonical decision owner at the *completion* time before making a
		// grant visible or recording its authorization.
		if _, ok := trustedClientIdentity(w, r, sessions, sessionErr, identity); !ok {
			return
		}
		completedAt := now().UTC()
		current, err := config.Store.PrepareCommunicationJoin(r.Context(), r.PathValue("bookingID"), identity,
			config.ProviderInstanceID, config.PolicyVersion, key, completedAt)
		if err != nil {
			writeDemandError(w, r, http.StatusServiceUnavailable, "COMM_JOIN_UNAVAILABLE", "Проверка входа временно недоступна.", true, nil)
			return
		}
		if current == nil || current.Decision.Decision != communication.Allow || current.Decision.CredentialRequest == nil ||
			current.Role != decision.Role || current.EntitlementVersionID != decision.EntitlementVersionID ||
			current.Decision.ProviderInstanceID != decision.Decision.ProviderInstanceID || current.Decision.PolicyVersion != decision.Decision.PolicyVersion ||
			!current.Decision.CredentialRequest.RoomContext.Equal(providerRequest.RoomContext) ||
			!grant.ExpiresAt.After(completedAt) || grant.ExpiresAt.After(decision.Decision.CredentialRequest.ExpiresAt) ||
			grant.ExpiresAt.After(current.Decision.CredentialRequest.ExpiresAt) {
			writeDemandError(w, r, http.StatusForbidden, "COMM_JOIN_AUTHORITY_CHANGED", "Доступ к консультации изменился. Проверьте запись и повторите вход.", false, nil)
			return
		}
		if err := config.Store.RecordCommunicationJoin(r.Context(), r.PathValue("bookingID"), identity, key, *current, grant, completedAt); err != nil {
			writeDemandError(w, r, http.StatusConflict, "COMM_JOIN_NOT_COMMITTED", "Подключение не подтверждено APGIC. Попробуйте ещё раз.", true, nil)
			return
		}
		if _, ok := trustedClientIdentity(w, r, sessions, sessionErr, identity); !ok {
			return
		}
		if activator, ok := config.Issuer.(communication.RoomAdmissionActivator); ok && current.Role == communication.RoleSpecialist {
			if err := activator.ActivateRoomAdmission(r.Context(), providerRequest, grant); err != nil {
				writeDemandError(w, r, http.StatusServiceUnavailable, "COMM_ROOM_ADMISSION_UNAVAILABLE", "Комната связи пока не открыта. Повторная оплата не нужна.", true, nil)
				return
			}
			// Provider activation crossed another external boundary. A revoked
			// entitlement or a changed schedule must still hide the credential.
			if _, ok := trustedClientIdentity(w, r, sessions, sessionErr, identity); !ok {
				return
			}
			admittedAt := now().UTC()
			latest, err := config.Store.PrepareCommunicationJoin(r.Context(), r.PathValue("bookingID"), identity,
				config.ProviderInstanceID, config.PolicyVersion, key, admittedAt)
			if err != nil || latest == nil || latest.Decision.Decision != communication.Allow || latest.Decision.CredentialRequest == nil ||
				latest.Role != current.Role || latest.EntitlementVersionID != current.EntitlementVersionID ||
				latest.Decision.ProviderInstanceID != current.Decision.ProviderInstanceID || latest.Decision.PolicyVersion != current.Decision.PolicyVersion ||
				!latest.Decision.CredentialRequest.RoomContext.Equal(providerRequest.RoomContext) || !grant.ExpiresAt.After(admittedAt) || grant.ExpiresAt.After(latest.Decision.CredentialRequest.ExpiresAt) {
				writeDemandError(w, r, http.StatusForbidden, "COMM_JOIN_AUTHORITY_CHANGED", "Доступ к консультации изменился. Проверьте запись и повторите вход.", false, nil)
				return
			}
		}
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, http.StatusOK, map[string]any{
			"booking_id":            r.PathValue("bookingID"),
			"provider_instance_id":  config.ProviderInstanceID,
			"join_uri":              grant.JoinURI,
			"credential_scope":      "ROOM_JOIN",
			"credential_expires_at": grant.ExpiresAt,
			"reason_code":           communication.ReasonAllowed,
		})
	})
}
