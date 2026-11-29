package commerce

import (
	"testing"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/payments"
)

func TestSubscriptionExitUsesVerifiedMethod(t *testing.T) {
	for _, tc := range []struct {
		method payments.MethodCode
		action string
		target string
	}{
		{payments.MethodAppleIAP, "MANAGE_EXTERNALLY", "https://apps.apple.com/account/subscriptions"},
		{payments.MethodGooglePlayBilling, "MANAGE_EXTERNALLY", "https://play.google.com/store/account/subscriptions"},
		{payments.MethodBankCard, "CONFIG_REQUIRED", ""},
		{"", "CONFIG_REQUIRED", ""},
	} {
		got := SubscriptionExit("entitlement", tc.method)
		if got.EntitlementID != "entitlement" || got.Action != tc.action ||
			got.ManagementTarget != tc.target || got.BillingCancelledByAPGIC || got.ReasonCode == "" {
			t.Fatalf("method %q: unexpected instruction %+v", tc.method, got)
		}
	}
}
