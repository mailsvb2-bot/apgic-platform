package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/connector"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/demand"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/privacy"
)

type errorEnvelope struct {
	Code              string   `json:"code"`
	MessageSafe       string   `json:"message_safe"`
	CorrelationID     string   `json:"correlation_id"`
	Retryable         bool     `json:"retryable"`
	PolicyReasonCodes []string `json:"policy_reason_codes,omitempty"`
}

type createIntentRequest struct {
	FreeText string `json:"free_text"`
}

type confirmIntentRequest struct {
	Topics  []string          `json:"topics"`
	Goals   []string          `json:"goals"`
	Context map[string]string `json:"context"`
}

type holdRequest struct {
	HelpIntentID     string `json:"help_intent_id"`
	SlotID           string `json:"slot_id"`
	ClientIdentityID string `json:"client_identity_id"`
}

type checkoutRequest struct {
	HoldID           string `json:"hold_id"`
	ClientIdentityID string `json:"client_identity_id"`
	MethodCode       string `json:"method_code"`
	AmountMinor      int64  `json:"amount_minor"`
	Currency         string `json:"currency"`
	ExpectedOrderID  string `json:"expected_order_id"`
}

type providerEventRequest struct {
	ProviderID      string `json:"provider_id"`
	ProviderEventID string `json:"provider_event_id"`
	OrderID         string `json:"order_id"`
	AmountMinor     int64  `json:"amount_minor"`
	Currency        string `json:"currency"`
	Outcome         string `json:"outcome"`
}

type cancellationRequest struct {
	OrderID    string `json:"order_id"`
	ReasonCode string `json:"reason_code"`
}

func registerDemand(
	mux *http.ServeMux,
	service *demand.Service,
	consents privacy.ConsentStore,
	consentPolicies map[string]privacy.ConsentPolicy,
	sessions *clientSessionManager,
	sessionConfigErr error,
	allowConformanceProviderEvents bool,
	providerWebhookKeys connector.WebhookPublicKeyResolver,
	now func() time.Time,
	blockSyntheticAccountDeletion bool,
) {
	registerWaitlist(mux, service, sessions, sessionConfigErr)
	mux.HandleFunc("POST /v1/help-intents", func(w http.ResponseWriter, r *http.Request) {
		if service == nil {
			writeDemandError(w, r, http.StatusServiceUnavailable, "DEMAND_CATALOG_UNAVAILABLE", "Каталог спроса не подключён.", false, nil)
			return
		}
		var body createIntentRequest
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeDemandError(w, r, http.StatusBadRequest, "HELP_INTENT_INVALID", "Запрос не удалось прочитать.", false, nil)
			return
		}
		if sessionConfigErr != nil {
			writeDemandError(w, r, http.StatusServiceUnavailable, "CLIENT_SESSION_UNAVAILABLE", "Сессия клиента недоступна.", false, nil)
			return
		}
		if sessions == nil {
			intent, err := service.CreateIntent(body.FreeText)
			if err != nil {
				writeDemandFailure(w, r, err)
				return
			}
			writeJSON(w, http.StatusCreated, intent)
			return
		}
		identityID, sessionCookie, err := sessions.identityForCreate(r)
		if err != nil {
			writeDemandError(w, r, http.StatusUnauthorized, "CLIENT_SESSION_INVALID", "Сессия клиента недействительна.", false, nil)
			return
		}
		intent, err := service.CreateIntentForIdentity(identityID, body.FreeText)
		if err != nil {
			writeDemandFailure(w, r, err)
			return
		}
		if sessionCookie != nil {
			http.SetCookie(w, sessionCookie)
		}
		writeJSON(w, http.StatusCreated, intent)
	})

	mux.HandleFunc("POST /v1/help-intents/{id}/confirm", func(w http.ResponseWriter, r *http.Request) {
		if service == nil {
			writeDemandError(w, r, http.StatusServiceUnavailable, "DEMAND_CATALOG_UNAVAILABLE", "Каталог спроса не подключён.", false, nil)
			return
		}
		var body confirmIntentRequest
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeDemandError(w, r, http.StatusBadRequest, "HELP_INTENT_INVALID", "Подтверждение не удалось прочитать.", false, nil)
			return
		}
		clientIdentityID, ok := trustedClientIdentity(w, r, sessions, sessionConfigErr, "")
		if !ok {
			return
		}
		if err := service.RequireIntentOwner(r.PathValue("id"), clientIdentityID); err != nil {
			writeDemandFailure(w, r, err)
			return
		}
		intent, err := service.ConfirmIntent(r.PathValue("id"), body.Topics, body.Goals, body.Context)
		if err != nil {
			writeDemandFailure(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, intent)
	})

	mux.HandleFunc("GET /v1/search", func(w http.ResponseWriter, r *http.Request) {
		if service == nil {
			writeDemandError(w, r, http.StatusServiceUnavailable, "DEMAND_CATALOG_UNAVAILABLE", "Каталог спроса не подключён.", false, nil)
			return
		}
		view, err := service.Search(r.URL.Query().Get("topic"))
		if err != nil {
			writeDemandFailure(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, view)
	})

	mux.HandleFunc("POST /v1/search/rebuild", func(w http.ResponseWriter, r *http.Request) {
		// Mutation of the search projection is an isolated conformance-only
		// diagnostic. Public clients must never remove listings or force
		// expensive rebuilds against live PostgreSQL supply.
		if !allowConformanceProviderEvents {
			writeDemandError(w, r, http.StatusForbidden, "SEARCH_CONFORMANCE_ONLY",
				"Управление тестовым поисковым индексом недоступно.", false, nil)
			return
		}
		if service == nil {
			writeDemandError(w, r, http.StatusServiceUnavailable, "DEMAND_CATALOG_UNAVAILABLE", "Каталог спроса не подключён.", false, nil)
			return
		}
		var body struct {
			Topic string `json:"topic"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeDemandError(w, r, http.StatusBadRequest, "SEARCH_INVALID", "Запрос поиска не удалось прочитать.", false, nil)
			return
		}
		view, err := service.RebuildSearch(body.Topic)
		if err != nil {
			writeDemandFailure(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, view)
	})

	mux.HandleFunc("POST /v1/search/stale", func(w http.ResponseWriter, r *http.Request) {
		// Mutation of the search projection is an isolated conformance-only
		// diagnostic. Public clients must never remove listings or force
		// expensive rebuilds against live PostgreSQL supply.
		if !allowConformanceProviderEvents {
			writeDemandError(w, r, http.StatusForbidden, "SEARCH_CONFORMANCE_ONLY",
				"Управление тестовым поисковым индексом недоступно.", false, nil)
			return
		}
		if service == nil {
			writeDemandError(w, r, http.StatusServiceUnavailable, "DEMAND_CATALOG_UNAVAILABLE", "Каталог спроса не подключён.", false, nil)
			return
		}
		var body struct {
			Topic        string `json:"topic"`
			SpecialistID string `json:"specialist_id"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeDemandError(w, r, http.StatusBadRequest, "SEARCH_INVALID", "Запрос поиска не удалось прочитать.", false, nil)
			return
		}
		view, err := service.MarkSearchStale(body.Topic, body.SpecialistID)
		if err != nil {
			writeDemandFailure(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, view)
	})

	mux.HandleFunc("GET /v1/help-intents/{id}/matches", func(w http.ResponseWriter, r *http.Request) {
		if service == nil {
			writeDemandError(w, r, http.StatusServiceUnavailable, "DEMAND_CATALOG_UNAVAILABLE", "Каталог спроса не подключён.", false, nil)
			return
		}
		clientIdentityID, ok := trustedClientIdentity(w, r, sessions, sessionConfigErr, "")
		if !ok {
			return
		}
		if err := service.RequireIntentOwner(r.PathValue("id"), clientIdentityID); err != nil {
			writeDemandFailure(w, r, err)
			return
		}
		cards, topic, err := service.Matches(r.PathValue("id"), r.URL.Query().Get("topic"))
		if err != nil {
			writeDemandFailure(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"topic":                  topic,
			"ranking_policy_version": demand.RankingVersion,
			"catalog_mode":           service.CatalogMode(),
			"matches":                cards,
		})
	})

	mux.HandleFunc("GET /v1/specialists/{id}/slots", func(w http.ResponseWriter, r *http.Request) {
		if service == nil {
			writeDemandError(w, r, http.StatusServiceUnavailable, "DEMAND_CATALOG_UNAVAILABLE", "Каталог спроса не подключён.", false, nil)
			return
		}
		slots, err := service.SlotsForOffer(r.PathValue("id"), r.URL.Query().Get("offer_id"))
		if err != nil {
			writeDemandFailure(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"specialist_id": r.PathValue("id"),
			"slots":         slots,
		})
	})

	mux.HandleFunc("POST /v1/slot-holds", func(w http.ResponseWriter, r *http.Request) {
		if service == nil {
			writeDemandError(w, r, http.StatusServiceUnavailable, "DEMAND_CATALOG_UNAVAILABLE", "Каталог спроса не подключён.", false, nil)
			return
		}
		var body holdRequest
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeDemandError(w, r, http.StatusBadRequest, "BOOK_HOLD_INVALID", "Запрос удержания не удалось прочитать.", false, nil)
			return
		}
		clientIdentityID, ok := trustedClientIdentity(w, r, sessions, sessionConfigErr, body.ClientIdentityID)
		if !ok {
			return
		}
		hold, err := service.AcquireHold(body.HelpIntentID, body.SlotID, clientIdentityID)
		if err != nil {
			writeDemandFailure(w, r, err)
			return
		}
		writeJSON(w, http.StatusCreated, hold)
	})

	mux.HandleFunc("POST /v1/slot-holds/confirmed-request", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		if service == nil {
			writeDemandFailure(w, r, demand.ErrSpecialistSupplyUnavailable)
			return
		}
		identity, ok := trustedClientIdentity(w, r, sessions, sessionConfigErr, "")
		if !ok {
			return
		}
		if len(r.Header.Values("X-Booking-Identity")) != 1 || r.Header.Get("X-Booking-Identity") != identity ||
			!liveMutationAllowed(r) || r.Header.Get("Sec-Fetch-Site") == "cross-site" || (r.Header.Get("Sec-Fetch-Site") != "" && r.Header.Get("Origin") == "") {
			writeDemandFailure(w, r, demand.ErrBookingIdentityMismatch)
			return
		}
		var selection demand.ExactHoldSelection
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
		dec.DisallowUnknownFields()
		var trailing any
		if dec.Decode(&selection) != nil || dec.Decode(&trailing) != io.EOF || r.URL.RawQuery != "" || !demand.ValidExactHoldSelection(selection) {
			writeDemandError(w, r, 400, "BOOK_HOLD_INVALID", "Проверьте выбранное время и предложение.", false, nil)
			return
		}
		receipt, err := service.AcquireExactLiveHold(r.Context(), identity, selection)
		if err != nil {
			writeDemandFailure(w, r, err)
			return
		}
		writeJSON(w, http.StatusCreated, receipt)
	})
	mux.HandleFunc("GET /v1/slot-holds/confirmed-request", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		if service == nil {
			writeDemandFailure(w, r, demand.ErrSpecialistSupplyUnavailable)
			return
		}
		identity, ok := trustedClientIdentity(w, r, sessions, sessionConfigErr, "")
		if !ok {
			return
		}
		if len(r.Header.Values("X-Booking-Identity")) != 1 || r.Header.Get("X-Booking-Identity") != identity {
			writeDemandFailure(w, r, demand.ErrBookingIdentityMismatch)
			return
		}
		q, err := url.ParseQuery(r.URL.RawQuery)
		selection := demand.ExactHoldSelection{HelpIntentID: q.Get("help_intent_id"), SlotID: q.Get("slot_id"), OfferID: q.Get("offer_id")}
		if err != nil || len(q) != 3 || len(q["help_intent_id"]) != 1 || len(q["slot_id"]) != 1 || len(q["offer_id"]) != 1 || !demand.ValidExactHoldSelection(selection) {
			writeDemandError(w, r, 400, "BOOK_HOLD_INVALID", "Проверьте выбранное время и предложение.", false, nil)
			return
		}
		receipt, err := service.ReadExactLiveHold(r.Context(), identity, selection)
		if err != nil {
			writeDemandFailure(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, receipt)
	})

	mux.HandleFunc("GET /v1/slot-holds/{id}", func(w http.ResponseWriter, r *http.Request) {
		if service == nil {
			writeDemandError(w, r, http.StatusServiceUnavailable, "DEMAND_CATALOG_UNAVAILABLE", "Каталог спроса не подключён.", false, nil)
			return
		}
		clientIdentityID, ok := trustedClientIdentity(w, r, sessions, sessionConfigErr, "")
		if !ok {
			return
		}
		hold, err := service.HoldStatus(r.PathValue("id"), clientIdentityID)
		if err != nil {
			writeDemandFailure(w, r, err)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, http.StatusOK, hold)
	})

	mux.HandleFunc("GET /v1/slot-holds/{id}/checkout-options", func(w http.ResponseWriter, r *http.Request) {
		if service == nil {
			writeDemandError(w, r, http.StatusServiceUnavailable, "DEMAND_CATALOG_UNAVAILABLE", "Каталог спроса не подключён.", false, nil)
			return
		}
		clientIdentityID, ok := trustedClientIdentity(w, r, sessions, sessionConfigErr, r.URL.Query().Get("client_identity_id"))
		if !ok {
			return
		}
		if service.CatalogMode() == demand.CatalogModeLive {
			options, err := service.LiveCheckoutOptions(r.Context(), r.PathValue("id"), clientIdentityID)
			if err != nil {
				writeDemandFailure(w, r, err)
				return
			}
			w.Header().Set("Cache-Control", "no-store")
			writeJSON(w, http.StatusOK, map[string]any{"hold_id": r.PathValue("id"), "apgic_accepts_funds": false, "options": options})
			return
		}
		if !allowConformanceProviderEvents {
			writeDemandError(w, r, http.StatusServiceUnavailable, "PAYMENT_PROVIDER_UNAVAILABLE", "Внешний исполнитель оплаты пока не подключён.", false, nil)
			return
		}
		options, err := service.CheckoutOptions(r.PathValue("id"), clientIdentityID)
		if err != nil {
			writeDemandFailure(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"hold_id":             r.PathValue("id"),
			"apgic_accepts_funds": false,
			"options":             options,
		})
	})

	mux.HandleFunc("POST /v1/checkout-instructions", func(w http.ResponseWriter, r *http.Request) {
		if service == nil {
			writeDemandError(w, r, http.StatusServiceUnavailable, "DEMAND_CATALOG_UNAVAILABLE", "Каталог спроса не подключён.", false, nil)
			return
		}
		var body checkoutRequest
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeDemandError(w, r, http.StatusBadRequest, "CHECKOUT_INVALID", "Поручение на оплату не удалось прочитать.", false, nil)
			return
		}
		clientIdentityID, ok := trustedClientIdentity(w, r, sessions, sessionConfigErr, body.ClientIdentityID)
		if !ok {
			return
		}
		if service.CatalogMode() == demand.CatalogModeLive {
			instruction, err := service.StartLiveCheckout(r.Context(), body.HoldID, clientIdentityID, body.MethodCode, body.AmountMinor, body.Currency, body.ExpectedOrderID)
			if err != nil {
				writeDemandFailure(w, r, err)
				return
			}
			w.Header().Set("Cache-Control", "no-store")
			writeJSON(w, http.StatusCreated, instruction)
			return
		}
		if !allowConformanceProviderEvents {
			writeDemandError(w, r, http.StatusServiceUnavailable, "PAYMENT_PROVIDER_UNAVAILABLE", "Внешний исполнитель оплаты пока не подключён.", false, nil)
			return
		}
		if body.ExpectedOrderID != "" {
			writeDemandFailure(w, r, demand.ErrEvidenceMismatch)
			return
		}
		instruction, err := service.CreateCheckout(body.HoldID, clientIdentityID, body.MethodCode)
		if err != nil {
			writeDemandFailure(w, r, err)
			return
		}
		writeJSON(w, http.StatusCreated, instruction)
	})

	mux.HandleFunc("POST /v1/provider-webhooks", func(w http.ResponseWriter, r *http.Request) {
		// Production payment evidence is accepted only through the signed connector
		// webhook boundary. A browser/client cannot manufacture this signature.
		if service == nil {
			writeDemandError(w, r, http.StatusServiceUnavailable, "DEMAND_CATALOG_UNAVAILABLE", "Каталог спроса не подключён.", false, nil)
			return
		}
		var envelope connector.WebhookEnvelope
		decoder := json.NewDecoder(r.Body)
		if err := decoder.Decode(&envelope); err != nil {
			writeDemandError(w, r, http.StatusUnauthorized, "PROVIDER_WEBHOOK_UNVERIFIED", "Сообщение внешнего исполнителя не подтверждено.", false, nil)
			return
		}
		// Reject additional JSON documents and garbage before processing a signed
		// provider event. One HTTP request represents exactly one envelope.
		var trailing json.RawMessage
		if err := decoder.Decode(&trailing); err != io.EOF {
			writeDemandError(w, r, http.StatusUnauthorized, "PROVIDER_WEBHOOK_UNVERIFIED", "Сообщение внешнего исполнителя не подтверждено.", false, nil)
			return
		}
		if err := connector.VerifyWebhook(envelope, providerWebhookKeys); err != nil {
			writeDemandError(w, r, http.StatusUnauthorized, "PROVIDER_WEBHOOK_UNVERIFIED", "Сообщение внешнего исполнителя не подтверждено.", false, nil)
			return
		}
		var body providerEventRequest
		if err := json.Unmarshal(envelope.Payload, &body); err != nil {
			writeDemandError(w, r, http.StatusBadRequest, "EVIDENCE_INVALID", "Сообщение провайдера не удалось прочитать.", false, nil)
			return
		}
		if strings.TrimSpace(body.ProviderEventID) == "" ||
			body.ProviderEventID != envelope.ExternalEventID ||
			envelope.StreamID != "payment/"+body.OrderID {
			writeDemandError(w, r, http.StatusBadRequest, "EVIDENCE_TRANSPORT_MISMATCH", "Идентификаторы платёжного доказательства не совпадают.", false, nil)
			return
		}
		// A valid signature from one configured connector must never authorize
		// capture on behalf of another payment provider. In this payment
		// boundary the signed connector identity is the canonical provider ID.
		// Do not fall back to a caller-supplied alias or unsigned lookup.
		if strings.TrimSpace(body.ProviderID) == "" || body.ProviderID != envelope.ConnectorInstanceID {
			writeDemandError(w, r, http.StatusUnauthorized, "PROVIDER_WEBHOOK_PROVIDER_MISMATCH", "Провайдер платёжного доказательства не подтверждён.", false, nil)
			return
		}
		evidence, err := service.ApplyProviderEvent(demand.ProviderEvent{
			ProviderID:      body.ProviderID,
			ProviderEventID: body.ProviderEventID,
			OrderID:         body.OrderID,
			AmountMinor:     body.AmountMinor,
			Currency:        body.Currency,
			Outcome:         body.Outcome,
		})
		if err != nil {
			writeDemandFailure(w, r, err)
			return
		}
		status := http.StatusCreated
		if evidence.Idempotent {
			status = http.StatusOK
		}
		writeJSON(w, status, evidence)
	})

	mux.HandleFunc("POST /v1/provider-events", func(w http.ResponseWriter, r *http.Request) {
		// This endpoint exists only for isolated R0 conformance runs.
		// Browser-originated evidence is never a trusted PSP payment confirmation.
		if !allowConformanceProviderEvents {
			writeDemandError(w, r, http.StatusForbidden, "PROVIDER_EVIDENCE_UNVERIFIED", "Подтверждение оплаты принимается только от проверенного внешнего исполнителя.", false, nil)
			return
		}
		if service == nil {
			writeDemandError(w, r, http.StatusServiceUnavailable, "DEMAND_CATALOG_UNAVAILABLE", "Каталог спроса не подключён.", false, nil)
			return
		}
		var body providerEventRequest
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeDemandError(w, r, http.StatusBadRequest, "EVIDENCE_INVALID", "Сообщение провайдера не удалось прочитать.", false, nil)
			return
		}
		evidence, err := service.ApplyProviderEvent(demand.ProviderEvent{
			ProviderID:      body.ProviderID,
			ProviderEventID: body.ProviderEventID,
			OrderID:         body.OrderID,
			AmountMinor:     body.AmountMinor,
			Currency:        body.Currency,
			Outcome:         body.Outcome,
		})
		if err != nil {
			writeDemandFailure(w, r, err)
			return
		}
		status := http.StatusCreated
		if evidence.Idempotent {
			status = http.StatusOK
		}
		writeJSON(w, status, evidence)
	})

	// No client-supplied identity or cached UI state is trusted here.
	mux.HandleFunc("GET /v1/orders/{id}", func(w http.ResponseWriter, r *http.Request) {
		if service == nil {
			writeDemandError(w, r, http.StatusServiceUnavailable, "DEMAND_CATALOG_UNAVAILABLE", "Каталог недоступен.", true, nil)
			return
		}
		identityID, ok := trustedClientIdentity(w, r, sessions, sessionConfigErr, "")
		if !ok || strings.TrimSpace(identityID) == "" {
			if ok {
				writeDemandError(w, r, http.StatusUnauthorized, "CLIENT_SESSION_REQUIRED", "Требуется сессия клиента.", false, nil)
			}
			return
		}
		status, err := service.ReadOrderStatus(r.PathValue("id"), identityID)
		if err != nil {
			if errors.Is(err, demand.ErrOrderNotFound) {
				writeDemandFailure(w, r, err)
			} else {
				writeDemandError(w, r, http.StatusServiceUnavailable, "ORDER_STATUS_UNAVAILABLE", "Не удалось проверить финансовое состояние заказа.", true, nil)
			}
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, http.StatusOK, status)
	})

	// Booking deep-links recover the owner-scoped financial state without
	// trusting a saved checkout/order ID in the browser.
	mux.HandleFunc("GET /v1/bookings/{id}/order", func(w http.ResponseWriter, r *http.Request) {
		if service == nil {
			writeDemandError(w, r, http.StatusServiceUnavailable, "DEMAND_CATALOG_UNAVAILABLE", "Каталог недоступен.", true, nil)
			return
		}
		identityID, ok := trustedClientIdentity(w, r, sessions, sessionConfigErr, "")
		if !ok || strings.TrimSpace(identityID) == "" {
			if ok {
				writeDemandError(w, r, http.StatusUnauthorized, "CLIENT_SESSION_REQUIRED", "Требуется сессия клиента.", false, nil)
			}
			return
		}
		status, err := service.ReadOrderForBooking(r.PathValue("id"), identityID)
		if err != nil {
			if errors.Is(err, demand.ErrOrderNotFound) {
				writeDemandFailure(w, r, err)
			} else {
				writeDemandError(w, r, http.StatusServiceUnavailable, "ORDER_STATUS_UNAVAILABLE", "Не удалось проверить состояние оплаты.", true, nil)
			}
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, http.StatusOK, status)
	})

	mux.HandleFunc("GET /v1/bookings/{id}", func(w http.ResponseWriter, r *http.Request) {
		if service == nil {
			writeDemandError(w, r, http.StatusServiceUnavailable, "DEMAND_CATALOG_UNAVAILABLE", "Каталог недоступен.", true, nil)
			return
		}
		identityID, ok := trustedClientIdentity(w, r, sessions, sessionConfigErr, "")
		if !ok {
			return
		}
		status, err := service.ReadBookingStatus(r.PathValue("id"), identityID)
		if err != nil {
			if errors.Is(err, demand.ErrBookingNotFound) {
				writeDemandFailure(w, r, err)
			} else {
				// A PostgreSQL outage cannot masquerade as a missing/invalid
				// booking, and must not reuse stale browser confirmation.
				writeDemandError(w, r, http.StatusServiceUnavailable, "BOOKING_STATUS_UNAVAILABLE",
					"Не удалось проверить актуальное состояние записи.", true, nil)
			}
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, http.StatusOK, status)
	})

	mux.HandleFunc("GET /v1/bookings/{id}/fulfillment", func(w http.ResponseWriter, r *http.Request) {
		if service == nil {
			writeDemandError(w, r, http.StatusServiceUnavailable, "DEMAND_CATALOG_UNAVAILABLE", "Каталог спроса не подключён.", false, nil)
			return
		}
		clientIdentityID, ok := trustedClientIdentity(w, r, sessions, sessionConfigErr, r.URL.Query().Get("identity_id"))
		if !ok {
			return
		}
		notice, join, err := service.Fulfillment(r.PathValue("id"), clientIdentityID)
		if err != nil {
			writeDemandFailure(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"notice": notice, "join": join})
	})

	mux.HandleFunc("POST /v1/consultations/{bookingID}/presence", func(w http.ResponseWriter, r *http.Request) {
		// Provider lifecycle evidence is synthetic only in isolated conformance mode.
		// A browser must not forge participant presence, recovery, or completion.
		if !allowConformanceProviderEvents {
			writeDemandError(w, r, http.StatusForbidden, "CONSULT_PROVIDER_EVIDENCE_UNVERIFIED", "Действие требует подтверждения доверенного провайдера связи.", false, []string{"CONSULT_PROVIDER_EVIDENCE_UNVERIFIED"})
			return
		}
		if service == nil {
			writeDemandError(w, r, http.StatusServiceUnavailable, "DEMAND_CATALOG_UNAVAILABLE", "Каталог спроса не подключён.", false, nil)
			return
		}
		view, err := service.RecordSessionPresence(r.PathValue("bookingID"))
		if err != nil {
			writeDemandFailure(w, r, err)
			return
		}
		status := http.StatusCreated
		if view.Idempotent {
			status = http.StatusOK
		}
		writeJSON(w, status, view)
	})

	mux.HandleFunc("POST /v1/consultations/{bookingID}/failures", func(w http.ResponseWriter, r *http.Request) {
		// Provider lifecycle evidence is synthetic only in isolated conformance mode.
		// A browser must not forge participant presence, recovery, or completion.
		if !allowConformanceProviderEvents {
			writeDemandError(w, r, http.StatusForbidden, "CONSULT_PROVIDER_EVIDENCE_UNVERIFIED", "Действие требует подтверждения доверенного провайдера связи.", false, []string{"CONSULT_PROVIDER_EVIDENCE_UNVERIFIED"})
			return
		}
		if service == nil {
			writeDemandError(w, r, http.StatusServiceUnavailable, "DEMAND_CATALOG_UNAVAILABLE", "Каталог спроса не подключён.", false, nil)
			return
		}
		var body struct {
			Kind        string `json:"kind"`
			EvidenceRef string `json:"evidence_ref"`
			Recoverable bool   `json:"recoverable"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeDemandError(w, r, http.StatusBadRequest, "COMM_RECOVERY_INVALID", "Сообщение о сбое не удалось прочитать.", false, nil)
			return
		}
		view, err := service.ReportProviderFailure(r.PathValue("bookingID"), body.Kind, body.EvidenceRef, body.Recoverable)
		if err != nil {
			writeDemandFailure(w, r, err)
			return
		}
		status := http.StatusCreated
		if view.Idempotent {
			status = http.StatusOK
		}
		writeJSON(w, status, view)
	})

	mux.HandleFunc("POST /v1/consultations/{bookingID}/recovery", func(w http.ResponseWriter, r *http.Request) {
		// Provider lifecycle evidence is synthetic only in isolated conformance mode.
		// A browser must not forge participant presence, recovery, or completion.
		if !allowConformanceProviderEvents {
			writeDemandError(w, r, http.StatusForbidden, "CONSULT_PROVIDER_EVIDENCE_UNVERIFIED", "Действие требует подтверждения доверенного провайдера связи.", false, []string{"CONSULT_PROVIDER_EVIDENCE_UNVERIFIED"})
			return
		}
		if service == nil {
			writeDemandError(w, r, http.StatusServiceUnavailable, "DEMAND_CATALOG_UNAVAILABLE", "Каталог спроса не подключён.", false, nil)
			return
		}
		var body struct {
			EvidenceRef string `json:"evidence_ref"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeDemandError(w, r, http.StatusBadRequest, "COMM_RECOVERY_INVALID", "Сообщение о восстановлении не удалось прочитать.", false, nil)
			return
		}
		view, err := service.SucceedRecovery(r.PathValue("bookingID"), body.EvidenceRef)
		if err != nil {
			writeDemandFailure(w, r, err)
			return
		}
		status := http.StatusCreated
		if view.Idempotent {
			status = http.StatusOK
		}
		writeJSON(w, status, view)
	})

	mux.HandleFunc("POST /v1/consultations/{bookingID}/growth-export", func(w http.ResponseWriter, r *http.Request) {
		if service == nil {
			writeDemandError(w, r, http.StatusServiceUnavailable, "DEMAND_CATALOG_UNAVAILABLE", "Каталог спроса не подключён.", false, nil)
			return
		}
		clientIdentityID, ok := trustedClientIdentity(w, r, sessions, sessionConfigErr, "")
		if !ok {
			return
		}
		if err := service.RequireBookingOwner(r.PathValue("bookingID"), clientIdentityID); err != nil {
			writeDemandFailure(w, r, err)
			return
		}
		if consents == nil {
			writeDemandError(w, r, http.StatusServiceUnavailable, "CONSENT_STORE_UNAVAILABLE", "Хранилище согласий недоступно.", true, nil)
			return
		}
		policy, configured := consentPolicies[privacy.PurposeGrowthSessionProjection]
		if !configured {
			writeDemandError(w, r, http.StatusServiceUnavailable, "CONSENT_POLICY_UNAVAILABLE", "Активная политика согласия не настроена.", true, nil)
			return
		}
		scope := privacy.GrowthConsentScope(r.PathValue("bookingID"))
		record, allowed, err := consents.ActiveConsent(clientIdentityID, privacy.PurposeGrowthSessionProjection, scope, now().UTC())
		if err != nil {
			writeDemandError(w, r, http.StatusServiceUnavailable, "CONSENT_STORAGE_FAILED", "Не удалось проверить наличие согласия.", true, nil)
			return
		}
		if !allowed || !policy.Matches(record) {
			writeDemandError(w, r, http.StatusConflict, "DATA_PURPOSE_CONSENT_REQUIRED", "Для передачи данных в growth требуется отдельное действующее согласие на текущую редакцию политики.", false, []string{"DATA_PURPOSE_CONSENT_REQUIRED"})
			return
		}
		exported, err := service.ExportSessionToGrowth(r.PathValue("bookingID"), true)
		if err != nil {
			writeDemandFailure(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, exported)
	})

	mux.HandleFunc("POST /v1/consultations/{bookingID}/complete", func(w http.ResponseWriter, r *http.Request) {
		// Provider lifecycle evidence is synthetic only in isolated conformance mode.
		// A browser must not forge participant presence, recovery, or completion.
		if !allowConformanceProviderEvents {
			writeDemandError(w, r, http.StatusForbidden, "CONSULT_PROVIDER_EVIDENCE_UNVERIFIED", "Действие требует подтверждения доверенного провайдера связи.", false, []string{"CONSULT_PROVIDER_EVIDENCE_UNVERIFIED"})
			return
		}
		if service == nil {
			writeDemandError(w, r, http.StatusServiceUnavailable, "DEMAND_CATALOG_UNAVAILABLE", "Каталог спроса не подключён.", false, nil)
			return
		}
		var body struct {
			EvidenceRef string `json:"evidence_ref"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeDemandError(w, r, http.StatusBadRequest, "CONSULT_INVALID", "Завершение консультации не удалось прочитать.", false, nil)
			return
		}
		view, err := service.CompleteSession(r.PathValue("bookingID"), body.EvidenceRef)
		if err != nil {
			writeDemandFailure(w, r, err)
			return
		}
		status := http.StatusCreated
		if view.Idempotent {
			status = http.StatusOK
		}
		writeJSON(w, status, view)
	})

	mux.HandleFunc("POST /v1/account-deletions", func(w http.ResponseWriter, r *http.Request) {
		// The legacy demand.DeleteAccount path manufactures provider-erasure
		// evidence. In persistent deployments, refuse to report erasure until
		// a durable, independently verified erasure executor is implemented.
		if blockSyntheticAccountDeletion {
			writeDemandError(w, r, http.StatusServiceUnavailable, "ACCOUNT_DELETION_EVIDENCE_UNAVAILABLE", "Удаление аккаунта временно недоступно: фактическое стирание данных не подтверждено.", false, nil)
			return
		}
		if service == nil {
			writeDemandError(w, r, http.StatusServiceUnavailable, "DEMAND_CATALOG_UNAVAILABLE", "Каталог спроса не подключён.", false, nil)
			return
		}
		var body struct {
			IdentityID string `json:"identity_id"`
			Source     string `json:"source"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeDemandError(w, r, http.StatusBadRequest, "ACCOUNT_DELETION_INVALID", "Запрос удаления не удалось прочитать.", false, nil)
			return
		}
		clientIdentityID, ok := trustedClientIdentity(w, r, sessions, sessionConfigErr, body.IdentityID)
		if !ok {
			return
		}
		deletion, err := service.DeleteAccount(clientIdentityID, body.Source)
		if err != nil {
			writeDemandFailure(w, r, err)
			return
		}
		status := http.StatusCreated
		if deletion.Idempotent {
			status = http.StatusOK
		}
		writeJSON(w, status, deletion)
	})

	mux.HandleFunc("POST /v1/cancellations", func(w http.ResponseWriter, r *http.Request) {
		if service == nil {
			writeDemandError(w, r, http.StatusServiceUnavailable, "DEMAND_CATALOG_UNAVAILABLE", "Каталог спроса не подключён.", false, nil)
			return
		}
		var body cancellationRequest
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeDemandError(w, r, http.StatusBadRequest, "CANCEL_INVALID", "Запрос отмены не удалось прочитать.", false, nil)
			return
		}
		clientIdentityID, ok := trustedClientIdentity(w, r, sessions, sessionConfigErr, "")
		if !ok || strings.TrimSpace(clientIdentityID) == "" {
			if ok {
				writeDemandError(w, r, http.StatusUnauthorized, "CLIENT_SESSION_REQUIRED", "Требуется сессия клиента.", false, nil)
			}
			return
		}
		cancellation, err := service.CancelOrderForClient(body.OrderID, clientIdentityID, body.ReasonCode)
		if err != nil {
			writeDemandFailure(w, r, err)
			return
		}
		status := http.StatusCreated
		if cancellation.Idempotent {
			status = http.StatusOK
		}
		writeJSON(w, status, cancellation)
	})
}

func trustedClientIdentity(
	w http.ResponseWriter,
	r *http.Request,
	sessions *clientSessionManager,
	sessionConfigErr error,
	suppliedIdentityID string,
) (string, bool) {
	if sessionConfigErr != nil {
		writeDemandError(w, r, http.StatusServiceUnavailable, "CLIENT_SESSION_UNAVAILABLE", "Сессия клиента недоступна.", false, nil)
		return "", false
	}
	if sessions == nil {
		return suppliedIdentityID, true
	}
	identityID, err := sessions.identityFromRequest(r)
	if errors.Is(err, ErrClientSessionMissing) {
		writeDemandError(w, r, http.StatusUnauthorized, "CLIENT_SESSION_REQUIRED", "Требуется сессия клиента.", false, nil)
		return "", false
	}
	if err != nil {
		writeDemandError(w, r, http.StatusUnauthorized, "CLIENT_SESSION_INVALID", "Сессия клиента недействительна.", false, nil)
		return "", false
	}
	if supplied := strings.TrimSpace(suppliedIdentityID); supplied != "" && supplied != identityID {
		writeDemandError(w, r, http.StatusForbidden, "CLIENT_SESSION_IDENTITY_MISMATCH", "Идентификатор клиента не совпадает с доверенной сессией.", false, nil)
		return "", false
	}
	return identityID, true
}

func writeDemandFailure(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, demand.ErrTextRequired):
		writeDemandError(w, r, http.StatusBadRequest, "HELP_INTENT_TEXT_REQUIRED", "Опишите запрос своими словами.", false, nil)
	case errors.Is(err, demand.ErrSpecialistSupplyUnavailable):
		writeDemandError(w, r, http.StatusServiceUnavailable, "SPECIALIST_SUPPLY_UNAVAILABLE",
			"Актуальные данные специалистов временно недоступны. Повторите попытку.", true, nil)
	case errors.Is(err, demand.ErrTopicRequired):
		writeDemandError(w, r, http.StatusBadRequest, "HELP_INTENT_TOPIC_REQUIRED", "Выберите хотя бы одну тему.", false, nil)
	case errors.Is(err, demand.ErrTopicUnknown):
		writeDemandError(w, r, http.StatusBadRequest, "HELP_INTENT_TOPIC_UNKNOWN", "Этой темы нет в каталоге.", false, nil)
	case errors.Is(err, demand.ErrIntentNotFound), errors.Is(err, demand.ErrSpecialistNotFound), errors.Is(err, demand.ErrSlotNotFound):
		writeDemandError(w, r, http.StatusNotFound, "NOT_FOUND", "Запись не найдена.", false, nil)
	case errors.Is(err, demand.ErrNotConfirmed):
		writeDemandError(w, r, http.StatusConflict, "HELP_INTENT_NOT_CONFIRMED", "Сначала подтвердите, как мы поняли запрос.", false, []string{"HELP_INTENT_NOT_CONFIRMED"})
	case errors.Is(err, demand.ErrIdentityMismatch):
		writeDemandError(w, r, http.StatusForbidden, "HELP_INTENT_IDENTITY_MISMATCH", "Этот запрос принадлежит другому клиенту.", false, nil)
	case errors.Is(err, demand.ErrBookingIdentityMismatch):
		writeDemandError(w, r, http.StatusForbidden, "DATA_SUBJECT_IDENTITY_MISMATCH", "Эта консультация принадлежит другому клиенту.", false, []string{"DATA_SUBJECT_IDENTITY_MISMATCH"})
	case errors.Is(err, demand.ErrSlotHeld):
		writeDemandError(w, r, http.StatusConflict, "BOOK_SLOT_HELD", "Этот слот уже удерживается другим клиентом.", false, []string{"BOOK_SLOT_HELD"})
	case errors.Is(err, demand.ErrSlotBooked):
		writeDemandError(w, r, http.StatusConflict, "BOOK_SLOT_BOOKED", "Этот слот уже забронирован.", false, []string{"BOOK_SLOT_BOOKED"})
	case errors.Is(err, demand.ErrSlotUnavailable), errors.Is(err, demand.ErrSlotNotExclusive):
		writeDemandError(w, r, http.StatusConflict, "BOOK_SLOT_NOT_AVAILABLE", "Слот нельзя удержать.", false, []string{"BOOK_SLOT_NOT_AVAILABLE"})
	case errors.Is(err, demand.ErrHoldNotFound):
		writeDemandError(w, r, http.StatusNotFound, "NOT_FOUND", "Удержание не найдено.", false, nil)
	case errors.Is(err, demand.ErrHoldNotActive):
		writeDemandError(w, r, http.StatusConflict, "BOOK_HOLD_NOT_ACTIVE", "Удержание слота уже не активно.", false, nil)
	case errors.Is(err, demand.ErrLivePaymentUnavailable):
		writeDemandError(w, r, http.StatusServiceUnavailable, "PAY_REAL_PROVIDER_REQUIRED", "Реальная оплата пока не подключена. Платёж не создан.", false, []string{"PAY_REAL_PROVIDER_REQUIRED"})
	case errors.Is(err, demand.ErrMethodNotEligible):
		writeDemandError(w, r, http.StatusConflict, "PAY_METHOD_UNSUPPORTED", "Этот способ оплаты недоступен у внешнего провайдера.", false, []string{"PAY_METHOD_UNSUPPORTED"})
	case errors.Is(err, demand.ErrCheckoutLocked):
		writeDemandError(w, r, http.StatusConflict, "CHECKOUT_METHOD_LOCKED", "Способ оплаты уже зафиксирован.", false, nil)
	case errors.Is(err, demand.ErrCustodyForbidden):
		writeDemandError(w, r, http.StatusConflict, "PAY_CUSTODY_FORBIDDEN", "APGIC не принимает деньги.", false, []string{"PAY_EXTERNAL_EXECUTION_REQUIRED"})
	case errors.Is(err, demand.ErrBookingNotFound):
		writeDemandError(w, r, http.StatusNotFound, "NOT_FOUND", "Бронирование не найдено.", false, nil)
	case errors.Is(err, demand.ErrOrderNotFound):
		writeDemandError(w, r, http.StatusNotFound, "NOT_FOUND", "Поручение на оплату не найдено.", false, nil)
	case errors.Is(err, demand.ErrEvidenceMismatch):
		writeDemandError(w, r, http.StatusConflict, "PAY_EVIDENCE_MISMATCH", "Сообщение провайдера не совпадает с поручением.", false, nil)
	case errors.Is(err, demand.ErrDuplicateEffect):
		writeDemandError(w, r, http.StatusConflict, "PAY_DUPLICATE_EFFECT", "По этому заказу уже есть одно подтверждение провайдера.", false, nil)
	case errors.Is(err, demand.ErrCancelNotAllowed):
		writeDemandError(w, r, http.StatusConflict, "BOOK_CANCEL_DENIED", "Эту бронь нельзя отменить.", false, nil)
	case errors.Is(err, demand.ErrConsultNotReady):
		writeDemandError(w, r, http.StatusConflict, "CONSULT_NOT_READY", "Консультацию нельзя завершить, пока нет фактов входа обеих сторон.", false, nil)
	case errors.Is(err, demand.ErrConsultEvidence):
		writeDemandError(w, r, http.StatusConflict, "CONSULT_EVIDENCE_REQUIRED", "Завершение требует доказательство провайдера связи, а не таймер.", false, []string{"CONSULT_EVIDENCE_REQUIRED"})
	case errors.Is(err, demand.ErrRecoveryInvalid):
		writeDemandError(w, r, http.StatusBadRequest, "COMM_RECOVERY_INVALID", "Сбой связи не распознан.", false, nil)
	case errors.Is(err, demand.ErrPurposeConsent):
		writeDemandError(w, r, http.StatusConflict, "DATA_PURPOSE_CONSENT_REQUIRED", "Сырую запись консультации нельзя передать в рост без отдельного согласия.", false, []string{"DATA_PURPOSE_CONSENT_REQUIRED"})
	case errors.Is(err, demand.ErrNotDeletion):
		writeDemandError(w, r, http.StatusConflict, "ACCOUNT_DEACTIVATION_IS_NOT_DELETION", "Деактивация не считается удалением учётной записи.", false, []string{"ACCOUNT_DEACTIVATION_IS_NOT_DELETION"})
	default:
		writeDemandError(w, r, http.StatusBadRequest, "DEMAND_REJECTED", "Запрос отклонён.", false, nil)
	}
}

func writeDemandError(w http.ResponseWriter, r *http.Request, status int, code, message string, retryable bool, reasons []string) {
	correlation := strings.TrimSpace(r.Header.Get("X-Correlation-Id"))
	if correlation == "" {
		correlation = "missing"
	}
	writeJSON(w, status, errorEnvelope{
		Code:              code,
		MessageSafe:       message,
		CorrelationID:     correlation,
		Retryable:         retryable,
		PolicyReasonCodes: reasons,
	})
}
