package httpapi

import (
	"context"
	"net/http"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/audit"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/authz"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/persistentid"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/specialist"
)

type specialistModerationStore interface {
	audit.Appender
	ActiveSpecialistModerator(context.Context, string) (bool, error)
	ModerationQueue(context.Context, string) ([]specialist.Profile, error)
}

func registerSpecialistModeration(mux *http.ServeMux, store specialist.Store, sessions *clientSessionManager, sessionErr error, now func() time.Time) {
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
		profiles, err := owner.ModerationQueue(r.Context(), actor)
		if err != nil {
			writeBookableSupplyFailure(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"profiles": profiles})
	})
}
