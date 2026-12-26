package runtimepostgres

import (
	"database/sql"
	"errors"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/academy"
)

// AcademyClaimBankInit atomically reserves the ONE external Init call for the
// persisted canonical attempt. Caller MUST commit this SENT transition before
// doing any network I/O. A replay is never allowed to reissue Init, including
// after a timeout, crash, or an uncertain provider response.
// A missing PaymentId remains explicitly SENT/unknown for reconciliation.
func (c *Checker) AcademyClaimBankInit(buyer, orderID, attemptID string) error {
	if !academyMediaUUID(buyer) || !academyMediaUUID(orderID) || !academyMediaUUID(attemptID) {
		return academy.ErrInvalid
	}
	return c.claimBankInit(buyer, orderID, attemptID, "", false)
}

// claimBankInit is the shared irreversible Init boundary. Live consultation
// claims additionally lock the booking and the approved seller binding.
func (c *Checker) claimBankInit(buyer, orderID, attemptID, terminal string, consultation bool) error {
	ctx, cancel, tx, err := academyBegin(c)
	defer cancel()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if consultation {
		var locked string
		err = tx.QueryRowContext(ctx, `SELECT b.id::text FROM orders o
			JOIN bookings b ON b.id=o.booking_id
			JOIN booking_slots s ON s.id=b.slot_id
			WHERE o.id=$1::uuid AND b.client_identity_id=$2::uuid
			AND s.tenant_scope='specialist/live' AND b.state='PENDING_PAYMENT'
			AND b.hold_expires_at>clock_timestamp() AND b.starts_at>clock_timestamp()
			AND NOT apgic_account_restricted(b.client_identity_id)
			AND NOT apgic_account_restricted(s.specialist_identity_id)
			FOR UPDATE OF b`, orderID, buyer).Scan(&locked)
		if errors.Is(err, sql.ErrNoRows) {
			return academy.ErrDenied
		}
		if err != nil {
			return err
		}
		if terminal == "" {
			return academy.ErrDenied
		}
	}
	if !consultation {
		var author, productID string
		err = tx.QueryRowContext(ctx, `SELECT c.author_id::text,o.product_id::text
         FROM orders o JOIN academy_courses c ON c.product_id=o.product_id AND o.offer_ref='academy/course/'||c.id::text
         JOIN products p ON p.id=o.product_id AND p.status='PUBLISHED'
         WHERE o.id=$1::uuid AND o.direct_buyer_identity_id=$2::uuid AND o.booking_id IS NULL AND o.live_event_hold_id IS NULL`, orderID, buyer).Scan(&author, &productID)
		if errors.Is(err, sql.ErrNoRows) {
			return academy.ErrDenied
		}
		if err != nil {
			return err
		}
		if err = academyCommercialParties(ctx, tx, buyer, author); err != nil {
			return err
		}
		var scopeActive bool
		if err = tx.QueryRowContext(ctx, `SELECT apgic_lock_product_scope($1::uuid)`, productID).Scan(&scopeActive); err != nil {
			return err
		}
		if !scopeActive {
			return academy.ErrDenied
		}
	}
	// Recheck the exact approved seller binding inside the one-shot claim.
	// A revocation committing before this lock denies new external Init.
	var binding string
	err = tx.QueryRowContext(ctx, `SELECT seller.id::text
            FROM orders o JOIN payment_attempts pa ON pa.order_id=o.id
            JOIN payment_routing_decisions route ON route.id=pa.routing_decision_id
            JOIN payment_provider_config_versions cfg ON cfg.id=route.provider_config_id
            JOIN connector_instances ci ON ci.id=cfg.provider_instance_id
            JOIN commerce_bank_seller_bindings seller ON seller.product_owner_ref=o.product_owner_ref
            AND seller.provider_config_id=cfg.id AND seller.credential_version_ref=cfg.credential_version_ref
            WHERE o.id=$1::uuid AND pa.id=$2::uuid AND ($3='' OR seller.terminal_key=$3)
            AND seller.revoked_at IS NULL AND cfg.status='ACTIVE' AND cfg.effective_from<=now() AND ci.status='ACTIVE'
            AND ci.provider_kind='TBANK' AND ci.capability_class='PAYMENT_PROVIDER'
            AND EXISTS(SELECT 1 FROM payment_provider_health_snapshots h WHERE h.id=(SELECT x.id FROM payment_provider_health_snapshots x WHERE x.provider_config_id=cfg.id ORDER BY x.observed_at DESC,x.created_at DESC,x.id DESC LIMIT 1)
              AND h.health='HEALTHY' AND h.guardrail_action='ALLOW_NEW_ATTEMPTS' AND h.observed_at BETWEEN now()-interval '10 minutes' AND now())
            FOR SHARE OF seller,cfg,ci`, orderID, attemptID, terminal).Scan(&binding)
	if errors.Is(err, sql.ErrNoRows) {
		return academy.ErrDenied
	}
	if err != nil {
		return err
	}
	var state string
	var prior sql.NullString
	err = tx.QueryRowContext(ctx, `SELECT pa.state,pa.provider_reference
 FROM payment_attempts pa JOIN orders o ON o.id=pa.order_id
 JOIN payment_routing_decisions route ON route.id=pa.routing_decision_id
 JOIN payment_provider_config_versions cfg ON cfg.id=route.provider_config_id
 JOIN connector_instances ci ON ci.id=cfg.provider_instance_id
 WHERE pa.id=$1::uuid AND o.id=$2::uuid
  AND ((NOT $4::boolean AND o.direct_buyer_identity_id=$3::uuid AND o.booking_id IS NULL)
    OR ($4::boolean AND EXISTS(SELECT 1 FROM bookings b
       WHERE b.id=o.booking_id AND b.client_identity_id=$3::uuid)))
  AND ci.provider_kind='TBANK'
  AND route.selected_rail_code='APGIC_PAYMENT_PROVIDER'
  AND route.selected_method_code='BANK_CARD'
 FOR UPDATE OF pa`, attemptID, orderID, buyer, consultation).Scan(&state, &prior)
	if errors.Is(err, sql.ErrNoRows) {
		return academy.ErrDenied
	}
	if err != nil {
		return err
	}
	if state != "CREATED" || prior.Valid {
		return academy.ErrConflict
	}
	result, err := tx.ExecContext(ctx, `UPDATE payment_attempts
 SET state='SENT',updated_at=now()
 WHERE id=$1::uuid AND order_id=$2::uuid AND state='CREATED'
 AND provider_reference IS NULL`, attemptID, orderID)
	if err != nil {
		return err
	}
	if n, _ := result.RowsAffected(); n != 1 {
		return academy.ErrConflict
	}
	return tx.Commit()
}
