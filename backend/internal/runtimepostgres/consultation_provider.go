package runtimepostgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/connector"
)

var ErrConsultationProviderPayload = errors.New("invalid consultation provider event")

type ConsultationProviderEvent struct {
	BookingID         string `json:"booking_id"`
	FactType          string `json:"fact_type"`
	Role              string `json:"role"`
	ProviderReference string `json:"provider_reference"`
	EvidenceRef       string `json:"evidence_ref"`
}

func (c *Checker) ApplyConsultationProviderWebhook(ctx context.Context, envelope connector.WebhookEnvelope, keys connector.WebhookPublicKeyResolver) (connector.DeliveryDecision, error) {
	var body ConsultationProviderEvent
	if err := json.Unmarshal(envelope.Payload, &body); err != nil {
		return "", ErrConsultationProviderPayload
	}
	if strings.TrimSpace(body.BookingID) == "" || envelope.StreamID != "consultation/"+body.BookingID ||
		strings.TrimSpace(body.ProviderReference) == "" || strings.TrimSpace(body.EvidenceRef) == "" {
		return "", ErrConsultationProviderPayload
	}
	switch body.FactType {
	case "JOINED", "LEFT":
		if body.Role != "CLIENT" && body.Role != "SPECIALIST" {
			return "", ErrConsultationProviderPayload
		}
	case "STARTED", "RECOVERY_STARTED", "RECOVERY_SUCCEEDED", "TECHNICAL_FAILURE", "ENDED":
		if body.Role != "SYSTEM" {
			return "", ErrConsultationProviderPayload
		}
	default:
		return "", ErrConsultationProviderPayload
	}
	return c.ProcessConnectorWebhook(ctx, envelope, keys, func(ctx context.Context, tx *sql.Tx, payload json.RawMessage) error {
		// A signed communication-provider event is NOT payment evidence.
		// Lock the booking and check its immutable captured ledger in the
		// same transaction as the signed delivery receipt and lifecycle fact.
		// An unauthorised attempt rolls back all three business effects.
		if err := requireCapturedConsultationEntitlement(ctx, tx, body.BookingID); err != nil {
			return err
		}
		result, err := tx.ExecContext(ctx, `INSERT INTO consultation_sessions
            (id, booking_id, client_identity_id, specialist_identity_id, provider_instance_id, state, created_at, updated_at)
            SELECT gen_random_uuid(), b.id, b.client_identity_id, bs.specialist_identity_id,
                   $2::uuid, 'SCHEDULED', $3, $3
            FROM bookings b JOIN booking_slots bs ON bs.id = b.slot_id
            JOIN connector_instances ci ON ci.id = $2::uuid
            WHERE b.id = $1::uuid AND b.state = 'CONFIRMED'
              AND ci.capability_class = 'COMMUNICATION_PROVIDER' AND ci.status IN ('ACTIVE','DEGRADED')
            ON CONFLICT (booking_id) DO NOTHING`,
			body.BookingID, envelope.ConnectorInstanceID, envelope.OccurredAt.UTC())
		if err != nil {
			return fmt.Errorf("consultation session insert: %w", err)
		}
		_ = result
		var sessionID, activeProviderID string
		var clientID, specialistID string
		err = tx.QueryRowContext(ctx, `SELECT s.id, s.provider_instance_id, s.client_identity_id, s.specialist_identity_id
            FROM consultation_sessions s JOIN bookings b ON b.id=s.booking_id
            WHERE s.booking_id=$1::uuid AND b.state='CONFIRMED' FOR UPDATE OF s`, body.BookingID).
			Scan(&sessionID, &activeProviderID, &clientID, &specialistID)
		if err != nil {
			return fmt.Errorf("confirmed consultation unavailable: %w", err)
		}
		if activeProviderID != envelope.ConnectorInstanceID {
			// The original provider remains immutable on the session. A
			// replacement may speak only after a persisted, policy-guarded
			// FALLBACK_PROVIDER decision whose effective time precedes this
			// signed event. The DB trigger independently enforces the same
			// canonical evidence boundary inside this transaction.
			var fallbackAuthorized bool
			if err := tx.QueryRowContext(ctx,
				`SELECT EXISTS (
					SELECT 1 FROM consultation_recovery_decisions
					 WHERE session_id = $1::uuid
					   AND action = 'FALLBACK_PROVIDER'
					   AND target_provider_instance_id = $2::uuid
					   AND decided_at <= $3
				)`,
				sessionID, envelope.ConnectorInstanceID, envelope.OccurredAt.UTC(),
			).Scan(&fallbackAuthorized); err != nil {
				return fmt.Errorf("check durable consultation fallback decision: %w", err)
			}
			if !fallbackAuthorized {
				return ErrConsultationProviderPayload
			}
		}
		var participant any
		if body.Role == "CLIENT" {
			participant = clientID
		}
		if body.Role == "SPECIALIST" {
			participant = specialistID
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO consultation_lifecycle_facts
            (id, session_id, fact_type, role, identity_id, provider_instance_id,
             provider_reference, evidence_ref, idempotency_key, occurred_at)
             VALUES(gen_random_uuid(), $1::uuid, $2, $3, $4::uuid, $5::uuid, $6, $7, $8, $9)`,
			sessionID, body.FactType, body.Role, participant, envelope.ConnectorInstanceID,
			body.ProviderReference, body.EvidenceRef, envelope.ExternalEventID, envelope.OccurredAt.UTC())
		if err != nil {
			return fmt.Errorf("apply consultation lifecycle fact: %w", err)
		}
		if body.FactType == "ENDED" {
			// Keep provider-signed completion and the canonical booking outcome
			// in one PostgreSQL transaction. Never complete a cancelled booking.
			changed, updateErr := tx.ExecContext(ctx, `UPDATE bookings
				SET state='COMPLETED', updated_at=$2
				WHERE id=$1::uuid AND state='CONFIRMED'
				  AND EXISTS (SELECT 1 FROM consultation_sessions
					WHERE booking_id=$1::uuid AND state='COMPLETED')`,
				body.BookingID, envelope.OccurredAt.UTC())
			if updateErr != nil {
				return fmt.Errorf("provider completion booking transition: %w", updateErr)
			}
			affected, affectedErr := changed.RowsAffected()
			if affectedErr != nil || affected != 1 {
				return ErrConsultationProviderPayload
			}
		}
		return nil
	})
}

func (c *Checker) ReadConsultationResult(ctx context.Context, bookingID, clientIdentityID string) (*connector.ConsultationResult, error) {
	if c == nil || c.db == nil {
		return nil, errors.New("consultation storage is unavailable")
	}
	var result connector.ConsultationResult
	var evidence sql.NullString
	err := c.db.QueryRowContext(ctx, `SELECT s.booking_id, s.state,
        COALESCE(
          (SELECT f.provider_instance_id FROM consultation_lifecycle_facts f
            WHERE f.session_id=s.id AND f.fact_type='ENDED'
            ORDER BY f.occurred_at DESC, f.id DESC LIMIT 1),
          s.provider_instance_id),
        (SELECT f.evidence_ref FROM consultation_lifecycle_facts f
          WHERE f.session_id=s.id AND f.fact_type='ENDED'
          ORDER BY f.occurred_at DESC, f.id DESC LIMIT 1)
        FROM consultation_sessions s JOIN bookings b ON b.id=s.booking_id
        WHERE s.booking_id=$1::uuid AND
          (b.client_identity_id=$2::uuid OR EXISTS (
             SELECT 1 FROM booking_slots bs
              WHERE bs.id=b.slot_id AND bs.specialist_identity_id=$2::uuid
          ))`,
		bookingID, clientIdentityID).Scan(&result.BookingID, &result.State, &result.ProviderInstanceID, &evidence)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read consultation result: %w", err)
	}
	if evidence.Valid {
		result.CompletionEvidenceRef = evidence.String
	}
	return &result, nil
}

// requireCapturedConsultationEntitlement holds the booking row lock until the
// caller's connector-delivery transaction commits. This serialises the
// admission decision against a competing booking cancellation/expiration.
// A manually flipped CONFIRMED booking cannot invent an economic capture.
// A reversed payment cannot continue the consultation.
func requireCapturedConsultationEntitlement(ctx context.Context, tx *sql.Tx, bookingID string) error {
	var paid bool
	err := tx.QueryRowContext(ctx, `SELECT
        b.state = 'CONFIRMED' AND EXISTS (
          SELECT 1 FROM orders o
          JOIN booking_slots slot ON slot.id=b.slot_id
          JOIN ledger_entries capture ON capture.economic_event_ref=o.id::text
          JOIN payment_attempts pa ON pa.order_id=o.id
          JOIN payment_routing_decisions route ON route.id=pa.routing_decision_id
          JOIN payment_provider_config_versions cfg ON cfg.id=route.provider_config_id
          JOIN connector_instances provider ON provider.id=cfg.provider_instance_id
          WHERE o.booking_id=b.id
            AND capture.amount_minor=o.amount_minor AND capture.currency=o.currency
            AND capture.credit_account_ref=o.payment_recipient_ref
            AND btrim(capture.provider_evidence_ref)<>''
            AND (
              -- The actual live checkout owner is the signed TBank capture.
              -- Execute the same signed capture predicate as order readback,
              -- with exact routed terminal/evidence and ledger correlation.
              (slot.tenant_scope='specialist/live'
               AND route.order_id=o.id AND provider.provider_kind='TBANK'
               AND route.selected_rail_code='APGIC_PAYMENT_PROVIDER' AND route.selected_method_code='BANK_CARD'
               AND pa.provider_reference ~ '^tbank/[^/]+/[^/]+$'
               AND capture.debit_account_ref='external-psp/tbank/'||split_part(pa.provider_reference,'/',2)
               AND capture.provider_evidence_ref='tbank/confirmed/'||split_part(pa.provider_reference,'/',2)||'/'||split_part(pa.provider_reference,'/',3)
               AND capture.provider_evidence_ref=pa.provider_evidence_ref
               AND capture.correlation_id='order/'||o.id::text
               AND EXISTS(SELECT 1 FROM payment_effects pe
                 JOIN payment_webhook_receipts w ON w.id=pe.receipt_id AND w.signature_verified
                 WHERE pe.attempt_id=pa.id AND pe.effect_kind='CAPTURED' AND pe.ledger_entry_id=capture.id
                   AND pe.provider_evidence_ref=capture.provider_evidence_ref AND w.provider_instance_id=provider.id
                   AND w.provider_event_id='tbank/captured/'||split_part(pa.provider_reference,'/',2)||'/'||split_part(pa.provider_reference,'/',3))
               AND (`+liveConsultationCapturedSQL+`)
               AND (NOT EXISTS(SELECT 1 FROM instant_booking_links i WHERE i.booking_id=b.id) OR apgic_instant_booking_payment_verified(b.id)))
              OR
              -- Legacy signed conformance only; it is not a production
              -- payment source. Match the actual routed provider exactly.
              (slot.tenant_scope='catalog/conformance'
               AND provider.config_ref='conformance:'||provider.provider_kind
               AND capture.debit_account_ref='external-provider/'||provider.provider_kind||'/settlement'
               AND left(capture.provider_evidence_ref,length(provider.provider_kind)+1)=provider.provider_kind||'/'
               AND length(capture.provider_evidence_ref)>length(provider.provider_kind)+1
               AND route.order_id=o.id AND route.selected_rail_code='BANK_TRANSFER_RAIL'
               AND pa.amount_minor=o.amount_minor AND pa.currency=o.currency
               AND EXISTS(SELECT 1 FROM outbox_events ev
                 WHERE ev.event_type='booking.ledger_committed' AND ev.producer='booking-ledger'
                   AND ev.aggregate_ref='booking/'||b.id::text
                   AND ev.correlation_id=capture.correlation_id AND ev.causation_id=capture.provider_evidence_ref
                   AND ev.idempotency_key='booking-ledger:'||o.id::text
                   AND ev.payload->>'booking_id'=b.id::text AND ev.payload->>'booking_state'='CONFIRMED'
                   AND ev.payload->>'ledger_entry_id'=capture.id::text AND ev.payload->>'economic_event_ref'=o.id::text))
            )
            AND NOT EXISTS(SELECT 1 FROM ledger_entries refund WHERE refund.economic_event_ref='reversal:'||o.id::text)
            AND NOT EXISTS(SELECT 1 FROM payment_attempts uncertain WHERE uncertain.order_id=o.id AND uncertain.state='AMBIGUOUS')
            AND NOT EXISTS(SELECT 1 FROM payment_effects reversal JOIN payment_attempts rp ON rp.id=reversal.attempt_id WHERE rp.order_id=o.id AND reversal.effect_kind='REFUNDED')
            AND NOT EXISTS(SELECT 1 FROM refund_requests r WHERE r.order_id=o.id AND r.state IN ('REQUESTED','SENT','PENDING','SUCCEEDED','AMBIGUOUS'))
        )
      FROM bookings b
      WHERE b.id=$1::uuid
      FOR UPDATE OF b`, bookingID).Scan(&paid)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrConsultationProviderPayload
	}
	if err != nil {
		return fmt.Errorf("read transactionally locked consultation entitlement: %w", err)
	}
	if !paid {
		return ErrConsultationProviderPayload
	}
	return nil
}
