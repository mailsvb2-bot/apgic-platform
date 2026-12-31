package httpapi

import (
	"context"
	"errors"
	"net/http"
	"net/url"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/commerce"
)

type consultationPackageOwnerStore interface {
	ReadConsultationPackageConfiguration(context.Context, string, string, string, string, string) (commerce.ConsultationPackageConfiguration, error)
	ConfigureConsultationPackage(context.Context, string, string, string, string, commerce.ConsultationPackageTermsInput) (commerce.ConsultationPackageTerms, error)
}
type consultationPackageClientStore interface {
	ReadConsultationPackages(context.Context, string, string, string) (commerce.ConsultationPackageView, error)
	PrepareConsultationPackage(context.Context, string, string, string, string) (commerce.ConsultationPackagePreparation, error)
	CancelConsultationPackagePreparation(context.Context, string, string) (commerce.ConsultationPackagePreparation, error)
}

func consultationPackageIdentity(w http.ResponseWriter, r *http.Request, sessions *clientSessionManager, sessionErr error, ownerPage bool) (string, bool) {
	w.Header().Set("Cache-Control", "private, no-store")
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || (len(query) != 0 && !(r.Method == "GET" && (r.URL.Path == "/v1/client/personal/consultation-packages" || ownerPage))) {
		consultationPackageError(w, r, commerce.ErrConsultationPackageInvalid)
		return "", false
	}
	if r.Method != "GET" && (!liveMutationAllowed(r) || r.Header.Get("X-APGIC-Request") != "consultation-package-v1") {
		consultationPackageError(w, r, commerce.ErrConsultationPackageDenied)
		return "", false
	}
	actor, ok := requiredClientSessionIdentity(w, r, sessions, sessionErr)
	if ok && r.Header.Get("X-Checkout-Identity") != "" && r.Header.Get("X-Checkout-Identity") != actor {
		consultationPackageError(w, r, commerce.ErrConsultationPackageDenied)
		return "", false
	}
	return actor, ok
}
func consultationPackageError(w http.ResponseWriter, r *http.Request, err error) {
	status, code, message := http.StatusServiceUnavailable, "CONSULTATION_PACKAGE_UNAVAILABLE", "Подготовка пакетов пока недоступна. Покупка не производится."
	switch {
	case errors.Is(err, commerce.ErrConsultationPackageInvalid):
		status, code, message = 400, "CONSULTATION_PACKAGE_INVALID", "Проверьте параметры пакета."
	case errors.Is(err, commerce.ErrConsultationPackageDenied):
		status, code, message = 403, "CONSULTATION_PACKAGE_DENIED", "Нет прав на этот пакет."
	case errors.Is(err, commerce.ErrConsultationPackageConflict):
		status, code, message = 409, "CONSULTATION_PACKAGE_CONFLICT", "Условия пакета изменились или подготовка уже существует. Обновите список."
	case errors.Is(err, commerce.ErrConsultationPackageNotFound):
		status, code, message = 404, "CONSULTATION_PACKAGE_NOT_FOUND", "Пакет не найден."
	}
	writeDemandError(w, r, status, code, message, status >= 500, nil)
}
func registerConsultationPackageConfiguration(mux *http.ServeMux, store organizationProductStore, sessions *clientSessionManager, sessionErr error) {
	const path = "/v1/organizations/{organizationID}/products/{productID}/consultation-package-terms"
	mux.HandleFunc("GET "+path, func(w http.ResponseWriter, r *http.Request) {
		actor, ok := consultationPackageIdentity(w, r, sessions, sessionErr, true)
		if !ok {
			return
		}
		owner, ok := store.(consultationPackageOwnerStore)
		if !ok {
			consultationPackageError(w, r, nil)
			return
		}
		query := r.URL.Query()
		for k, v := range query {
			if (k != "offer_cursor" && k != "offers_revision") || len(v) != 1 || v[0] == "" {
				consultationPackageError(w, r, commerce.ErrConsultationPackageInvalid)
				return
			}
		}
		result, err := owner.ReadConsultationPackageConfiguration(r.Context(), actor, r.PathValue("organizationID"), r.PathValue("productID"), query.Get("offer_cursor"), query.Get("offers_revision"))
		if err != nil {
			consultationPackageError(w, r, err)
			return
		}
		if result.IdentityID != actor || result.ProductID != r.PathValue("productID") || result.CheckoutState != commerce.ConsultationPackageCheckoutBlocked {
			consultationPackageError(w, r, nil)
			return
		}
		writeJSON(w, 200, result)
	})
	mux.HandleFunc("POST "+path, func(w http.ResponseWriter, r *http.Request) {
		actor, ok := consultationPackageIdentity(w, r, sessions, sessionErr, false)
		if !ok {
			return
		}
		owner, ok := store.(consultationPackageOwnerStore)
		if !ok {
			consultationPackageError(w, r, nil)
			return
		}
		var input commerce.ConsultationPackageTermsInput
		if decodeLiveJSON(w, r, &input) != nil {
			consultationPackageError(w, r, commerce.ErrConsultationPackageInvalid)
			return
		}
		result, err := owner.ConfigureConsultationPackage(r.Context(), actor, r.PathValue("organizationID"), r.PathValue("productID"), r.Header.Get("Idempotency-Key"), input)
		if err != nil {
			consultationPackageError(w, r, err)
			return
		}
		if result.ProductID != r.PathValue("productID") {
			consultationPackageError(w, r, nil)
			return
		}
		writeJSON(w, 201, result)
	})
}
func registerConsultationPackagePreparation(mux *http.ServeMux, store clientPersonalStore, sessions *clientSessionManager, sessionErr error) {
	const path = "/v1/client/personal/consultation-packages"
	mux.HandleFunc("GET "+path, func(w http.ResponseWriter, r *http.Request) {
		actor, ok := consultationPackageIdentity(w, r, sessions, sessionErr, false)
		if !ok {
			return
		}
		owner, ok := store.(consultationPackageClientStore)
		if !ok {
			consultationPackageError(w, r, nil)
			return
		}
		query := r.URL.Query()
		for k, v := range query {
			if (k != "offer_cursor" && k != "preparation_cursor") || len(v) != 1 || v[0] == "" {
				consultationPackageError(w, r, commerce.ErrConsultationPackageInvalid)
				return
			}
		}
		result, err := owner.ReadConsultationPackages(r.Context(), actor, query.Get("offer_cursor"), query.Get("preparation_cursor"))
		if err != nil {
			consultationPackageError(w, r, err)
			return
		}
		if result.IdentityID != actor || result.CheckoutState != commerce.ConsultationPackageCheckoutBlocked {
			consultationPackageError(w, r, nil)
			return
		}
		for _, p := range append(append([]commerce.ConsultationPackagePreparation{}, result.Preparations...), result.CurrentPreparations...) {
			if !validConsultationPackagePreparation(p, actor) {
				consultationPackageError(w, r, nil)
				return
			}
		}
		writeJSON(w, 200, result)
	})
	mux.HandleFunc("POST "+path+"/{productID}/preparation", func(w http.ResponseWriter, r *http.Request) {
		actor, ok := consultationPackageIdentity(w, r, sessions, sessionErr, false)
		if !ok {
			return
		}
		owner, ok := store.(consultationPackageClientStore)
		if !ok {
			consultationPackageError(w, r, nil)
			return
		}
		var input struct {
			TermsID string `json:"terms_id"`
		}
		if decodeLiveJSON(w, r, &input) != nil {
			consultationPackageError(w, r, commerce.ErrConsultationPackageInvalid)
			return
		}
		result, err := owner.PrepareConsultationPackage(r.Context(), actor, r.PathValue("productID"), input.TermsID, r.Header.Get("Idempotency-Key"))
		if err != nil {
			consultationPackageError(w, r, err)
			return
		}
		if !validConsultationPackagePreparation(result, actor) || result.Terms.ProductID != r.PathValue("productID") || result.Terms.ID != input.TermsID {
			consultationPackageError(w, r, nil)
			return
		}
		writeJSON(w, 201, result)
	})
	mux.HandleFunc("DELETE "+path+"/preparations/{preparationID}", func(w http.ResponseWriter, r *http.Request) {
		actor, ok := consultationPackageIdentity(w, r, sessions, sessionErr, false)
		if !ok {
			return
		}
		owner, ok := store.(consultationPackageClientStore)
		if !ok {
			consultationPackageError(w, r, nil)
			return
		}
		result, err := owner.CancelConsultationPackagePreparation(r.Context(), actor, r.PathValue("preparationID"))
		if err != nil {
			consultationPackageError(w, r, err)
			return
		}
		if !validConsultationPackagePreparation(result, actor) || result.ID != r.PathValue("preparationID") {
			consultationPackageError(w, r, nil)
			return
		}
		writeJSON(w, 200, result)
	})
}
func validConsultationPackagePreparation(result commerce.ConsultationPackagePreparation, actor string) bool {
	return result.BuyerIdentityID == actor && result.CheckoutState == commerce.ConsultationPackageCheckoutBlocked && !result.OrderCreated && !result.ServiceAccess
}
