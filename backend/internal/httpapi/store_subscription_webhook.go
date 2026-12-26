package httpapi

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/commerce"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/connector"
)

type storeSubscriptionWebhookOwner interface {
	ApplyStoreSubscriptionWebhook(context.Context, connector.WebhookEnvelope, connector.WebhookPublicKeyResolver, time.Time) (commerce.StoreSubscriptionIngressResult, error)
}

// Explicitly opt-in, normalized provider connector only; not a native
// App Store/Google Play verification adapter or financial execution route.
func registerStoreSubscriptionWebhook(mux *http.ServeMux, store FinanceStore, keys connector.WebhookPublicKeyResolver, now func() time.Time) {
	mux.HandleFunc("POST /v1/store-subscription-provider-webhooks", func(w http.ResponseWriter, r *http.Request) {
		owner, ok := store.(storeSubscriptionWebhookOwner)
		if !ok || keys == nil || os.Getenv("APGIC_STORE_LIFECYCLE_WEBHOOK_ENABLED") != "true" {
			writeDemandError(w, r, 503, "STORE_LIFECYCLE_NOT_CONFIGURED", "Канал наблюдения за подписками не настроен.", false, nil)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 32*1024)
		raw, err := io.ReadAll(r.Body)
		var envelope connector.WebhookEnvelope
		if err != nil || connector.DecodeWebhookObject(raw, &envelope) != nil || connector.VerifyWebhook(envelope, keys) != nil {
			writeDemandError(w, r, 401, "STORE_LIFECYCLE_EVIDENCE_UNVERIFIED", "Подпись провайдера не подтверждена.", false, nil)
			return
		}
		decision, err := owner.ApplyStoreSubscriptionWebhook(r.Context(), envelope, keys, now().UTC())
		if errors.Is(err, connector.ErrWebhookSequenceGap) {
			writeDemandError(w, r, 409, "STORE_LIFECYCLE_EVENT_GAP", "Требуется предыдущее событие.", true, nil)
			return
		}
		if err != nil {
			writeDemandError(w, r, 409, "STORE_LIFECYCLE_EVENT_REJECTED", "Наблюдение подписки отклонено.", false, nil)
			return
		}
		writeJSON(w, 200, decision)
	})
}
