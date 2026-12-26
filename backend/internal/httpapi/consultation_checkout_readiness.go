package httpapi

import (
	"context"
	"net/http"
	"net/url"
	"strconv"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/specialist"
)

type consultationCheckoutReadinessReader interface {
	ReadConsultationCheckoutReadiness(context.Context, string, string, int) (specialist.ConsultationCheckoutReadiness, error)
	ReadAdminConsultationCheckoutReadiness(context.Context, string, string, int) (specialist.ConsultationCheckoutReadiness, error)
}

func registerConsultationCheckoutReadiness(mux *http.ServeMux, store specialist.Store, sessions *clientSessionManager, sessionErr error) {
	for _, admin := range []bool{false, true} {
		admin := admin
		path := "GET /v1/specialist/offers/readiness"
		if admin {
			path = "GET /v1/admin/consultation-checkout-readiness"
		}
		mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "private, no-store")
			actor, ok := trustedClientIdentity(w, r, sessions, sessionErr, "")
			if !ok {
				return
			}
			if expected := r.Header.Get("X-Specialist-Identity"); expected != "" && expected != actor {
				writeBookableSupplyFailure(w, r, specialist.ErrOfferNotAuthorized)
				return
			}
			reader, ok := store.(consultationCheckoutReadinessReader)
			if !ok {
				writeSpecialistError(w, r, 503, "SPECIALIST_READINESS_UNAVAILABLE", "Готовность платежей пока не подтверждена.")
				return
			}
			p, err := url.ParseQuery(r.URL.RawQuery)
			if err != nil {
				writeBookableSupplyFailure(w, r, specialist.ErrOfferInvalid)
				return
			}
			for key := range p {
				if key != "limit" && key != "after" {
					writeBookableSupplyFailure(w, r, specialist.ErrOfferInvalid)
					return
				}
			}
			limit := 20
			if p.Get("limit") != "" {
				limit, err = strconv.Atoi(p.Get("limit"))
			}
			if err != nil || limit < 1 || limit > 50 || len(p["limit"]) > 1 || len(p["after"]) > 1 {
				writeBookableSupplyFailure(w, r, specialist.ErrOfferInvalid)
				return
			}
			var out specialist.ConsultationCheckoutReadiness
			if admin {
				out, err = reader.ReadAdminConsultationCheckoutReadiness(r.Context(), actor, p.Get("after"), limit)
			} else {
				out, err = reader.ReadConsultationCheckoutReadiness(r.Context(), actor, p.Get("after"), limit)
			}
			if err != nil {
				writeBookableSupplyFailure(w, r, err)
				return
			}
			if out.IdentityID != actor {
				writeSpecialistError(w, r, 503, "SPECIALIST_READINESS_UNAVAILABLE", "Готовность платежей пока не подтверждена.")
				return
			}
			current, ok := trustedClientIdentity(w, r, sessions, sessionErr, "")
			if !ok {
				return
			}
			if current != actor {
				writeBookableSupplyFailure(w, r, specialist.ErrOfferNotAuthorized)
				return
			}
			writeJSON(w, http.StatusOK, out)
		})
	}
}
