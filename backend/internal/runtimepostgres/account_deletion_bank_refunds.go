package runtimepostgres

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/persistentid"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/specialist"
)

// Only withdraw future, undelivered consultations when the specialist
// deletes their account. The customer is entitled to the entire captured
// amount. Never infer a refund policy for a buyer's voluntary cancellation,
// an in-progress consultation, or an unsupported payment provider.
func requestDeletionSpecialistBankRefundsTx(ctx context.Context, tx *sql.Tx, owner string) error {
	return requestUndeliveredBankRefundsTx(ctx, tx, owner, "", owner, "deletion-specialist-undelivered-v1", "SPECIALIST_ACCOUNT_DELETION", "CONFIRMED_SPECIALIST_ACCOUNT_DELETION", "deletion")
}

// undeliveredBankRefundCandidatesSQL is shared by the operator projection and
// the transactional refund owner. Only the latter locks and changes records.
const undeliveredBankRefundCandidatesSQL = `
		FROM bookings b JOIN booking_slots s ON s.id=b.slot_id
		JOIN orders o ON o.booking_id=b.id
		JOIN payment_attempts p ON p.order_id=o.id
		JOIN payment_routing_decisions route ON route.id=p.routing_decision_id
		JOIN payment_provider_config_versions cfg ON cfg.id=route.provider_config_id
		JOIN connector_instances ci ON ci.id=cfg.provider_instance_id
		JOIN academy_bank_seller_bindings seller ON seller.provider_config_id=cfg.id
			AND seller.product_owner_ref=o.product_owner_ref AND seller.credential_version_ref=cfg.credential_version_ref
		JOIN payment_effects e ON e.attempt_id=p.id AND e.effect_kind='CAPTURED'
		JOIN payment_webhook_receipts receipt ON receipt.id=e.receipt_id AND receipt.signature_verified
		WHERE b.state='CONFIRMED' AND b.starts_at>clock_timestamp()
		AND apgic_reschedule_media_idle(b.id)
		AND p.state='SUCCEEDED' AND p.amount_minor=o.amount_minor AND p.currency='RUB' AND o.currency='RUB'
		AND ci.provider_kind='TBANK' AND ci.status='ACTIVE' AND cfg.status='ACTIVE'
		AND seller.revoked_at IS NULL AND split_part(p.provider_reference,'/',1)='tbank'
		AND split_part(p.provider_reference,'/',2)=seller.terminal_key
		AND split_part(p.provider_reference,'/',3) ~ '^[0-9]{1,20}$'
		AND p.provider_reference='tbank/'||seller.terminal_key||'/'||split_part(p.provider_reference,'/',3)
		AND route.selected_rail_code='APGIC_PAYMENT_PROVIDER' AND route.selected_method_code='BANK_CARD'
		AND NOT EXISTS(SELECT 1 FROM refund_requests r WHERE r.original_payment_attempt_id=p.id)
		AND NOT EXISTS(SELECT 1 FROM payment_attempts other
			WHERE other.order_id=o.id AND other.id<>p.id
			AND other.state IN ('CREATED','SENT','PENDING','AMBIGUOUS','SUCCEEDED'))
`

// requestUndeliveredBankRefundsTx is the single cancellation/refund transaction owner.
// Exactly one selector is supplied: specialist account withdrawal or explicit booking.
func requestUndeliveredBankRefundsTx(ctx context.Context, tx *sql.Tx, owner, bookingID, actor, policy, reasonCode, auditReason, namespace string) error {
	rows, err := tx.QueryContext(ctx, `SELECT b.id::text,o.id::text,p.id::text,cfg.id::text,p.amount_minor`+undeliveredBankRefundCandidatesSQL+`
		AND (($1<>'' AND s.specialist_identity_id::text=$1) OR ($2<>'' AND b.id::text=$2))
		ORDER BY b.id FOR UPDATE OF b,p`, owner, bookingID)
	if err != nil {
		return err
	}
	type candidate struct {
		booking, order, attempt, config string
		amount                          int64
	}
	var candidates []candidate
	for rows.Next() {
		var v candidate
		if err = rows.Scan(&v.booking, &v.order, &v.attempt, &v.config, &v.amount); err != nil {
			rows.Close()
			return err
		}
		candidates = append(candidates, v)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	if bookingID != "" && len(candidates) != 1 {
		return errAdminCancellationUnavailable
	}
	for _, v := range candidates {
		result, err := tx.ExecContext(ctx, `UPDATE bookings SET state='CANCELLED',updated_at=GREATEST(now(),updated_at)
			WHERE id=$1::uuid AND state='CONFIRMED' AND starts_at>clock_timestamp()
			AND apgic_reschedule_media_idle(id)`, v.booking)
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if n != 1 {
			if bookingID != "" {
				return errAdminCancellationUnavailable
			}
			continue
		}
		id, err := persistentid.FromRef(namespace+"-bank-refund", v.attempt)
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO refund_requests
			(id,booking_id,order_id,original_payment_attempt_id,original_provider_config_id,
			amount_minor,currency,policy_version,policy_decision,reason_code,idempotency_key,
			execution_owner,state,created_at,updated_at)
			VALUES($1::uuid,$2::uuid,$3::uuid,$4::uuid,$5::uuid,$6,'RUB',
			$7,'ALLOW',$8,
			$9,'EXTERNAL_PROVIDER','REQUESTED',now(),now())`,
			id, v.booking, v.order, v.attempt, v.config, v.amount, policy, reasonCode, namespace+":"+v.attempt); err != nil {
			return err
		}
		auditID, err := persistentid.New()
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO audit_records
			(id,actor_id,action,scope,resource_ref,new_state,reason,policy_version,correlation_id)
			VALUES($1::uuid,$2,'BOOKING_WITHDRAWAL','BOOKING',$3,
			jsonb_build_object('state','CANCELLED','refund_request_id',$4::text),
			$5,$6,$7)`,
			auditID, actor, "booking:"+v.booking, id, auditReason, policy, namespace+"-bank-refund:"+id); err != nil {
			return err
		}
	}
	return nil
}

// ApproveBookingNoShowRefund records a full refund authorization for a proven
// specialist or platform failure. It does not call the payment provider.
func (c *Checker) ApproveBookingNoShowRefund(ctx context.Context, actor, bookingID, reason, code string, expectedRevision int64, key [32]byte, now time.Time) error {
	reason = strings.TrimSpace(reason)
	if !feedbackUUID.MatchString(actor) || !feedbackUUID.MatchString(bookingID) || len(reason) < 10 || len(reason) > 500 || expectedRevision < 0 || key == ([32]byte{}) {
		return specialist.ErrOfferNotAuthorized
	}
	ctx, cancel := context.WithTimeout(ctx, specialistWriteTimeout)
	defer cancel()
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = authorizePlatformAdminRead(ctx, tx, actor, "booking-no-show/"+bookingID); err != nil {
		return err
	}
	var locked string
	err = tx.QueryRowContext(ctx, `SELECT b.id::text FROM bookings b JOIN booking_slots s ON s.id=b.slot_id
		WHERE b.id=$1::uuid AND b.state='NO_SHOW' AND b.client_identity_id<>$2::uuid
		AND s.specialist_identity_id<>$2::uuid AND s.tenant_scope='specialist/live' FOR UPDATE OF b`, bookingID, actor).Scan(&locked)
	if errors.Is(err, sql.ErrNoRows) {
		return specialist.ErrOfferNotAuthorized
	}
	if err != nil {
		return err
	}
	var responsibility string
	var revision int64
	var source []byte
	err = tx.QueryRowContext(ctx, `SELECT responsibility,revision,source_set FROM booking_no_show_responsibility
		WHERE booking_id=$1::uuid AND responsibility IN ('SPECIALIST','PLATFORM')`, bookingID).Scan(&responsibility, &revision, &source)
	if errors.Is(err, sql.ErrNoRows) {
		return specialist.ErrSlotConflict
	}
	if err != nil {
		return err
	}
	if revision != expectedRevision {
		return specialist.ErrSlotConflict
	}
	var order, attempt, config string
	var amount int64
	candidates := strings.Replace(undeliveredBankRefundCandidatesSQL,
		"WHERE b.state='CONFIRMED' AND b.starts_at>clock_timestamp()\n\t\tAND apgic_reschedule_media_idle(b.id)",
		"WHERE b.state='NO_SHOW' AND b.ends_at<=now() AND NOT EXISTS(SELECT 1 FROM consultation_sessions cs WHERE cs.booking_id=b.id AND cs.state='COMPLETED')", 1)
	err = tx.QueryRowContext(ctx, `SELECT o.id::text,p.id::text,cfg.id::text,p.amount_minor`+candidates+`
		AND b.id=$1::uuid AND NOT EXISTS(SELECT 1 FROM finance_settlement_instructions f WHERE f.order_id=o.id)
		FOR UPDATE OF p`, bookingID).Scan(&order, &attempt, &config, &amount)
	if errors.Is(err, sql.ErrNoRows) {
		return specialist.ErrSlotConflict
	}
	if err != nil {
		return err
	}
	if err = consumeModeratorProofTx(ctx, tx, actor, code, key, now); err != nil {
		return err
	}
	id, err := persistentid.FromRef("no-show-bank-refund", attempt)
	if err != nil {
		return err
	}
	audit, err := persistentid.New()
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO audit_records
		(id,actor_id,action,scope,resource_ref,new_state,reason,policy_version,correlation_id)
		VALUES($1::uuid,$2,'platform.admin.booking.no-show.refund','apgic/platform-admin',$3,
		jsonb_build_object('refund_id',$4::text,'attempt_id',$5::text,'revision',$6::bigint,'responsibility',$7::text),
		$8,'booking-no-show-refund-v1',$9)`, audit, actor, "booking-no-show/"+bookingID, id, attempt, revision, responsibility, reason, "no-show-refund:"+id); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO booking_no_show_refund_approvals
		(refund_id,booking_id,attempt_id,audit_id,revision,responsibility,source_set)
		VALUES($1::uuid,$2::uuid,$3::uuid,$4::uuid,$5,$6,$7::jsonb)`, id, bookingID, attempt, audit, revision, responsibility, string(source)); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO refund_requests
		(id,booking_id,order_id,original_payment_attempt_id,original_provider_config_id,
		amount_minor,currency,policy_version,policy_decision,reason_code,idempotency_key,execution_owner,state,created_at,updated_at)
		VALUES($1::uuid,$2::uuid,$3::uuid,$4::uuid,$5::uuid,$6,'RUB','booking-no-show-refund-v1','ALLOW',
		'CONFIRMED_NO_SHOW_REFUND',$7,'EXTERNAL_PROVIDER','REQUESTED',now(),now())`, id, bookingID, order, attempt, config, amount, "no-show:"+attempt); err != nil {
		return err
	}
	return tx.Commit()
}
