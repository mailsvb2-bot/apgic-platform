import type { FinanceOrderStatus } from "./generated/apgic-v1.ts";

// Foreground refresh is a bounded read of the existing provider-owned status.
export const FINANCE_STATUS_REFRESH_MS = 60_000;

// The two client surfaces accept the same provider-owned evidence.
const isMinor = (value: unknown): value is number =>
  typeof value === "number" && Number.isSafeInteger(value) && value >= 0;

const SETTLEMENT_LABELS: Record<FinanceOrderStatus["settlement_status"], string> = {
  NOT_INSTRUCTED: "Расчёт ещё не сформирован",
  HELD: "Расчёт приостановлен. Последняя причина не подтверждена.",
  INSTRUCTED: "Инструкция расчёта сформирована. Провайдер ещё не подтвердил расчёт.",
  PROVIDER_SETTLED: "Провайдер подтвердил расчёт",
};

export function describeSettlement(
  status: Pick<FinanceOrderStatus, "settlement_status" | "settlement_hold_reasons">,
): string {
  if (status.settlement_status !== "HELD") return SETTLEMENT_LABELS[status.settlement_status];
  const reasons = status.settlement_hold_reasons ?? [];
  // Holds are recorded over time; only a completed refund is terminal here.
  // Never present a historical pending refund as the bank's current status.
  if (reasons.includes("REFUNDED_BEFORE_SETTLEMENT")) return "Провайдер подтвердил возврат до расчёта. Инструкция расчёта не сформирована.";
  if (reasons.includes("REFUND_PENDING")) return "Расчёт приостановлен: ранее ожидалось подтверждение возврата. Текущий статус возврата здесь не подтверждён.";
  if (reasons.some(reason => reason === "POLICY_NOT_CONFIGURED" || reason === "POLICY_SNAPSHOT_MISMATCH")) {
    return "Расчёт приостановлен. Зафиксирована проблема с правилами комиссии.";
  }
  if (reasons.some(reason => reason === "PROVIDER_PROFILE_MISSING" || reason === "PROVIDER_CAPABILITY_MISSING" ||
      reason === "PROVIDER_AFFINITY_VIOLATION")) {
    return "Расчёт приостановлен. Зафиксирована проблема с настройкой платёжного провайдера.";
  }
  return SETTLEMENT_LABELS.HELD;
}

export function beneficiaryAmountLabel(status: Pick<FinanceOrderStatus, "payout_status">): string {
  if (status.payout_status === "PROVIDER_PAID_OUT") return "Провайдер выплатил специалисту";
  return "Рассчитанная доля специалиста";
}

// The reason belongs to the provider-owned projection. Unknown or absent
// block reasons cannot be presented as a bank rejection.
export const payoutLabels: Record<FinanceOrderStatus["payout_status"], string> = {
  NOT_ELIGIBLE: "Выплата недоступна до расчёта",
  AWAITING_PROVIDER_ELIGIBILITY: "Ожидаем подтверждения провайдером условий выплаты",
  BLOCKED: "Выплата приостановлена. Причина пока не подтверждена.",
  INSTRUCTED: "Инструкция выплаты сформирована. Провайдер ещё не подтвердил выплату.",
  PROVIDER_PAID_OUT: "Провайдер подтвердил выплату",
};

export function describePayout(status: Pick<FinanceOrderStatus, "payout_status" | "payout_reason_code">): string {
  if (status.payout_status === "INSTRUCTED" && status.payout_reason_code === "PAYOUT_BANK_READBACK_PENDING") return "Банк принял запрос на выплату. Исполнение ещё не подтверждено.";
  if (status.payout_status === "BLOCKED") {
    switch (status.payout_reason_code) {
      case "PAYOUT_INCOMING_REFERENCE_REUSED": return "Получено подтверждение входящего платежа вместо выплаты. Финансовая служба должна проверить сведения.";
      case "PAYOUT_RECEIPT_REFERENCE_CONFLICT": return "Подтверждение выплаты относится к нескольким расчётам. Финансовая служба должна проверить сведения.";
      case "PAYOUT_BANK_FINAL_STATUS_CONFLICT": return "Банк сообщил противоречивые окончательные статусы выплаты. Финансовая служба должна проверить сведения.";
      case "PAYOUT_BANK_READBACK_UNVERIFIED": return "Не подтверждён окончательный статус выплаты в банке. Финансовая служба должна проверить сведения.";
      case "PAYOUT_PROVIDER_REJECTED": return "Провайдер сообщил об отказе в выплате";
      case "PAYOUT_PROVIDER_ELIGIBILITY_REVOKED": return "Провайдер отозвал подтверждение условий выплаты. Сведений об исполнении пока нет.";
      case "PAYOUT_ZERO_BENEFICIARY": return "По этому расчёту нет суммы к выплате.";
      case "PAYOUT_REFUND_BLOCKED": return "Выплата приостановлена: по заказу есть возврат.";
      case "PAYOUT_SETTLEMENT_EVIDENCE_MISSING": return "Выплата ждёт подтверждения расчёта от провайдера.";
      case "PAYOUT_PROVIDER_CAPABILITY_MISSING": return "Этот платёжный провайдер не поддерживает выплату по заказу.";
      case "PAYOUT_PROVIDER_ELIGIBILITY_NOT_CONFIRMED": return "Провайдер ещё не подтвердил, что по заказу возможна выплата.";
    }
  }
  return payoutLabels[status.payout_status];
}

// A historic reconciliation can cease to be valid. This status only
// describes the current authorized result, not whether a check ever ran.
export const reconciliationLabels: Record<FinanceOrderStatus["reconciliation_outcome"], string> = {
  NOT_RECONCILED: "Нет подтверждённого результата сверки",
  MATCHED: "Сверка с провайдером сошлась",
  MISMATCH: "Обнаружено расхождение; им занимается финансовая служба",
};

export function isFinanceOrderStatus(value: unknown, orderID: string): value is FinanceOrderStatus {
  if (!value || typeof value !== "object") return false;
  const data = value as Partial<FinanceOrderStatus>;
  const hasSettlementInstruction = data.settlement_status === "INSTRUCTED" ||
    data.settlement_status === "PROVIDER_SETTLED";
  const fee = data.platform_fee_minor;
  const beneficiary = data.beneficiary_amount_minor;
  // The backend writes the calculation as one instruction. A partial pair
  // has no authoritative total, and before the instruction neither share
  // exists. Don't show numbers from a broken or mixed-version projection.
  const validSettlementSplit = hasSettlementInstruction
    ? isMinor(fee) && isMinor(beneficiary) && fee + beneficiary === data.total_amount_minor
    : fee === undefined && beneficiary === undefined;
  const providerPayoutBlock = data.payout_reason_code === "PAYOUT_RECEIPT_REFERENCE_CONFLICT" ||
    data.payout_reason_code === "PAYOUT_INCOMING_REFERENCE_REUSED" ||
    data.payout_reason_code === "PAYOUT_BANK_READBACK_UNVERIFIED" ||
    data.payout_reason_code === "PAYOUT_BANK_FINAL_STATUS_CONFLICT" ||
    data.payout_reason_code === "PAYOUT_PROVIDER_REJECTED" ||
    data.payout_reason_code === "PAYOUT_PROVIDER_ELIGIBILITY_REVOKED";
  const needsVerifiedSettlement = providerPayoutBlock || data.payout_status === "INSTRUCTED" ||
    data.payout_status === "PROVIDER_PAID_OUT";
  return (
    data.order_id === orderID &&
    !Object.keys(data).some(key => /balance|wallet|custody|escrow/i.test(key)) &&
    data.execution_owner === "EXTERNAL_PROVIDER" &&
    (data.commission_policy_version === undefined || typeof data.commission_policy_version === "string") &&
    (data.settlement_hold_reasons === undefined || (Array.isArray(data.settlement_hold_reasons) &&
      data.settlement_hold_reasons.every(reason => typeof reason === "string"))) &&
    (data.payout_reason_code === undefined || typeof data.payout_reason_code === "string") &&
    (!providerPayoutBlock || data.payout_status === "BLOCKED") &&
    (data.payout_reason_code !== "PAYOUT_BANK_READBACK_PENDING" || data.payout_status === "INSTRUCTED") &&
    typeof data.currency === "string" && /^[A-Z]{3}$/.test(data.currency) &&
    isMinor(data.total_amount_minor) && isMinor(data.disputed_amount_minor) &&
    validSettlementSplit &&
    (hasSettlementInstruction ? data.payout_status !== "NOT_ELIGIBLE" : data.payout_status === "NOT_ELIGIBLE") &&
    (!needsVerifiedSettlement || (
      data.settlement_status === "PROVIDER_SETTLED" &&
      isMinor(data.platform_fee_minor) &&
      isMinor(data.beneficiary_amount_minor) && data.beneficiary_amount_minor > 0
    )) &&
    ["NOT_INSTRUCTED", "HELD", "INSTRUCTED", "PROVIDER_SETTLED"].some(value => value === data.settlement_status) &&
    ["NOT_ELIGIBLE", "AWAITING_PROVIDER_ELIGIBILITY", "BLOCKED", "INSTRUCTED", "PROVIDER_PAID_OUT"].some(value => value === data.payout_status) &&
    (data.reconciliation_outcome === "NOT_RECONCILED" || data.payout_status === "PROVIDER_PAID_OUT") &&
    ["NOT_RECONCILED", "MATCHED", "MISMATCH"].some(value => value === data.reconciliation_outcome) &&
    ["NONE", "OPEN", "RESOLVED"].some(value => value === data.discrepancy_status)
  );
}

// Revenue assurance is a separate APGIC reconciliation proof, not another
// provider action. Legacy responses without the exact outcome/reason pair
// deliberately remain unconfirmed, even when a payout was observed.
export function describeRevenueAssurance(
  status: Pick<FinanceOrderStatus, "revenue_assurance" | "revenue_reason_code" | "settlement_status" | "payout_status" | "reconciliation_outcome">,
): string {
  const hasProviderProof = status.settlement_status === "PROVIDER_SETTLED" && status.payout_status === "PROVIDER_PAID_OUT";
  if (status.revenue_assurance === "PASS" && status.revenue_reason_code === "REVENUE_RECONCILED" &&
      hasProviderProof && status.reconciliation_outcome === "MATCHED") {
    return "Цепочка финансовых подтверждений и сверка подтверждены.";
  }
  if (status.revenue_assurance === "PASS_WITH_EXCEPTION" && status.revenue_reason_code === "REVENUE_TYPED_EXCEPTION" &&
      hasProviderProof && status.reconciliation_outcome === "MISMATCH") {
    return "Цепочка подтверждений собрана с зарегистрированным расхождением; это не успешная сверка.";
  }
  if (status.revenue_assurance === "BLOCK") {
    switch (status.revenue_reason_code) {
      case "REVENUE_EVIDENCE_MISSING": return "Не все финансовые подтверждения получены.";
      case "REVENUE_RECONCILIATION_MISSING": return "Финансовая цепочка ещё не подтверждена сверкой.";
      case "REVENUE_UNTYPED_MISMATCH": return "Расхождение требует подтверждённого основания.";
      case "REVENUE_APGIC_CUSTODY_FORBIDDEN": return "Финансовое завершение не подтверждено; требуется проверка финансовой службы.";
    }
  }
  return "Полное финансовое завершение пока не подтверждено.";
}

// A closed discrepancy records an operational decision, which does not
// necessarily constitute a matched reconciliation or a new provider fact.
export function describeDiscrepancy(
  status: Pick<FinanceOrderStatus, "discrepancy_status" | "discrepancy_resolution_kind">,
): string {
  if (status.discrepancy_status === "NONE") return "Нет зарегистрированных расхождений";
  if (status.discrepancy_status === "OPEN") return "Расхождение на разборе у финансовой службы";
  switch (status.discrepancy_resolution_kind) {
    case "PROVIDER_CORRECTION_CONFIRMED": return "Расхождение закрыто: подтверждено исправление реестра провайдера.";
    case "SUPERSEDED_BY_MATCHED_RECONCILIATION": return "Расхождение закрыто по результату повторной сверки.";
    case "OPERATIONAL_EXCEPTION_ACCEPTED": return "Расхождение закрыто как операционное исключение, не как успешная сверка.";
    default: return "Расхождение закрыто; основание пока не подтверждено.";
  }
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
  config: { origin?: string; sessionCookie?: string; signal?: AbortSignal } = {},
  request: FinanceRequest = (url, init) => fetch(url, init),
): Promise<FinanceOrderStatus> {
  if (config.signal?.aborted) throw new Error("FINANCE_STATUS_CANCELLED");
  const controller = new AbortController();
  let cancel = () => {};
  const cancelled = new Promise<never>((_, reject) => {
    cancel = () => {
      reject(new Error("FINANCE_STATUS_CANCELLED"));
      controller.abort();
    };
  });
  config.signal?.addEventListener("abort", cancel, { once: true });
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
  try { return await Promise.race([timedOut, cancelled, read()]); }
  finally {
    if (deadline !== undefined) clearTimeout(deadline);
    config.signal?.removeEventListener("abort", cancel);
  }
}
