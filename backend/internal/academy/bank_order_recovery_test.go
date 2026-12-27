package academy

import "testing"

func TestBankOrderAccessRecoveryExactStates(t *testing.T) {
	paid := BankOrderStatus{PaymentState: "SUCCEEDED", PaymentVerified: true}
	for _, tc := range []struct {
		row         BankOrderStatus
		entitlement string
		eligible    bool
		want        string
	}{
		{BankOrderStatus{PaymentState: "SENT"}, "", false, "PAYMENT_NOT_VERIFIED"},
		{BankOrderStatus{PaymentState: "SUCCEEDED"}, "", true, "REVIEW_REQUIRED"},
		{paid, "", true, "RESTORE_ELIGIBLE"}, {paid, "", false, "REVIEW_REQUIRED"},
		{paid, "REVOKED", true, "ACCESS_REVOKED"}, {paid, "EXPIRED", true, "ACCESS_EXPIRED"},
		{BankOrderStatus{PaymentState: "SUCCEEDED", PaymentVerified: true, EntitlementActive: true}, "ACTIVE", false, "ACCESS_ACTIVE"},
		{BankOrderStatus{PaymentState: "SUCCEEDED", PaymentVerified: true, RefundState: "PENDING", EntitlementActive: true}, "ACTIVE", true, "REFUND_PENDING"},
		{BankOrderStatus{PaymentState: "SUCCEEDED", PaymentVerified: true, RefundState: "SUCCEEDED", RefundVerified: true}, "REVOKED", true, "REFUNDED"},
		{BankOrderStatus{PaymentState: "SUCCEEDED", PaymentVerified: true, RefundState: "SUCCEEDED"}, "REVOKED", true, "REVIEW_REQUIRED"},
	} {
		if got := BankOrderAccessRecoveryState(tc.row, tc.entitlement, tc.eligible); got != tc.want {
			t.Fatalf("%+v %s got %s want %s", tc.row, tc.entitlement, got, tc.want)
		}
	}
}
