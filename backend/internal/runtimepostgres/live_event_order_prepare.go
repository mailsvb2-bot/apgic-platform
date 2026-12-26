package runtimepostgres

import (
	"context"
	"database/sql"
	"errors"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/academy"
)

// PrepareLiveEventOrderSnapshot is a server-side Commerce quote preparation
// seam. Caller supplies a trusted seller policy, never browser fields. It
// creates ONLY the existing canonical legal/order snapshot; payment attempt
// admission is explicitly blocked until live-event capture/refund wiring.
func (c *Checker) PrepareLiveEventOrderSnapshot(ctx context.Context, buyer, holdID string, policy AcademyBankLegalPolicy) (string, error) {
	if !livePaidReservationsEnabled() || c == nil || c.db == nil || !academyMediaUUID(buyer) || !academyMediaUUID(holdID) || !academyMediaUUID(policy.ProviderConfigID) {
		return "", academy.ErrUnavailable
	}
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	// Event-first lock order matches hold cancellation and capacity admission.
	var eventID string
	err = tx.QueryRowContext(ctx, `SELECT e.id::text FROM live_event_seat_holds h JOIN live_events e ON e.id=h.event_id
 WHERE h.id=$1::uuid AND h.buyer_identity_id=$2::uuid FOR UPDATE OF e`, holdID, buyer).Scan(&eventID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", academy.ErrDenied
	}
	if err != nil {
		return "", err
	}
	var old string
	err = tx.QueryRowContext(ctx, `SELECT id::text FROM orders WHERE live_event_hold_id=$1::uuid AND direct_buyer_identity_id=$2::uuid`, holdID, buyer).Scan(&old)
	if err == nil {
		if err = tx.Commit(); err != nil {
			return "", err
		}
		return old, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	var product, commercial, beneficiary, key string
	var amount int64
	err = tx.QueryRowContext(ctx, `SELECT h.product_id::text,p.commercial_owner_ref,p.revenue_beneficiary_ref,h.idempotency_key,h.price_minor
 FROM live_event_seat_holds h JOIN live_events e ON e.id=h.event_id JOIN products p ON p.id=h.product_id
 JOIN commerce_bank_seller_bindings binding ON binding.product_owner_ref=lower(p.owner_type)||'/'||p.owner_id::text
 JOIN payment_provider_config_versions cfg ON cfg.id=binding.provider_config_id AND cfg.credential_version_ref=binding.credential_version_ref
 JOIN connector_instances ci ON ci.id=cfg.provider_instance_id
 WHERE h.id=$1::uuid AND h.state='ACTIVE' AND h.expires_at>clock_timestamp() AND e.state='PUBLISHED' AND e.paid_reservations_enabled
 AND h.buyer_identity_id=$2::uuid AND h.product_id=e.product_id AND h.price_minor=e.price_minor
 AND p.status='PUBLISHED' AND apgic_lock_product_scope(p.id) AND NOT apgic_account_restricted(h.buyer_identity_id)
 AND binding.provider_config_id=$3::uuid AND binding.revoked_at IS NULL AND cfg.status='ACTIVE' AND ci.status='ACTIVE'
 AND ci.capability_class='PAYMENT_PROVIDER' AND ci.provider_kind='TBANK' AND cfg.effective_from<=now()
 AND 'RU'=ANY(cfg.jurisdiction_codes) AND 'RUB'=ANY(cfg.currencies) AND 'BANK_CARD'=ANY(cfg.method_codes)
 AND 'APGIC_PAYMENT_PROVIDER'=ANY(cfg.rail_codes)
 FOR UPDATE OF h`, holdID, buyer, policy.ProviderConfigID).Scan(&product, &commercial, &beneficiary, &key, &amount)
	if errors.Is(err, sql.ErrNoRows) {
		return "", academy.ErrDenied
	}
	if err != nil {
		return "", err
	}
	if policy.CommercialOwnerRef != commercial || policy.PayoutBeneficiaryRef != beneficiary || policy.CommissionMinor < 0 || policy.CommissionMinor > amount {
		return "", academy.ErrDenied
	}
	orderID, err := academyID()
	if err != nil {
		return "", err
	}
	legalID, err := academyID()
	if err != nil {
		return "", err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO legal_transaction_snapshots(id,transaction_ref,seller_or_service_provider_id,commercial_owner_id,payment_recipient_id,platform_role,fiscal_responsibility_id,refund_responsibility_id,payout_beneficiary_id,policy_version,occurred_at)
 VALUES($1::uuid,$2,$3,$4,$5,$6,$7,$8,$9,$10,now())`, legalID, "order/"+orderID, policy.SellerRef, commercial, policy.PaymentRecipientRef, policy.PlatformRole, policy.FiscalResponsibilityRef, policy.RefundResponsibilityRef, beneficiary, policy.LegalPolicyVersion)
	if err != nil {
		return "", err
	}
	// Namespace order key to the immutable hold, never another course request.
	_, err = tx.ExecContext(ctx, `INSERT INTO orders(id,booking_id,direct_buyer_identity_id,direct_checkout_idempotency_key,live_event_hold_id,
 offer_ref,price_source_ref,amount_minor,currency,commission_minor,pricing_policy_version,commission_policy_version,legal_snapshot_id,
 product_id,organization_direction_id,product_owner_ref,author_refs,seller_ref,commercial_owner_ref,payment_recipient_ref,platform_role,
 fiscal_responsibility_ref,refund_responsibility_ref,payout_beneficiary_ref,captured_at)
 SELECT $1::uuid,NULL,$2::uuid,$3,$4::uuid,$5,$6,$7,'RUB',$8,$9,$10,$11::uuid,
 p.id,p.organization_direction_id,lower(p.owner_type)||'/'||p.owner_id::text,p.author_refs,$12,$13,$14,$15,$16,$17,$18,now()
 FROM products p WHERE p.id=$19::uuid`, orderID, buyer, "live-seat-"+holdID, holdID, "live-event/"+eventID, "live-event/seat-hold/"+holdID, amount, policy.CommissionMinor, policy.PricingPolicyVersion, policy.CommissionPolicyVersion, legalID, policy.SellerRef, commercial, policy.PaymentRecipientRef, policy.PlatformRole, policy.FiscalResponsibilityRef, policy.RefundResponsibilityRef, beneficiary, product)
	if err != nil {
		return "", err
	}
	if err = tx.Commit(); err != nil {
		return "", err
	}
	return orderID, nil
}

// PrepareLiveEventBankAttempt persists a CREATED canonical attempt against the
// existing immutable event order and certified provider route. It is not
// called by public HTTP and cannot issue Init (the common claim rejects event
// orders). Intended for admission verification before enabling real checkout.
func (c *Checker) PrepareLiveEventBankAttempt(ctx context.Context, buyer, orderID, configID, routingPolicy string) (AcademyBankAttempt, error) {
	if !livePaidReservationsEnabled() || c == nil || c.db == nil || !academyMediaUUID(buyer) || !academyMediaUUID(orderID) || !academyMediaUUID(configID) || routingPolicy == "" {
		return AcademyBankAttempt{}, academy.ErrUnavailable
	}
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return AcademyBankAttempt{}, err
	}
	defer tx.Rollback()
	var event string
	err = tx.QueryRowContext(ctx, `SELECT e.id::text FROM orders o JOIN live_event_seat_holds h ON h.id=o.live_event_hold_id JOIN live_events e ON e.id=h.event_id
 WHERE o.id=$1::uuid AND o.direct_buyer_identity_id=$2::uuid FOR UPDATE OF e`, orderID, buyer).Scan(&event)
	if errors.Is(err, sql.ErrNoRows) {
		return AcademyBankAttempt{}, academy.ErrDenied
	}
	if err != nil {
		return AcademyBankAttempt{}, err
	}
	var a AcademyBankAttempt
	err = tx.QueryRowContext(ctx, `SELECT pa.id::text,pa.state,pa.provider_reference,o.product_id::text,o.amount_minor,o.currency,d.provider_config_id::text
 FROM orders o JOIN payment_attempts pa ON pa.order_id=o.id JOIN payment_routing_decisions d ON d.id=pa.routing_decision_id WHERE o.id=$1::uuid`, orderID).Scan(&a.AttemptID, &a.State, &a.ProviderReference, &a.ProductID, &a.AmountMinor, &a.Currency, &a.ProviderConfigID)
	if err == nil {
		if a.ProviderConfigID != configID {
			return AcademyBankAttempt{}, academy.ErrConflict
		}
		a.OrderID = orderID
		a.BuyerID = buyer
		a.Replayed = true
		return a, tx.Commit()
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return AcademyBankAttempt{}, err
	}
	var health string
	err = tx.QueryRowContext(ctx, `SELECT p.id::text,o.amount_minor,o.currency,h.id::text
 FROM orders o JOIN live_event_seat_holds seat ON seat.id=o.live_event_hold_id
 JOIN live_events e ON e.id=seat.event_id JOIN products p ON p.id=o.product_id
 JOIN commerce_bank_seller_bindings s ON s.product_owner_ref=o.product_owner_ref AND s.provider_config_id=$2::uuid AND s.revoked_at IS NULL
 JOIN payment_provider_config_versions cfg ON cfg.id=s.provider_config_id AND cfg.credential_version_ref=s.credential_version_ref
 JOIN connector_instances ci ON ci.id=cfg.provider_instance_id
 JOIN LATERAL(SELECT id,health,guardrail_action,observed_at FROM payment_provider_health_snapshots WHERE provider_config_id=cfg.id ORDER BY observed_at DESC,created_at DESC,id DESC LIMIT 1) h ON true
 WHERE o.id=$1::uuid AND seat.state='ACTIVE' AND seat.expires_at>clock_timestamp() AND e.state='PUBLISHED' AND e.starts_at>clock_timestamp()
 AND p.status='PUBLISHED' AND apgic_lock_product_scope(p.id) AND NOT apgic_account_restricted(seat.buyer_identity_id)
 AND cfg.status='ACTIVE' AND cfg.effective_from<=now() AND ci.status='ACTIVE' AND ci.provider_kind='TBANK' AND ci.capability_class='PAYMENT_PROVIDER'
 AND 'RU'=ANY(cfg.jurisdiction_codes) AND 'RUB'=ANY(cfg.currencies) AND 'BANK_CARD'=ANY(cfg.method_codes) AND 'APGIC_PAYMENT_PROVIDER'=ANY(cfg.rail_codes)
 AND h.health='HEALTHY' AND h.guardrail_action='ALLOW_NEW_ATTEMPTS' AND h.observed_at BETWEEN now()-interval '10 minutes' AND now()
 FOR UPDATE OF seat`, orderID, configID).Scan(&a.ProductID, &a.AmountMinor, &a.Currency, &health)
	if errors.Is(err, sql.ErrNoRows) {
		return AcademyBankAttempt{}, academy.ErrDenied
	}
	if err != nil {
		return AcademyBankAttempt{}, err
	}
	route, err := academyID()
	if err != nil {
		return AcademyBankAttempt{}, err
	}
	attempt, err := academyID()
	if err != nil {
		return AcademyBankAttempt{}, err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO payment_routing_decisions(id,order_id,policy_version,provider_config_id,jurisdiction_code,selected_method_code,selected_rail_code,candidate_evidence,health_snapshot,health_snapshot_id,decided_at)
 SELECT $1::uuid,$2::uuid,$3,cfg.id,'RU','BANK_CARD','APGIC_PAYMENT_PROVIDER',
 jsonb_build_array(jsonb_build_object('provider_config_id',cfg.id,'certification_evidence_refs',cfg.certification_evidence_refs,'eligible',true)),
 jsonb_build_object('health',h.health,'guardrail_action',h.guardrail_action,'evidence_refs',h.evidence_refs,'observed_at',h.observed_at),h.id,now()
 FROM payment_provider_config_versions cfg JOIN payment_provider_health_snapshots h ON h.id=$5::uuid AND h.provider_config_id=cfg.id WHERE cfg.id=$4::uuid`, route, orderID, routingPolicy, configID, health)
	if err != nil {
		return AcademyBankAttempt{}, err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO payment_attempts(id,order_id,routing_decision_id,idempotency_key,amount_minor,currency,state,created_at,updated_at)
 VALUES($1::uuid,$2::uuid,$3::uuid,$4,$5,'RUB','CREATED',now(),now())`, attempt, orderID, route, "live-event-attempt-"+orderID, a.AmountMinor)
	if err != nil {
		return AcademyBankAttempt{}, err
	}
	a.AttemptID = attempt
	a.OrderID = orderID
	a.BuyerID = buyer
	a.ProviderConfigID = configID
	a.State = "CREATED"
	return a, tx.Commit()
}
