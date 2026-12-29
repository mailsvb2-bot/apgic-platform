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

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/audit"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/authz"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/finance"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/persistentid"
)

// FinanceOperationsStore backs the finance-operations discrepancy workflow.
// Operator capability is an explicit append-only grant provisioned outside
// the API; there is no self-service path to obtain it.
type FinanceOperationsStore interface {
	audit.Appender
	ActiveFinanceOperatorGrant(context.Context, string, time.Time) (string, bool, error)
	ListOpenFinanceDiscrepanciesPage(context.Context, int, string) (finance.OpenDiscrepancyPage, error)
	ReadFinanceDiscrepancy(context.Context, string) (finance.DiscrepancyReadback, error)
	ResolveFinanceDiscrepancy(context.Context, finance.DiscrepancyResolutionRequest) (finance.DiscrepancyResolution, error)
}

const (
	financeOpsTenant          = "apgic/finance-operations"
	financeOpsActionList      = "finance.discrepancy.list"
	financeOpsActionResolve   = "finance.discrepancy.resolve"
	financeOpsActionCost      = "finance.variable_cost.attribute"
	financeOpsPolicyVersion   = "authz-policy-v1"
	financeOpsMaxRequestBytes = 16 * 1024
)

type financeOperatorContext struct {
	identityID string
	sessionRef string
	grantID    string
	auditID    string
}

// authorizeFinanceOperator binds the trusted session, evaluates the audited
// authz decision and writes the error response itself when not allowed.
func authorizeFinanceOperator(
	w http.ResponseWriter,
	r *http.Request,
	store FinanceOperationsStore,
	sessions *clientSessionManager,
	stepUp *stepUpManager,
	sessionConfigErr error,
	now func() time.Time,
	action string,
	risk authz.Risk,
	resourceID string,
) (financeOperatorContext, bool) {
	var op financeOperatorContext
	if store == nil || sessions == nil || stepUp == nil || sessionConfigErr != nil {
		writeDemandError(w, r, http.StatusServiceUnavailable, "FINANCE_OPERATIONS_UNAVAILABLE", "Финансовые операции временно недоступны.", true, nil)
		return op, false
	}
	identityID, ok := trustedClientIdentity(w, r, sessions, sessionConfigErr, "")
	if !ok {
		return op, false
	}
	sessionIdentityID, sessionRef, err := sessions.identityAndReferenceFromRequest(r)
	if err != nil || sessionIdentityID != identityID {
		writeDemandError(w, r, http.StatusUnauthorized, "AUTH_SESSION_INVALID", "Сессия недействительна.", false, nil)
		return op, false
	}
	at := now().UTC()
	grantID, granted, err := store.ActiveFinanceOperatorGrant(r.Context(), identityID, at)
	if err != nil {
		writeDemandError(w, r, http.StatusServiceUnavailable, "AUTH_STORE_UNAVAILABLE", "Проверка доступа временно недоступна.", true, nil)
		return op, false
	}
	auditID, err := persistentid.New()
	if err != nil {
		writeDemandError(w, r, http.StatusServiceUnavailable, "AUTH_AUDIT_UNAVAILABLE", "Проверка доступа временно недоступна.", true, nil)
		return op, false
	}
	correlation := strings.TrimSpace(r.Header.Get("X-Correlation-Id"))
	if correlation == "" {
		correlation = "authz:" + auditID
	}
	// New clients bind pages, exact readbacks and decisions to the operator
	// proven by the first signed read. A changed identity is an audited
	// denial, even if the new identity also holds a finance grant.
	if action == financeOpsActionList || action == financeOpsActionResolve {
		if values := r.Header.Values("X-Finance-Identity"); len(values) != 0 && (len(values) != 1 || values[0] != identityID) {
			granted = false
		}
	}
	principal := authz.Principal{ID: identityID, TenantID: financeOpsTenant, SessionRef: sessionRef, Permissions: map[string]struct{}{}}
	if granted {
		principal.Permissions[financeOpsActionList] = struct{}{}
		principal.Permissions[finance.CaptureReadbackAction] = struct{}{}
		principal.Permissions[finance.CaptureObservationRequestAction] = struct{}{}
		principal.Permissions[finance.LiveEventRefundReadbackAction] = struct{}{}
		principal.Permissions[finance.StoreSubscriptionReadbackAction] = struct{}{}
		principal.Permissions[financeOpsActionResolve] = struct{}{}
		if action == financeOpsActionCost {
			if checker, supported := store.(interface {
				ActiveFinanceVariableCostGrant(context.Context, string, time.Time) (string, bool, error)
			}); supported {
				costGrant, costAllowed, err := checker.ActiveFinanceVariableCostGrant(r.Context(), identityID, at)
				if err != nil {
					writeDemandError(w, r, http.StatusServiceUnavailable, "AUTH_STORE_UNAVAILABLE", "Проверка доступа временно недоступна.", true, nil)
					return op, false
				}
				if costAllowed {
					grantID = costGrant
					principal.Permissions[financeOpsActionCost] = struct{}{}
				}
			}
		}
	}
	if evidence := stepUp.evidenceFromRequest(r, identityID, sessionRef); evidence != nil {
		acceptable := (action != finance.CaptureObservationRequestAction && action != finance.CaptureReadbackAction && action != finance.LiveEventRefundReadbackAction && action != finance.StoreSubscriptionReadbackAction) || evidence.Method == "TOTP"
		if evidence.Method == "TOTP" {
			// A revoked/reprovisioned factor must invalidate its old signed
			// step-up cookie immediately, not merely after the ten-minute TTL.
			checker, supported := store.(interface {
				FinanceMFAActiveAt(context.Context, string, time.Time) (bool, error)
			})
			if !supported {
				writeDemandError(w, r, http.StatusServiceUnavailable, "MFA_STORE_UNAVAILABLE", "Проверка второго фактора недоступна.", true, nil)
				return op, false
			}
			var err error
			acceptable, err = checker.FinanceMFAActiveAt(r.Context(), identityID, evidence.IssuedAt)
			if err != nil {
				writeDemandError(w, r, http.StatusServiceUnavailable, "MFA_STORE_UNAVAILABLE", "Проверка второго фактора недоступна.", true, nil)
				return op, false
			}
		}
		if acceptable {
			issued := evidence.IssuedAt
			principal.StepUpAt, principal.StepUpMethod = &issued, evidence.Method
		}
	}
	result, err := (authz.Evaluator{PolicyVersion: financeOpsPolicyVersion, Appender: store}).Authorize(authz.Input{
		Principal:     principal,
		Resource:      authz.ResourceRef{ID: resourceID, TenantID: financeOpsTenant},
		Action:        action,
		Risk:          risk,
		Now:           at,
		MaxStepUpAge:  stepUpTTL,
		CorrelationID: correlation,
		AuditRecordID: auditID,
	})
	if err != nil {
		writeDemandError(w, r, http.StatusServiceUnavailable, "AUTH_AUDIT_UNAVAILABLE", "Проверка доступа временно недоступна.", true, nil)
		return op, false
	}
	if result.Decision == authz.StepUpRequired {
		writeDemandError(w, r, http.StatusPreconditionRequired, result.ReasonCode, "Для этого действия требуется повторное подтверждение личности.", false, []string{result.ReasonCode})
		return op, false
	}
	if result.Decision != authz.Allow {
		writeDemandError(w, r, http.StatusForbidden, result.ReasonCode, "Доступ к финансовым операциям запрещён.", false, []string{result.ReasonCode})
		return op, false
	}
	return financeOperatorContext{identityID: identityID, sessionRef: sessionRef, grantID: grantID, auditID: auditID}, true
}

func registerFinanceOperations(
	mux *http.ServeMux,
	store FinanceOperationsStore,
	sessions *clientSessionManager,
	stepUp *stepUpManager,
	sessionConfigErr error,
	now func() time.Time,
) {
	registerFinanceCaptureReadback(mux, store, sessions, stepUp, sessionConfigErr, now)
	registerFinanceLiveEventRefundReadback(mux, store, sessions, stepUp, sessionConfigErr, now)
	registerFinanceStoreSubscriptionReadback(mux, store, sessions, stepUp, sessionConfigErr, now)
	mux.HandleFunc("POST /v1/finance/operations/variable-costs/{ledgerID}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if r.Header.Get("Content-Type") != "application/json" || r.Header.Get("X-APGIC-Finance") != "cost-v1" {
			writeDemandError(w, r, http.StatusUnsupportedMediaType, "FINANCE_COST_INVALID", "Неверный формат запроса.", false, nil)
			return
		}
		ledgerID := r.PathValue("ledgerID")
		op, ok := authorizeFinanceOperator(w, r, store, sessions, stepUp, sessionConfigErr, now,
			financeOpsActionCost, authz.RiskHigh, "ledger/"+ledgerID)
		if !ok {
			return
		}
		owner, supported := store.(interface {
			AttributeFinanceVariableCost(context.Context, string, string, string, string, string, string, string, time.Time) error
		})
		if !supported {
			writeDemandError(w, r, http.StatusServiceUnavailable, "FINANCE_COST_UNAVAILABLE", "Регистрация расходов недоступна.", true, nil)
			return
		}
		var body struct {
			OrderID  string `json:"order_id"`
			Category string `json:"category"`
			Reason   string `json:"reason"`
		}
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
		decoder.DisallowUnknownFields()
		if decoder.Decode(&body) != nil || decoder.Decode(new(any)) != io.EOF {
			writeDemandError(w, r, http.StatusBadRequest, "FINANCE_COST_INVALID", "Некорректные данные.", false, nil)
			return
		}
		err := owner.AttributeFinanceVariableCost(r.Context(), op.identityID, op.grantID, op.auditID, ledgerID, body.OrderID, body.Category, body.Reason, now().UTC())
		switch {
		case err == nil:
			w.WriteHeader(http.StatusNoContent)
		case errors.Is(err, finance.ErrOperatorNotGranted):
			writeDemandError(w, r, http.StatusForbidden, "AUTH_PERMISSION_DENIED", "Нет полномочий.", false, nil)
		case errors.Is(err, finance.ErrResolutionConflict):
			writeDemandError(w, r, http.StatusConflict, "FINANCE_COST_CONFLICT", "Проводка уже привязана иначе.", false, nil)
		case errors.Is(err, finance.ErrResolutionInvalid):
			writeDemandError(w, r, http.StatusUnprocessableEntity, "FINANCE_COST_INVALID", "Проводка или основание не прошли проверку.", false, nil)
		default:
			writeDemandError(w, r, http.StatusServiceUnavailable, "FINANCE_COST_UNAVAILABLE", "Регистрация расходов недоступна.", true, nil)
		}
	})
	mux.HandleFunc("GET /v1/finance/operations/discrepancies", func(w http.ResponseWriter, r *http.Request) {
		op, ok := authorizeFinanceOperator(w, r, store, sessions, stepUp, sessionConfigErr, now,
			financeOpsActionList, authz.RiskNormal, "discrepancies")
		if !ok {
			return
		}
		// Pagination bounds are part of the privileged operations contract.
		// Never silently reinterpret malformed values as a default, and do
		// not let callers request an unbounded financial evidence scan.
		w.Header().Set("Cache-Control", "no-store")
		query, parseErr := url.ParseQuery(r.URL.RawQuery)
		if parseErr != nil {
			writeDemandError(w, r, http.StatusBadRequest, "FINANCE_DISCREPANCY_CURSOR_INVALID", "Некорректная страница расхождений.", false, nil)
			return
		}
		limit := 50
		if values, supplied := query["limit"]; supplied {
			if len(values) != 1 || values[0] == "" {
				writeDemandError(w, r, http.StatusBadRequest, "FINANCE_DISCREPANCY_LIMIT_INVALID", "Некорректный лимит списка расхождений.", false, nil)
				return
			}
			parsed, err := strconv.Atoi(values[0])
			if err != nil || parsed < 1 || parsed > 200 {
				writeDemandError(w, r, http.StatusBadRequest, "FINANCE_DISCREPANCY_LIMIT_INVALID", "Лимит должен быть от 1 до 200.", false, nil)
				return
			}
			limit = parsed
		}
		after := ""
		if values, supplied := query["after"]; supplied {
			if len(values) != 1 || values[0] == "" {
				writeDemandError(w, r, http.StatusBadRequest, "FINANCE_DISCREPANCY_CURSOR_INVALID", "Некорректная страница расхождений.", false, nil)
				return
			}
			after = values[0]
		}
		page, err := store.ListOpenFinanceDiscrepanciesPage(r.Context(), limit, after)
		if errors.Is(err, finance.ErrResolutionInvalid) {
			writeDemandError(w, r, http.StatusBadRequest, "FINANCE_DISCREPANCY_CURSOR_INVALID", "Некорректная страница расхождений.", false, nil)
			return
		}
		if err != nil {
			writeDemandError(w, r, http.StatusServiceUnavailable, "FINANCE_DISCREPANCIES_UNAVAILABLE", "Список расхождений временно недоступен.", true, nil)
			return
		}
		page.OperatorIdentityID = op.identityID
		writeJSON(w, http.StatusOK, page)
	})

	// Exact readback is independent of queue pagination, but keeps the same
	// session, active operator grant and authorization audit as queue reads.
	mux.HandleFunc("GET /v1/finance/operations/discrepancies/{discrepancyID}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("discrepancyID")
		if _, ok := authorizeFinanceOperator(w, r, store, sessions, stepUp, sessionConfigErr, now,
			financeOpsActionList, authz.RiskNormal, "discrepancy/"+id); !ok {
			return
		}
		result, err := store.ReadFinanceDiscrepancy(r.Context(), id)
		w.Header().Set("Cache-Control", "no-store")
		switch {
		case errors.Is(err, finance.ErrResolutionInvalid):
			writeDemandError(w, r, http.StatusBadRequest, "FINANCE_DISCREPANCY_ID_INVALID", "Некорректный идентификатор расхождения.", false, nil)
		case errors.Is(err, finance.ErrDiscrepancyNotFound):
			writeDemandError(w, r, http.StatusNotFound, "FINANCE_DISCREPANCY_NOT_FOUND", "Расхождение не найдено.", false, nil)
		case err != nil || result.DiscrepancyID != id || (result.State != "OPEN" && result.State != "RESOLVED"):
			writeDemandError(w, r, http.StatusServiceUnavailable, "FINANCE_DISCREPANCIES_UNAVAILABLE", "Статус расхождения временно недоступен.", true, nil)
		default:
			writeJSON(w, http.StatusOK, result)
		}
	})

	mux.HandleFunc("POST /v1/finance/operations/discrepancies/{discrepancyID}/resolutions", func(w http.ResponseWriter, r *http.Request) {
		discrepancyID := strings.TrimSpace(r.PathValue("discrepancyID"))
		op, ok := authorizeFinanceOperator(w, r, store, sessions, stepUp, sessionConfigErr, now,
			financeOpsActionResolve, authz.RiskHigh, "discrepancy/"+discrepancyID)
		if !ok {
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, financeOpsMaxRequestBytes)
		decoder := json.NewDecoder(r.Body)
		decoder.DisallowUnknownFields()
		var body finance.DiscrepancyResolutionRequest
		if err := decoder.Decode(&body); err != nil {
			writeDemandError(w, r, http.StatusBadRequest, "FINANCE_RESOLUTION_INVALID", "Решение по расхождению заполнено неверно.", false, nil)
			return
		}
		// A privileged finance decision must contain exactly one JSON object.
		// Decode again to reject trailing objects, tokens and oversized padding
		// instead of silently processing an ambiguous request.
		var trailing any
		if err := decoder.Decode(&trailing); err != io.EOF {
			writeDemandError(w, r, http.StatusBadRequest, "FINANCE_RESOLUTION_INVALID", "Запрос должен содержать ровно один JSON-объект.", false, nil)
			return
		}
		body.DiscrepancyID = discrepancyID
		body.OperatorID, body.OperatorGrantID = op.identityID, op.grantID
		body.StepUpSessionRef, body.AuditRef = op.sessionRef, "audit/"+op.auditID
		body.ResolvedAt = now().UTC()
		resolution, err := store.ResolveFinanceDiscrepancy(r.Context(), body)
		switch {
		case err == nil:
			status := http.StatusCreated
			if resolution.Replayed {
				status = http.StatusOK
			}
			w.Header().Set("Cache-Control", "no-store")
			writeJSON(w, status, resolution)
		case errors.Is(err, finance.ErrDiscrepancyNotFound):
			writeDemandError(w, r, http.StatusNotFound, "FINANCE_DISCREPANCY_NOT_FOUND", "Расхождение не найдено.", false, nil)
		case errors.Is(err, finance.ErrOperatorNotGranted):
			writeDemandError(w, r, http.StatusForbidden, "AUTH_PERMISSION_DENIED", "Доступ к финансовым операциям запрещён.", false, nil)
		case errors.Is(err, finance.ErrDiscrepancyAlreadyResolved):
			writeDemandError(w, r, http.StatusConflict, "FINANCE_DISCREPANCY_ALREADY_RESOLVED", "Расхождение уже закрыто; история не изменена.", false, nil)
		case errors.Is(err, finance.ErrResolutionConflict):
			writeDemandError(w, r, http.StatusConflict, "FINANCE_RESOLUTION_IDEMPOTENCY_CONFLICT", "Ключ идемпотентности уже использован для другого решения.", false, nil)
		case errors.Is(err, finance.ErrResolutionInvalid):
			writeDemandError(w, r, http.StatusUnprocessableEntity, "FINANCE_RESOLUTION_INVALID", "Решение по расхождению не прошло проверку доказательств.", false, nil)
		default:
			writeDemandError(w, r, http.StatusServiceUnavailable, "FINANCE_RESOLUTION_UNAVAILABLE", "Финансовые операции временно недоступны.", true, nil)
		}
	})
}
