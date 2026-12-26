package runtimepostgres

import (
	"database/sql"
	"strings"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/academy"
)

type AcademyBankOrderStatus = academy.BankOrderStatus

func (c *Checker) AcademyReadBankOrderStatus(buyer, orderID string) (AcademyBankOrderStatus, error) {
	if !academyMediaUUID(buyer) || !academyMediaUUID(orderID) {
		return AcademyBankOrderStatus{}, academy.ErrInvalid
	}
	return c.academyReadBankOrderStatus(buyer, orderID, "", "")
}

// The signed buyer may recover by course without any device-local key. A
// supplied legacy key remains an exact lookup and cannot broaden identity scope.
func (c *Checker) AcademyRecoverBankOrderStatus(buyer, courseID, key string) (AcademyBankOrderStatus, error) {
	if !academyMediaUUID(buyer) || !academyMediaUUID(courseID) || (key != "" && (len(key) < 8 || len(key) > 128 ||
		strings.Trim(key, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789._~-") != "")) {
		return AcademyBankOrderStatus{}, academy.ErrInvalid
	}
	return c.academyReadBankOrderStatus(buyer, "", courseID, key)
}

func (c *Checker) AcademyBankOrderHistory(buyer, cursor string) (academy.BankOrderHistory, error) {
	if !academyMediaUUID(buyer) || (cursor != "" && !academyMediaUUID(cursor)) {
		return academy.BankOrderHistory{}, academy.ErrInvalid
	}
	rows, err := c.academyBankOrderStatuses(buyer, "", "", "", cursor, 51)
	if err != nil {
		return academy.BankOrderHistory{}, err
	}
	result := academy.BankOrderHistory{IdentityID: buyer, Orders: rows}
	if len(rows) > 50 {
		result.Orders = rows[:50]
		result.NextCursor = rows[49].OrderID
	}
	return result, nil
}

func (c *Checker) academyReadBankOrderStatus(buyer, orderID, courseID, key string) (AcademyBankOrderStatus, error) {
	rows, err := c.academyBankOrderStatuses(buyer, orderID, courseID, key, "", 1)
	if err != nil {
		return AcademyBankOrderStatus{}, err
	}
	if len(rows) == 0 {
		return AcademyBankOrderStatus{}, academy.ErrNotFound
	}
	return rows[0], nil
}

// A single PostgreSQL statement gives the order, latest routed attempt,
// refund and entitlement under the same MVCC snapshot. No provider operation,
// enrollment write or payment claim is possible on this read path.
func (c *Checker) academyBankOrderStatuses(buyer, orderID, courseID, key, cursor string, limit int) ([]AcademyBankOrderStatus, error) {
	if c == nil || c.db == nil {
		return nil, academy.ErrUnavailable
	}
	ctx, cancel := academyContext()
	defer cancel()
	rows, err := c.db.QueryContext(ctx, `SELECT o.id::text,course.id::text,course.title,o.amount_minor,o.currency,o.captured_at,
 pa.state,pa.provider_reference,t.id::text,
 coalesce(pa.state='SUCCEEDED' AND t.state='ACTIVE' AND academy_entitlement_is_active(t.id) AND refund.state IS DISTINCT FROM 'SUCCEEDED',false),
 refund.id::text,refund.state
 FROM orders o
 JOIN academy_courses course ON o.offer_ref='academy/course/'||course.id::text AND course.product_id=o.product_id
 JOIN LATERAL (SELECT attempt.* FROM payment_attempts attempt
 JOIN payment_routing_decisions r ON r.id=attempt.routing_decision_id
 JOIN payment_provider_config_versions cfg ON cfg.id=r.provider_config_id
 JOIN connector_instances ci ON ci.id=cfg.provider_instance_id
 WHERE attempt.order_id=o.id AND ci.provider_kind='TBANK'
 AND r.selected_rail_code='APGIC_PAYMENT_PROVIDER' AND r.selected_method_code='BANK_CARD'
 ORDER BY attempt.created_at DESC,attempt.id DESC LIMIT 1) pa ON true
 LEFT JOIN store_transaction_verifications sv ON sv.payment_attempt_id=pa.id
 LEFT JOIN store_entitlements t ON t.verification_id=sv.id AND t.identity_id=o.direct_buyer_identity_id
 LEFT JOIN LATERAL (SELECT rr.id,rr.state FROM refund_requests rr
 WHERE rr.order_id=o.id AND rr.original_payment_attempt_id=pa.id AND rr.booking_id IS NULL
 ORDER BY rr.created_at DESC,rr.id DESC LIMIT 1) refund ON true
 WHERE o.direct_buyer_identity_id=$1::uuid AND o.booking_id IS NULL
 AND ($2='' OR o.id=NULLIF($2,'')::uuid)
 AND ($3='' OR course.id=NULLIF($3,'')::uuid)
 AND ($4='' OR o.direct_checkout_idempotency_key=$4)
 AND ($5='' OR (o.captured_at,o.id)<(SELECT previous.captured_at,previous.id FROM orders previous
 WHERE previous.id=NULLIF($5,'')::uuid AND previous.direct_buyer_identity_id=$1::uuid AND previous.booking_id IS NULL))
 ORDER BY o.captured_at DESC,o.id DESC LIMIT $6`, buyer, orderID, courseID, key, cursor, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]AcademyBankOrderStatus, 0)
	for rows.Next() {
		var row AcademyBankOrderStatus
		var ref, entitlement, refundID, refundState sql.NullString
		if err = rows.Scan(&row.OrderID, &row.CourseID, &row.CourseTitle, &row.AmountMinor, &row.Currency, &row.OrderedAt,
			&row.PaymentState, &ref, &entitlement, &row.EntitlementActive, &refundID, &refundState); err != nil {
			return nil, err
		}
		row.HasProviderReference = ref.Valid
		if entitlement.Valid {
			row.EntitlementID = entitlement.String
		}
		if refundID.Valid && refundState.Valid {
			row.RefundID, row.RefundState = refundID.String, refundState.String
		}
		row.RequiresReconciliation = row.RefundState == "SENT" || row.RefundState == "PENDING" || row.RefundState == "AMBIGUOUS" || row.PaymentState == "AMBIGUOUS" || (row.PaymentState == "SENT" && !ref.Valid)
		row.NextAction = academy.BankOrderNextAction(row)
		out = append(out, row)
	}
	return out, rows.Err()
}
