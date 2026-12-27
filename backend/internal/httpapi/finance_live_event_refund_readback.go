package httpapi

import (
	"context"
	"errors"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/authz"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/finance"
	"net/http"
	"time"
)

func registerFinanceLiveEventRefundReadback(mux *http.ServeMux, store FinanceOperationsStore, sessions *clientSessionManager, stepUp *stepUpManager, sessionConfigErr error, now func() time.Time) {
	mux.HandleFunc("GET /v1/finance/operations/live-event-refunds/{refundID}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		id := r.PathValue("refundID")
		op, ok := authorizeFinanceOperator(w, r, store, sessions, stepUp, sessionConfigErr, now, finance.LiveEventRefundReadbackAction, authz.RiskHigh, "live-event-refund/"+id)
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
			writeDemandError(w, r, 400, "FINANCE_REFUND_ID_INVALID", "Неверный запрос.", false, nil)
			return
		}
		owner, supported := store.(interface {
			FinanceLiveEventRefundReadback(context.Context, string, string, string, string, string) (finance.LiveEventRefundReadback, error)
		})
		if !supported {
			writeDemandError(w, r, 503, "FINANCE_REFUND_READBACK_UNAVAILABLE", "Проверка доказательств недоступна.", true, nil)
			return
		}
		result, err := owner.FinanceLiveEventRefundReadback(r.Context(), op.identityID, op.grantID, op.sessionRef, op.auditID, id)
		switch {
		case errors.Is(err, finance.ErrOperatorNotGranted):
			writeDemandError(w, r, 403, "AUTH_PERMISSION_DENIED", "Доступ больше не подтверждён.", false, nil)
		case errors.Is(err, finance.ErrResolutionInvalid):
			writeDemandError(w, r, 400, "FINANCE_REFUND_ID_INVALID", "Неверный ID возврата.", false, nil)
		case errors.Is(err, finance.ErrLiveEventRefundNotFound):
			writeDemandError(w, r, 404, "FINANCE_REFUND_NOT_FOUND", "Возврат мероприятия не найден.", false, nil)
		case err != nil || result.RefundID != id || result.OperatorIdentityID != op.identityID || result.ObservedAt.IsZero():
			writeDemandError(w, r, 503, "FINANCE_REFUND_READBACK_UNAVAILABLE", "Проверка доказательств недоступна.", true, nil)
		default:
			writeJSON(w, 200, result)
		}
	})
}
