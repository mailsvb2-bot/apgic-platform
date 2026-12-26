package specialist

import "time"

// ConsultationCheckoutReadiness is a current diagnostic, never a bank
// onboarding certificate, payment capability or payout instruction.
type ConsultationCheckoutReadiness struct {
	IdentityID string                              `json:"identity_id"`
	ObservedAt time.Time                           `json:"observed_at"`
	Items      []ConsultationCheckoutReadinessItem `json:"items"`
	NextCursor string                              `json:"next_cursor,omitempty"`
}
type ConsultationCheckoutReadinessItem struct {
	OfferID            string `json:"offer_id"`
	ProductID          string `json:"product_id"`
	TopicID            string `json:"topic_id"`
	PriceMinor         int64  `json:"price_minor"`
	Currency           string `json:"currency"`
	PublicationState   string `json:"publication_state"`
	BindingState       string `json:"binding_state"`
	RouteState         string `json:"route_state"`
	ConfigurationState string `json:"configuration_state"`
	CheckoutEnabled    bool   `json:"checkout_enabled"`
	WebhookEnabled     bool   `json:"webhook_enabled"`
	CheckoutState      string `json:"checkout_state"`
	PayoutState        string `json:"payout_state"`
}
