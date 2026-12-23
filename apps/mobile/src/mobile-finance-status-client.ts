import { readFinanceOrderStatus, requireFinanceOrderStatus } from "../../../packages/contracts/src/finance-order-status.ts";
import type { FinanceOrderStatus } from "../../../packages/contracts/src/generated/apgic-v1";
import type { BookingClientConfig } from "./mobile-booking-client.ts";

// Owner-facing, provider-executed financial status. APGIC never holds funds:
// every label describes a provider fact or an APGIC instruction, never a
// balance, wallet or payable amount held by APGIC.
export { FINANCE_STATUS_REFRESH_MS, beneficiaryAmountLabel, describePayout, describeSettlement, payoutLabels, reconciliationLabels } from "../../../packages/contracts/src/finance-order-status.ts";
export const discrepancyLabels: Record<FinanceOrderStatus["discrepancy_status"], string> = {
  NONE: "Расхождений нет",
  OPEN: "Расхождение на разборе у финансовой службы",
  RESOLVED: "Расхождение закрыто с подтверждением",
};

export const requireOwnedFinanceStatus = requireFinanceOrderStatus;

export async function readOwnedFinanceStatus(
  config: BookingClientConfig & { signal?: AbortSignal },
  orderID: string,
  request?: Parameters<typeof readFinanceOrderStatus>[2],
): Promise<FinanceOrderStatus> {
  if (!orderID.trim() || /[/?#]/.test(orderID)) throw new Error("FINANCE_ORDER_ID_INVALID");
  let origin: URL;
  try { origin = new URL(config.baseURL); } catch { throw new Error("FINANCE_ORIGIN_INVALID"); }
  const local = origin.protocol === "http:" && (origin.hostname === "localhost" || origin.hostname === "127.0.0.1");
  if ((origin.protocol !== "https:" && !local) || origin.username || origin.password ||
      origin.search || origin.hash || (origin.pathname && origin.pathname !== "/")) {
    throw new Error("FINANCE_ORIGIN_INVALID");
  }
  return readFinanceOrderStatus(orderID, { origin: origin.origin, sessionCookie: config.sessionCookie, signal: config.signal }, request);
}

export { formatFinanceMinor as formatMinor } from "../../../packages/contracts/src/finance-money.ts";
