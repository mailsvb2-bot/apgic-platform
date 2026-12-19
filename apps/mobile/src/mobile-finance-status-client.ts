import { readFinanceOrderStatus, requireFinanceOrderStatus } from "../../../packages/contracts/src/finance-order-status.ts";
import type { FinanceOrderStatus } from "../../../packages/contracts/src/generated/apgic-v1";
import type { BookingClientConfig } from "./mobile-booking-client.ts";

// Owner-facing, provider-executed financial status. APGIC never holds funds:
// every label describes a provider fact or an APGIC instruction, never a
// balance, wallet or payable amount held by APGIC.
export const settlementLabels: Record<FinanceOrderStatus["settlement_status"], string> = {
  NOT_INSTRUCTED: "Расчёт ещё не начат",
  HELD: "Расчёт приостановлен до проверки",
  INSTRUCTED: "Инструкция расчёта сформирована. Провайдер ещё не подтвердил расчёт.",
  PROVIDER_SETTLED: "Провайдер подтвердил расчёт",
};
export const payoutLabels: Record<FinanceOrderStatus["payout_status"], string> = {
  NOT_ELIGIBLE: "Выплата пока недоступна",
  AWAITING_PROVIDER_ELIGIBILITY: "Ожидаем проверку провайдера",
  BLOCKED: "Провайдер не подтвердил выплату",
  INSTRUCTED: "Инструкция выплаты сформирована. Провайдер ещё не подтвердил выплату.",
  PROVIDER_PAID_OUT: "Провайдер подтвердил выплату",
};
export function describePayout(status: Pick<FinanceOrderStatus, "payout_status" | "payout_reason_code">): string {
  return status.payout_status === "BLOCKED" && status.payout_reason_code === "PAYOUT_PROVIDER_REJECTED"
    ? "Провайдер сообщил об отказе в выплате"
    : payoutLabels[status.payout_status];
}
export const reconciliationLabels: Record<FinanceOrderStatus["reconciliation_outcome"], string> = {
  NOT_RECONCILED: "Сверка ещё не проводилась",
  MATCHED: "Сверка с провайдером сошлась",
  MISMATCH: "Обнаружено расхождение; им занимается финансовая служба",
};
export const discrepancyLabels: Record<FinanceOrderStatus["discrepancy_status"], string> = {
  NONE: "Расхождений нет",
  OPEN: "Расхождение на разборе у финансовой службы",
  RESOLVED: "Расхождение закрыто с подтверждением",
};

export const requireOwnedFinanceStatus = requireFinanceOrderStatus;

export async function readOwnedFinanceStatus(
  config: BookingClientConfig,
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
  return readFinanceOrderStatus(orderID, { origin: origin.origin, sessionCookie: config.sessionCookie }, request);
}

export function formatMinor(minor: number, currency: string): string {
  const whole = Math.trunc(minor / 100);
  const fraction = String(Math.abs(minor % 100)).padStart(2, "0");
  return `${whole.toLocaleString("ru-RU")},${fraction} ${currency}`;
}
