package runtimepostgres

import (
	"context"
	"database/sql"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/persistentid"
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
		AND split_part(p.provider_reference,'/',3) ~ '^[0-9]{1,20} the single cancellation/refund transaction owner.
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
			WHERE id=$1::uuid AND state='CONFIRMED' AND starts_at>clock_timestamp()`, v.booking)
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
