package runtimepostgres

import (
	"database/sql"
	"encoding/json"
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

// A repeatable-read snapshot binds owner and cursor to exact order,
// latest routed attempt, refund and entitlement. No provider operation,
// enrollment write or payment claim is possible on this read path.
func (c *Checker) academyBankOrderStatuses(buyer, orderID, courseID, key, cursor string, limit int) ([]AcademyBankOrderStatus, error) {
	if c == nil || c.db == nil {
		return nil, academy.ErrUnavailable
	}
	ctx, cancel := academyContext()
	defer cancel()
	tx, err := c.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var allowed bool
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM identities i WHERE id=$1::uuid AND NOT apgic_account_restricted(i.id) AND NOT EXISTS(SELECT 1 FROM delete_account_requests d WHERE d.identity_id=i.id AND d.state<>'REQUESTED'))`, buyer).Scan(&allowed); err != nil {
		return nil, err
	}
	if !allowed {
		return nil, academy.ErrDenied
	}
	if cursor != "" {
		var valid bool
		if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM orders o JOIN academy_courses course ON o.offer_ref='academy/course/'||course.id::text AND course.product_id=o.product_id `+academyDirectAttemptJoin+` WHERE o.id=$2::uuid AND o.direct_buyer_identity_id=$1::uuid AND o.booking_id IS NULL)`, buyer, cursor).Scan(&valid); err != nil {
			return nil, err
		}
		if !valid {
			return nil, academy.ErrNotFound
		}
	}
	rows, err := tx.QueryContext(ctx, `SELECT o.id::text,pa.id::text,course.id::text,course.title,o.amount_minor,o.currency,o.captured_at,
 pa.state,pa.provider_reference,t.id::text,coalesce(t.state,''),capture.occurred_at,
 CASE WHEN capture.verification_id IS NOT NULL AND t.id IS NULL THEN (SELECT count(*)=1 AND coalesce(bool_and(`+academyRecoveryCandidateValidSQL+`),false) `+verifiedAcademyEntitlementRecovery+` AND v.id=capture.verification_id) ELSE false END,
 coalesce(pa.state='SUCCEEDED' AND t.state='ACTIVE' AND academy_entitlement_is_active(t.id) AND refund.state IS DISTINCT FROM 'SUCCEEDED',false),
 refund.id::text,refund.state,capture.verification_id IS NOT NULL,reversal.amount_minor IS NOT NULL,
 COALESCE((SELECT jsonb_agg(jsonb_build_object('id',n.id::text,'purpose',n.purpose,'created_at',n.created_at,'delivery_state','TRANSPORT_NOT_CONFIGURED') ORDER BY n.created_at,n.id)
 FROM notification_intents n
 WHERE n.academy_order_id=o.id AND n.recipient_identity_id=o.direct_buyer_identity_id
   AND n.purpose IN ('ACADEMY_ORDER_CREATED','ACADEMY_PAYMENT_CONFIRMED','ACADEMY_ACCESS_GRANTED','ACADEMY_REFUND_CONFIRMED')
   AND n.channel_policy_version='academy-order-transport-blocked-v1'
   AND n.channel_preferences='{"PUSH":false,"EMAIL":false,"SMS":false}'::jsonb
   AND NOT EXISTS(SELECT 1 FROM notification_deliveries d WHERE d.intent_id=n.id)
   AND NOT apgic_account_restricted(o.direct_buyer_identity_id)
   AND NOT EXISTS(SELECT 1 FROM delete_account_requests d WHERE d.identity_id=o.direct_buyer_identity_id AND d.state<>'REQUESTED')),'[]'::jsonb)::text
 FROM orders o
 JOIN academy_courses course ON o.offer_ref='academy/course/'||course.id::text AND course.product_id=o.product_id
 `+academyDirectAttemptJoin+academyDirectCaptureJoin+`
 LEFT JOIN store_entitlements t ON t.verification_id=capture.verification_id AND t.identity_id=o.direct_buyer_identity_id
 `+academyDirectRefundJoin+`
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
		var captureVerified, repairEligible bool
		var entitlementState string
		var notices string
		if err = rows.Scan(&row.OrderID, &row.AttemptID, &row.CourseID, &row.CourseTitle, &row.AmountMinor, &row.Currency, &row.OrderedAt,
			&row.PaymentState, &ref, &entitlement, &entitlementState, &row.CaptureConfirmedAt, &repairEligible, &row.EntitlementActive, &refundID, &refundState, &captureVerified, &row.RefundVerified, &notices); err != nil {
			return nil, err
		}
		if err = json.Unmarshal([]byte(notices), &row.Notices); err != nil {
			return nil, err
		}
		if row.Notices == nil {
			row.Notices = []academy.BankOrderNotice{}
		}
		row.PaymentVerified = captureVerified
		row.HasProviderReference = ref.Valid
		if entitlement.Valid {
			row.EntitlementID = entitlement.String
		}
		if refundID.Valid && refundState.Valid {
			row.RefundID, row.RefundState = refundID.String, refundState.String
		}
		row.FiscalReceiptState = academy.FiscalReceiptNotVerified
		row.RequiresReconciliation = (row.PaymentState == "SUCCEEDED" && !captureVerified) || (row.RefundState == "SUCCEEDED" && !row.RefundVerified) || row.RefundState == "SENT" || row.RefundState == "PENDING" || row.RefundState == "AMBIGUOUS" || row.PaymentState == "AMBIGUOUS" || (row.PaymentState == "SENT" && !ref.Valid)
		row.AccessRecoveryState = academy.BankOrderAccessRecoveryState(row, entitlementState, repairEligible)
		row.NextAction = academy.BankOrderNextAction(row)
		out = append(out, row)
	}
	return out, rows.Err()
}
