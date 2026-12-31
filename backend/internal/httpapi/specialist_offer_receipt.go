package httpapi

import (
	"encoding/json"
	"io"
	"net/http"
	"net/url"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/specialist"
)

type specialistOfferReceiptOwner interface {
	CreateBookableOfferWithRequest(string, string, string, int64, string) (specialist.BookableOffer, error)
	ReadBookableOfferRequest(string, string) (specialist.BookableOffer, error)
	ReadBookableOffer(string, string) (specialist.BookableOffer, error)
}

func registerSpecialistOfferReceipt(mux *http.ServeMux, store specialist.OfferStore, sessions *clientSessionManager, configErr error) {
	handler := func(mode string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			actor, valid := specialistScheduleIdentity(w, r, sessions, configErr)
			if !valid {
				return
			}
			if r.Header.Get("X-Specialist-Schedule-Identity") != actor {
				writeBookableSupplyFailure(w, r, specialist.ErrOfferNotAuthorized)
				return
			}
			owner, ok := store.(specialistOfferReceiptOwner)
			if !ok {
				writeSpecialistError(w, r, http.StatusServiceUnavailable, "SPECIALIST_OFFER_UNAVAILABLE", "Точное сохранение предложения недоступно.")
				return
			}
			var item specialist.BookableOffer
			var err error
			status := http.StatusOK
			q, e := url.ParseQuery(r.URL.RawQuery)
			if e != nil {
				writeBookableSupplyFailure(w, r, specialist.ErrOfferInvalid)
				return
			}
			id := r.PathValue("id")
			if id != "" && !academyUUID(id) {
				writeBookableSupplyFailure(w, r, specialist.ErrOfferInvalid)
				return
			}
			switch mode {
			case "create":
				if len(q) != 0 || !academyUUID(r.Header.Get("Idempotency-Key")) {
					writeBookableSupplyFailure(w, r, specialist.ErrOfferInvalid)
					return
				}
				var body struct {
					ProductID  string `json:"product_id"`
					TopicID    string `json:"topic_id"`
					PriceMinor int64  `json:"price_minor"`
				}
				dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
				dec.DisallowUnknownFields()
				if dec.Decode(&body) != nil || dec.Decode(new(any)) != io.EOF || !academyUUID(body.ProductID) {
					writeBookableSupplyFailure(w, r, specialist.ErrOfferInvalid)
					return
				}
				item, err = owner.CreateBookableOfferWithRequest(actor, body.ProductID, body.TopicID, body.PriceMinor, r.Header.Get("Idempotency-Key"))
				status = http.StatusCreated
			case "request":
				key := q.Get("request_id")
				if len(q) != 1 || len(q["request_id"]) != 1 || !academyUUID(key) {
					writeBookableSupplyFailure(w, r, specialist.ErrOfferInvalid)
					return
				}
				item, err = owner.ReadBookableOfferRequest(actor, key)
			case "offer":
				if len(q) != 0 {
					writeBookableSupplyFailure(w, r, specialist.ErrOfferInvalid)
					return
				}
				item, err = owner.ReadBookableOffer(actor, id)
			case "pause":
				if len(q) != 0 {
					writeBookableSupplyFailure(w, r, specialist.ErrOfferInvalid)
					return
				}
				var body struct{}
				dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
				dec.DisallowUnknownFields()
				if dec.Decode(&body) != nil || dec.Decode(new(any)) != io.EOF {
					writeBookableSupplyFailure(w, r, specialist.ErrOfferInvalid)
					return
				}
				_, err = owner.ReadBookableOffer(actor, id)
				if err == nil {
					item, err = store.PauseBookableOffer(actor, id)
				}
			}
			if err != nil {
				writeBookableSupplyFailure(w, r, err)
				return
			}
			w.Header().Set("Cache-Control", "private, no-store")
			result := map[string]any{"identity_id": actor, "offer": item}
			if mode == "create" {
				result["request_id"] = r.Header.Get("Idempotency-Key")
			} else if mode == "request" {
				result["request_id"] = q.Get("request_id")
			}
			writeJSON(w, status, result)
		}
	}
	mux.HandleFunc("POST /v1/specialist/offers/confirmed-owner", handler("create"))
	mux.HandleFunc("GET /v1/specialist/offers/confirmed-owner", handler("request"))
	mux.HandleFunc("GET /v1/specialist/offers/{id}/confirmed-owner", handler("offer"))
	mux.HandleFunc("POST /v1/specialist/offers/{id}/pause/confirmed-owner", handler("pause"))
}
