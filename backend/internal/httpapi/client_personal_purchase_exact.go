package httpapi

import (
	"context"
	"errors"
	"net/http"
	"net/url"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/clientpersonal"
)

// Called only after the existing consultation purchase session checks.
func serveExactConsultationPurchaseRead(w http.ResponseWriter, r *http.Request, store clientPersonalStore, identity string) {
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(q) != 1 || len(q["booking_id"]) != 1 || q.Get("booking_id") == "" || !clientpersonal.ValidPurchaseCursor(q.Get("booking_id")) {
		writeDemandError(w, r, 400, "PERSONAL_CURSOR_INVALID", "Запись недействительна.", false, nil)
		return
	}
	reader, ok := store.(interface {
		ReadClientConsultationPurchase(context.Context, string, string) (clientpersonal.ConsultationPurchasePage, error)
	})
	if !ok {
		writeClientPersonalUnavailable(w, r)
		return
	}
	booking := q.Get("booking_id")
	page, err := reader.ReadClientConsultationPurchase(r.Context(), identity, booking)
	if errors.Is(err, clientpersonal.ErrIdentityNotFound) {
		writeDemandError(w, r, 403, "CONSULTATION_PURCHASE_SESSION_CHANGED", "Аккаунт недоступен.", false, nil)
		return
	}
	if err != nil || page.IdentityID != identity || page.NextCursor != "" || len(page.Items) > 1 || len(page.Items) == 1 && page.Items[0].BookingID != booking {
		writeClientPersonalUnavailable(w, r)
		return
	}
	writeJSON(w, 200, page)
}
