package commerce

import (
	"errors"
	"regexp"
	"time"
)

const ConsultationPackageCheckoutBlocked = "BLOCKED_CAPTURE_ALLOCATION_UNVERIFIED"

var ErrConsultationPackageInvalid = errors.New("invalid consultation package preparation")
var ErrConsultationPackageDenied = errors.New("consultation package authority denied")
var ErrConsultationPackageConflict = errors.New("consultation package terms or active preparation changed")
var ErrConsultationPackageNotFound = errors.New("consultation package not found")
var consultationPackageKey = regexp.MustCompile(`^[A-Za-z0-9._~-]{8,128}$`)

func ValidConsultationPackageKey(key string) bool { return consultationPackageKey.MatchString(key) }

type ConsultationPackageTermsInput struct {
	SpecialistOfferID       string  `json:"specialist_offer_id"`
	ExpectedRevision        int64   `json:"expected_revision"`
	SessionUnits            int     `json:"session_units"`
	ValidityDays            int     `json:"validity_days"`
	AmountMinor             int64   `json:"amount_minor"`
	Currency                string  `json:"currency"`
	PlannedUnitAmountsMinor []int64 `json:"planned_unit_amounts_minor,omitempty"`
}
type ConsultationPackageTerms struct {
	ID                      string    `json:"id"`
	ProductID               string    `json:"product_id"`
	ProductName             string    `json:"product_name"`
	SpecialistOfferID       string    `json:"specialist_offer_id"`
	ServiceName             string    `json:"service_name"`
	Revision                int64     `json:"revision"`
	SessionUnits            int       `json:"session_units"`
	ValidityDays            int       `json:"validity_days"`
	AmountMinor             int64     `json:"amount_minor"`
	Currency                string    `json:"currency"`
	CreatedAt               time.Time `json:"created_at"`
	Eligible                bool      `json:"eligible"`
	PlannedUnitAmountsMinor []int64   `json:"planned_unit_amounts_minor,omitempty"`
}
type ConsultationPackageOffer struct {
	ID          string `json:"id"`
	ServiceName string `json:"service_name"`
	TopicID     string `json:"topic_id"`
}
type ConsultationPackageConfiguration struct {
	IdentityID      string                     `json:"identity_id"`
	ProductID       string                     `json:"product_id"`
	Terms           *ConsultationPackageTerms  `json:"terms,omitempty"`
	EligibleOffers  []ConsultationPackageOffer `json:"eligible_offers"`
	ConfiguredOffer *ConsultationPackageOffer  `json:"configured_offer,omitempty"`
	OffersRevision  string                     `json:"offers_revision,omitempty"`
	NextOfferCursor string                     `json:"next_offer_cursor,omitempty"`
	CheckoutState   string                     `json:"checkout_state"`
}
type ConsultationPackagePreparation struct {
	ID              string                   `json:"id"`
	BuyerIdentityID string                   `json:"identity_id"`
	Terms           ConsultationPackageTerms `json:"terms"`
	State           string                   `json:"state"`
	ExpiresAt       time.Time                `json:"expires_at"`
	CheckoutState   string                   `json:"checkout_state"`
	OrderCreated    bool                     `json:"order_created"`
	ServiceAccess   bool                     `json:"service_access"`
}
type ConsultationPackageView struct {
	IdentityID            string                           `json:"identity_id"`
	CheckoutState         string                           `json:"checkout_state"`
	Offers                []ConsultationPackageTerms       `json:"offers"`
	Preparations          []ConsultationPackagePreparation `json:"preparations"`
	CurrentPreparations   []ConsultationPackagePreparation `json:"current_preparations"`
	NextOfferCursor       string                           `json:"next_offer_cursor,omitempty"`
	NextPreparationCursor string                           `json:"next_preparation_cursor,omitempty"`
}
