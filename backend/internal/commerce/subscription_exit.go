package commerce

import "github.com/mailsvb2-bot/apgic-platform/backend/internal/payments"

// SubscriptionExitInstruction describes external billing management, not cancellation.
type SubscriptionExitInstruction struct {
	EntitlementID           string `json:"entitlement_id"`
	Action                  string `json:"action"`
	ManagementTarget        string `json:"management_target"`
	BillingCancelledByAPGIC bool   `json:"billing_cancelled_by_apgic"`
	ReasonCode              string `json:"reason_code"`
}

func SubscriptionExit(entitlementID string, method payments.MethodCode) SubscriptionExitInstruction {
	out := SubscriptionExitInstruction{
		EntitlementID: entitlementID, Action: "MANAGE_EXTERNALLY",
		ReasonCode: "EXTERNAL_STORE_SUBSCRIPTION_ACTIVE",
	}
	switch method {
	case payments.MethodAppleIAP:
		out.ManagementTarget = "https://apps.apple.com/account/subscriptions"
	case payments.MethodGooglePlayBilling:
		out.ManagementTarget = "https://play.google.com/store/account/subscriptions"
	default:
		out.Action = "CONFIG_REQUIRED"
		out.ReasonCode = "STORE_MANAGEMENT_TARGET_UNKNOWN"
	}
	return out
}
