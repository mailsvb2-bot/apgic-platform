package demand

import (
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/communication"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/connector"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/notification"
)

const joinLead = 15 * time.Minute

type BookingNotice struct {
	ID                  string `json:"id"`
	BookingID           string `json:"booking_id"`
	Purpose             string `json:"purpose"`
	Transactional       bool   `json:"transactional"`
	RequiresGrowthOptIn bool   `json:"requires_growth_opt_in"`
	Idempotent          bool   `json:"idempotent"`
}

type JoinResult struct {
	Decision           string    `json:"decision"`
	ReasonCode         string    `json:"reason_code"`
	ProviderInstanceID string    `json:"provider_instance_id,omitempty"`
	OpensAt            time.Time `json:"opens_at"`
	ClosesAt           time.Time `json:"closes_at"`
	Notice             string    `json:"notice"`
}

func (s *Service) recordBookingNoticeLocked(bookingID string, now time.Time) {
	if _, exists := s.notices[bookingID]; exists {
		return
	}
	intent, err := notification.NewTransactional(notification.Intent{
		ID:             newID("ntf-"),
		BookingID:      bookingID,
		Purpose:        "BOOKING_CONFIRMED",
		IdempotencyKey: "booking-confirmed:" + bookingID,
		DataClass:      "TRANSACTIONAL_BOOKING",
		CreatedAt:      now,
	})
	if err != nil {
		return
	}
	s.notices[bookingID] = &BookingNotice{
		ID:                  intent.ID,
		BookingID:           bookingID,
		Purpose:             intent.Purpose,
		Transactional:       intent.Transactional,
		RequiresGrowthOptIn: intent.RequiresGrowthOptIn(),
	}
}

func (s *Service) Fulfillment(bookingID, identityID string) (*BookingNotice, *JoinResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	// Payment capture/cancellation can be committed by a different API instance.
	// Authorization must consult the durable booking state, not an old cache.
	if err := s.refreshJourneyLocked(); err != nil {
		return nil, nil, err
	}
	booked := s.bookings[bookingID]
	// Booking IDs are identifiers, never bearer capabilities. A foreign
	// authenticated user must not learn the appointment window, whether a
	// booking exists, or any provider/entitlement details.
	if booked == nil || identityID == "" || booked.ClientIdentityID != identityID {
		return nil, nil, ErrOrderNotFound
	}
	notice := s.notices[bookingID]
	var noticeCopy *BookingNotice
	// Transactional booking notices belong to the booking's client.
	// A rejected join must not disclose their details to another identity.
	if notice != nil && identityID == booked.ClientIdentityID {
		copied := *notice
		noticeCopy = &copied
	}
	slot, _ := s.slot(booked.SlotID)
	specialistID := s.recipientLocked(slot.SpecialistID)
	now := s.now().UTC()
	// The embedded communication provider is a conformance fixture, not a
	// provisioned room or credential issuer. Never return ALLOW or its
	// provider identity on the real supply path. Signed provider lifecycle
	// events and actual access credentials are owned by R3 integrations.
	if s.liveSupplyMode {
		// In the production journey only a persisted NotificationIntent is
		// admissible. A browser event or ephemeral cache is never evidence.
		noticeCopy = nil
		if reader, ok := s.journeyStore.(interface {
			LiveBookingNotice(string, string) (*BookingNotice, error)
		}); ok {
			var err error
			noticeCopy, err = reader.LiveBookingNotice(bookingID, identityID)
			if err != nil {
				return nil, nil, err
			}
		}
		return noticeCopy, &JoinResult{
			Decision: "DENY", ReasonCode: communication.ReasonProviderUnavailable,
			OpensAt:  booked.StartsAt.Add(-joinLead),
			ClosesAt: booked.EndsAt,
			Notice:   joinNotice(communication.ReasonProviderUnavailable),
		}, nil
	}
	provider, err := connector.NewInstance("comm-external", connector.CapabilityCommunication, "EXTERNAL_COMMUNICATION_PROVIDER", "conformance:not-production-media")
	if err != nil {
		return nil, nil, err
	}
	provider.Status = connector.StatusActive
	paymentEvidenceKey, entitled := s.capturedPaymentForBookingLocked(booked)
	evidenceRef := ""
	if entitled {
		evidenceRef = "payment-evidence:" + paymentEvidenceKey
	}
	decision, err := communication.AuthorizeJoin(
		communication.JoinRequest{
			IdentityID:     identityID,
			Role:           communication.RoleClient,
			IdempotencyKey: "join:" + bookingID + ":" + identityID,
			Now:            now,
		},
		communication.BookingAccess{
			BookingID:            booked.ID,
			State:                booked.State,
			ClientIdentityID:     booked.ClientIdentityID,
			SpecialistIdentityID: specialistID,
		},
		communication.EntitlementProof{
			ID:          "ent-" + bookingID,
			BookingID:   bookingID,
			IdentityID:  booked.ClientIdentityID,
			Active:      entitled,
			EvidenceRef: evidenceRef,
			ExpiresAt:   booked.EndsAt,
		},
		communication.JoinWindow{OpensAt: booked.StartsAt.Add(-joinLead), ClosesAt: booked.EndsAt},
		provider,
		communication.JoinPolicy{Version: "join-conformance-v1", MaxCredentialTTL: 10 * time.Minute},
	)
	if err != nil {
		return nil, nil, err
	}
	providerID := ""
	if decision.CredentialRequest != nil {
		providerID = decision.ProviderInstanceID
	}
	return noticeCopy, &JoinResult{
		Decision:           string(decision.Decision),
		ReasonCode:         decision.ReasonCode,
		ProviderInstanceID: providerID,
		OpensAt:            booked.StartsAt.Add(-joinLead),
		ClosesAt:           booked.EndsAt,
		Notice:             joinNotice(decision.ReasonCode),
	}, nil
}

func joinNotice(reason string) string {
	switch reason {
	case communication.ReasonAllowed:
		return "Вход разрешён внешнему провайдеру связи. Медиапоток не идёт через APGIC."
	case communication.ReasonOutsideJoinWindow:
		return "Вход откроется за 15 минут до начала. Сейчас окно закрыто."
	case communication.ReasonBookingNotJoinable:
		return "Войти можно только в подтверждённую бронь."
	case communication.ReasonRoleMismatch:
		return "Эта бронь принадлежит другому клиенту."
	case communication.ReasonProviderUnavailable:
		return "Внешний провайдер консультаций ещё не подключён. Войти в комнату сейчас нельзя."
	default:
		return "Вход в консультацию закрыт."
	}
}
