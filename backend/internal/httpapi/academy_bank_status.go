package httpapi

import (
	"net/http"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/academy"
)

// Signed buyer readback from canonical persisted Commerce, never from a
// redirect query, payment cookie, or unsigned provider status parameter.
func registerAcademyBankOrderStatus(mux *http.ServeMux, store academyStore,
	sessions *clientSessionManager, sessionErr error) {
	mux.HandleFunc("GET /v1/academy/courses/{courseID}/checkout/status", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		buyer, ok := academyIdentity(w, r, sessions, sessionErr)
		if !ok {
			return
		}
		if expected := r.Header.Get("X-Checkout-Identity"); expected != "" && expected != buyer {
			academyHTTPError(w, r, academy.ErrDenied)
			return
		}
		courseID := r.PathValue("courseID")
		key := r.Header.Get("Idempotency-Key")
		_, valid := academyBuyerCheckoutKey(r.Header)
		if (key != "" && !valid) || !academyUUID(courseID) {
			academyHTTPError(w, r, academy.ErrInvalid)
			return
		}
		reader, ok := store.(interface {
			AcademyRecoverBankOrderStatus(string, string, string) (academy.BankOrderStatus, error)
		})
		if !ok {
			academyHTTPError(w, r, academy.ErrUnavailable)
			return
		}
		status, err := reader.AcademyRecoverBankOrderStatus(buyer, courseID, key)
		if err != nil {
			academyHTTPError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, status)
	})
	mux.HandleFunc("GET /v1/academy/bank/orders", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		buyer, ok := academyIdentity(w, r, sessions, sessionErr)
		if !ok {
			return
		}
		if expected := r.Header.Get("X-Checkout-Identity"); expected != "" && expected != buyer {
			academyHTTPError(w, r, academy.ErrDenied)
			return
		}
		cursor := r.URL.Query().Get("cursor")
		if cursor != "" && !academyUUID(cursor) {
			academyHTTPError(w, r, academy.ErrInvalid)
			return
		}
		reader, ok := store.(interface {
			AcademyBankOrderHistory(string, string) (academy.BankOrderHistory, error)
		})
		if !ok {
			academyHTTPError(w, r, academy.ErrUnavailable)
			return
		}
		result, err := reader.AcademyBankOrderHistory(buyer, cursor)
		if err != nil {
			academyHTTPError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, result)
	})
	mux.HandleFunc("GET /v1/academy/bank/orders/{orderID}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		buyer, ok := academyIdentity(w, r, sessions, sessionErr)
		if !ok {
			return
		}
		if expected := r.Header.Get("X-Checkout-Identity"); expected != "" && expected != buyer {
			academyHTTPError(w, r, academy.ErrDenied)
			return
		}
		orderID := r.PathValue("orderID")
		if !academyUUID(orderID) {
			academyHTTPError(w, r, academy.ErrInvalid)
			return
		}
		reader, ok := store.(interface {
			AcademyReadBankOrderStatus(string, string) (academy.BankOrderStatus, error)
		})
		if !ok {
			academyHTTPError(w, r, academy.ErrUnavailable)
			return
		}
		status, err := reader.AcademyReadBankOrderStatus(buyer, orderID)
		if err != nil {
			academyHTTPError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, status)
	})
}
