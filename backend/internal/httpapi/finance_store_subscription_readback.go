package httpapi

import (
	"context"
	"errors"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/authz"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/finance"
	"net/http"
	"time"
)

func registerFinanceStoreSubscriptionReadback(mux *http.ServeMux, store FinanceOperationsStore, sessions *clientSessionManager, stepUp *stepUpManager, sessionConfigErr error, now func() time.Time) {
	mux.HandleFunc("GET /v1/finance/operations/store-subscriptions/{entitlementID}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		id := r.PathValue("entitlementID")
		op, ok := authorizeFinanceOperator(w, r, store, sessions, stepUp, sessionConfigErr, now, finance.StoreSubscriptionReadbackAction, authz.RiskHigh, "store-subscription/"+id)
		if !ok {
			return
		}
		proof := stepUp.evidenceFromRequest(r, op.identityID, op.sessionRef)
		if proof == nil || proof.Method != "TOTP" {
			writeDemandError(w, r, 428, "AUTH_STEP_UP_REQUIRED", "Требуется подтверждение TOTP текущей сессии.", false, nil)
			return
		}
		if r.Header.Get("X-Finance-Identity") != op.identityID {
			writeDemandError(w, r, 403, "AUTH_PERMISSION_DENIED", "Сессия финансового оператора изменилась.", false, nil)
			return
		}
		if r.URL.RawQuery != "" {
			writeDemandError(w, r, 400, "FINANCE_SUBSCRIPTION_ID_INVALID", "Неверный запрос.", false, nil)
			return
		}
		owner, supported := store.(interface {
			FinanceStoreSubscriptionReadback(context.Context, string, string, string, string, string) (finance.StoreSubscriptionReadback, error)
		})
		if !supported {
			writeDemandError(w, r, 503, "FINANCE_SUBSCRIPTION_READBACK_UNAVAILABLE", "Диагностика недоступна.", true, nil)
			return
		}
		result, err := owner.FinanceStoreSubscriptionReadback(r.Context(), op.identityID, op.grantID, op.sessionRef, op.auditID, id)
		switch {
		case errors.Is(err, finance.ErrOperatorNotGranted):
			writeDemandError(w, r, 403, "AUTH_PERMISSION_DENIED", "Доступ больше не подтверждён.", false, nil)
		case errors.Is(err, finance.ErrResolutionInvalid):
			writeDemandError(w, r, 400, "FINANCE_SUBSCRIPTION_ID_INVALID", "Неверный ID подписки.", false, nil)
		case errors.Is(err, finance.ErrStoreSubscriptionNotFound):
			writeDemandError(w, r, 404, "FINANCE_SUBSCRIPTION_NOT_FOUND", "Подписка не найдена.", false, nil)
		case err != nil || result.EntitlementID != id || result.OperatorIdentityID != op.identityID || result.ObservedAt.IsZero():
			writeDemandError(w, r, 503, "FINANCE_SUBSCRIPTION_READBACK_UNAVAILABLE", "Диагностика недоступна.", true, nil)
		default:
			writeJSON(w, 200, result)
		}
	})
}
