import type { FinanceOrderStatus } from "./generated/apgic-v1.ts";

// The two client surfaces accept the same provider-owned evidence.
const isMinor = (value: unknown): value is number =>
  typeof value === "number" && Number.isSafeInteger(value) && value >= 0;

export function isFinanceOrderStatus(value: unknown, orderID: string): value is FinanceOrderStatus {
  if (!value || typeof value !== "object") return false;
  const data = value as Partial<FinanceOrderStatus>;
  return (
    data.order_id === orderID &&
    !Object.keys(data).some(key => /balance|wallet|custody|escrow/i.test(key)) &&
    data.execution_owner === "EXTERNAL_PROVIDER" &&
    (data.commission_policy_version === undefined || typeof data.commission_policy_version === "string") &&
    (data.payout_reason_code === undefined || typeof data.payout_reason_code === "string") &&
    typeof data.currency === "string" && /^[A-Z]{3}$/.test(data.currency) &&
    isMinor(data.total_amount_minor) && isMinor(data.disputed_amount_minor) &&
    (data.platform_fee_minor === undefined || isMinor(data.platform_fee_minor)) &&
    (data.beneficiary_amount_minor === undefined || isMinor(data.beneficiary_amount_minor)) &&
    (data.platform_fee_minor === undefined || data.beneficiary_amount_minor === undefined ||
      data.platform_fee_minor + data.beneficiary_amount_minor === data.total_amount_minor) &&
    (data.payout_status !== "PROVIDER_PAID_OUT" || data.settlement_status === "PROVIDER_SETTLED") &&
    ["NOT_INSTRUCTED", "HELD", "INSTRUCTED", "PROVIDER_SETTLED"].some(value => value === data.settlement_status) &&
    ["NOT_ELIGIBLE", "AWAITING_PROVIDER_ELIGIBILITY", "BLOCKED", "INSTRUCTED", "PROVIDER_PAID_OUT"].some(value => value === data.payout_status) &&
    ["NOT_RECONCILED", "MATCHED", "MISMATCH"].some(value => value === data.reconciliation_outcome) &&
    ["NONE", "OPEN", "RESOLVED"].some(value => value === data.discrepancy_status)
  );
}
