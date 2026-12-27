package httpapi

import (
	"context"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/authz"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/finance"
)

func registerFinanceCaptureReadback(mux *http.ServeMux, store FinanceOperationsStore, sessions *clientSessionManager, stepUp *stepUpManager, sessionConfigErr error, now func() time.Time) {
	handle := func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		id := r.PathValue("attemptID")
		action := finance.CaptureReadbackAction
		requestObservation := r.Method == http.MethodPost
		if requestObservation {
			action = finance.CaptureObservationRequestAction
			if !liveMutationAllowed(r) || (r.Header.Get("Sec-Fetch-Site") != "" && r.Header.Get("Origin") == "") {
				writeDemandError(w, r, 403, "AUTH_PERMISSION_DENIED", "Недостаточно прав.", false, nil)
				return
			}
			body, e := io.ReadAll(io.LimitReader(r.Body, 1))
			if e != nil || len(body) != 0 {
				writeDemandError(w, r, 400, "FINANCE_CAPTURE_ID_INVALID", "Неверный запрос.", false, nil)
				return
			}
		}
		if r.URL.RawQuery != "" {
			writeDemandError(w, r, 400, "FINANCE_CAPTURE_ID_INVALID", "Неверный запрос.", false, nil)
			return
		}
		op, ok := authorizeFinanceOperator(w, r, store, sessions, stepUp, sessionConfigErr, now, action, authz.RiskHigh, "capture-attempt/"+id)
		if !ok {
			return
		}
		// Other step-up methods are not implicitly accepted for this evidence.
		proof := stepUp.evidenceFromRequest(r, op.identityID, op.sessionRef)
		if proof == nil || proof.Method != "TOTP" {
			writeDemandError(w, r, http.StatusPreconditionRequired, "AUTH_STEP_UP_REQUIRED", "Требуется подтверждение TOTP текущей сессии.", false, nil)
			return
		}
		if expected := r.Header.Get("X-Finance-Identity"); (requestObservation || expected != "") && expected != op.identityID {
			writeDemandError(w, r, 403, "AUTH_PERMISSION_DENIED", "Сессия финансового оператора изменилась.", false, nil)
			return
		}
		owner, supported := store.(interface {
			FinanceCaptureReadback(context.Context, string, string, string, string, string) (finance.CaptureReadback, error)
		})
		if !supported {
			writeDemandError(w, r, http.StatusServiceUnavailable, "FINANCE_CAPTURE_READBACK_UNAVAILABLE", "Проверка доказательств недоступна.", true, nil)
			return
		}
		var result finance.CaptureReadback
		var err error
		if requestObservation {
			requester, supported := store.(interface {
				RequestFinanceCaptureObservation(context.Context, string, string, string, string, string) (finance.CaptureReadback, error)
			})
			if !supported {
				writeDemandError(w, r, 503, "FINANCE_CAPTURE_READBACK_UNAVAILABLE", "Проверка доказательств недоступна.", true, nil)
				return
			}
			result, err = requester.RequestFinanceCaptureObservation(r.Context(), op.identityID, op.grantID, op.sessionRef, op.auditID, id)
		} else {
			result, err = owner.FinanceCaptureReadback(r.Context(), op.identityID, op.grantID, op.sessionRef, op.auditID, id)
		}
		switch {
		case errors.Is(err, finance.ErrOperatorNotGranted):
			writeDemandError(w, r, http.StatusForbidden, "AUTH_PERMISSION_DENIED", "Доступ больше не подтверждён.", false, nil)
		case errors.Is(err, finance.ErrResolutionInvalid):
			writeDemandError(w, r, http.StatusBadRequest, "FINANCE_CAPTURE_ID_INVALID", "Неверный ID попытки оплаты.", false, nil)
		case errors.Is(err, finance.ErrCaptureAttemptNotFound):
			writeDemandError(w, r, http.StatusNotFound, "FINANCE_CAPTURE_NOT_FOUND", "Попытка банковской оплаты не найдена.", false, nil)
		case err != nil || result.AttemptID != id || result.OperatorIdentityID != op.identityID || result.ObservedAt.IsZero():
			writeDemandError(w, r, http.StatusServiceUnavailable, "FINANCE_CAPTURE_READBACK_UNAVAILABLE", "Проверка доказательств недоступна.", true, nil)
		default:
			writeJSON(w, http.StatusOK, result)
		}
	}
	mux.HandleFunc("GET /v1/finance/operations/capture-attempts/{attemptID}", handle)
	mux.HandleFunc("POST /v1/finance/operations/capture-attempts/{attemptID}/observation", handle)
}
