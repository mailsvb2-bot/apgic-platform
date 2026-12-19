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

type FinanceRequest = (url: string, init?: {
  credentials?: "include";
  headers?: Record<string, string>;
  cache?: "no-store";
  signal?: AbortSignal;
}) => Promise<{ status: number; json(): Promise<unknown> }>;

const FINANCE_STATUS_TIMEOUT_MS = 8000;

export function requireFinanceOrderStatus(value: unknown, orderID: string): FinanceOrderStatus {
  if (!isFinanceOrderStatus(value, orderID)) throw new Error("FINANCE_STATUS_INVALID");
  return value;
}

// One deadline for retrieving and decoding the provider-owned projection.
// A response whose body is still pending is not a confirmed status.
export async function readFinanceOrderStatus(
  orderID: string,
  config: { origin?: string; sessionCookie?: string } = {},
  request: FinanceRequest = (url, init) => fetch(url, init),
): Promise<FinanceOrderStatus> {
  const controller = new AbortController();
  let deadline: ReturnType<typeof setTimeout> | undefined;
  const timedOut = new Promise<never>((_, reject) => {
    deadline = setTimeout(() => {
      reject(new Error("FINANCE_STATUS_TIMEOUT"));
      controller.abort();
    }, FINANCE_STATUS_TIMEOUT_MS);
  });
  const read = async () => {
    const response = await request(`${config.origin ?? ""}/v1/finance/orders/${encodeURIComponent(orderID)}/status`, {
      credentials: "include",
      cache: "no-store",
      headers: { Accept: "application/json", ...(config.sessionCookie ? { Cookie: config.sessionCookie } : {}) },
      signal: controller.signal,
    });
    if (response.status === 401 || response.status === 403) throw new Error("FINANCE_SESSION_REQUIRED");
    if (response.status === 404) throw new Error("FINANCE_ORDER_NOT_FOUND");
    if (response.status !== 200) throw new Error("FINANCE_STATUS_UNAVAILABLE");
    return requireFinanceOrderStatus(await response.json(), orderID);
  };
  try { return await Promise.race([timedOut, read()]); }
  finally { if (deadline !== undefined) clearTimeout(deadline); }
}
