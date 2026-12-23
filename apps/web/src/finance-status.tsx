"use client";

import { formatFinanceMinor } from "../../../packages/contracts/src/finance-money";

import { useLayoutEffect, useRef, useState } from "react";
import { FINANCE_STATUS_REFRESH_MS, beneficiaryAmountLabel, describePayout, describeSettlement, reconciliationLabels, readFinanceOrderStatus } from "../../../packages/contracts/src/finance-order-status";
import type { FinanceOrderStatus } from "../../../packages/contracts/src/generated/apgic-v1";

// Read-only projection of R4 provider-executed financial facts. APGIC never
// holds, nets or pays out funds; this view must not imply a balance or a
// payout that the external provider has not evidenced.
const DISCREPANCY_LABELS: Record<FinanceOrderStatus["discrepancy_status"], string> = {
  NONE: "Расхождений нет",
  OPEN: "Расхождение на разборе у финансовой службы",
  RESOLVED: "Расхождение закрыто с подтверждением",
};

function money(minor: number, currency: string): string {
  return formatFinanceMinor(minor, currency, "symbol");
}

export default function FinanceStatusView({ orderID }: { orderID: string }) {
  const [status, setStatus] = useState<FinanceOrderStatus | null>(null);
  const [state, setState] = useState<"IDLE" | "LOADING" | "READY" | "NOT_FOUND" | "DENIED" | "TIMEOUT" | "ERROR">("IDLE");
  const [checkedAt, setCheckedAt] = useState<Date | null>(null);
  const watched = useRef(false);
  const epoch = useRef(0);
  const pendingRequest = useRef<AbortController | null>(null);
  useLayoutEffect(() => {
    epoch.current += 1;
    watched.current = false;
    setStatus(null);
    setCheckedAt(null);
    setState("IDLE");
    // A previous "paid" report may be superseded while the browser is
    // hidden. Never bring that fact back into view without a new read.
    const visibility = () => {
      if (document.visibilityState !== "visible") {
        epoch.current += 1;
        pendingRequest.current?.abort();
        pendingRequest.current = null;
        setStatus(null);
        setCheckedAt(null);
        setState("IDLE");
      } else if (watched.current && !pendingRequest.current) {
        void read();
      }
    };
    document.addEventListener("visibilitychange", visibility);
    const refresh = window.setInterval(() => {
      if (watched.current && document.visibilityState === "visible" && !pendingRequest.current) void read();
    }, FINANCE_STATUS_REFRESH_MS);
    return () => {
      window.clearInterval(refresh);
      document.removeEventListener("visibilitychange", visibility);
      epoch.current += 1;
      pendingRequest.current?.abort();
      pendingRequest.current = null;
    };
  }, [orderID]);

  async function read() {
    watched.current = true;
    const current = ++epoch.current;
    pendingRequest.current?.abort();
    const controller = new AbortController();
    pendingRequest.current = controller;
    setState("LOADING");
    setStatus(null);
    setCheckedAt(null);
    try {
      const payload = await readFinanceOrderStatus(orderID, { signal: controller.signal });
      if (current !== epoch.current) return;
      setStatus(payload);
      setCheckedAt(new Date());
      setState("READY");
    } catch (cause) {
      if (current !== epoch.current) return;
      const code = cause instanceof Error ? cause.message : "";
      if (code === "FINANCE_SESSION_REQUIRED" || code === "FINANCE_ORDER_NOT_FOUND") watched.current = false;
      setState(code === "FINANCE_SESSION_REQUIRED" ? "DENIED" : code === "FINANCE_ORDER_NOT_FOUND" ? "NOT_FOUND" :
        code === "FINANCE_STATUS_TIMEOUT" ? "TIMEOUT" : "ERROR");
    } finally {
      if (pendingRequest.current === controller) pendingRequest.current = null;
    }
  }

  return (
    <section className="journey-stage" aria-label="Финансовый статус заказа">
      <h3>Расчёт и выплата</h3>
      <p>Деньги принимает и распределяет платёжный провайдер. APGIC не хранит средства и показывает только подтверждённые провайдером факты.</p>
      <button type="button" onClick={() => void read()} disabled={state === "LOADING"}>
        {state === "LOADING" ? "Проверяем статус…" : "Проверить расчёт и выплату"}
      </button>
      {state === "NOT_FOUND" ? <p role="status">Заказ не найден в вашей сессии.</p> : null}
      {state === "DENIED" ? <p role="alert">Нет подтверждённого доступа. Повторно войдите в свою сессию.</p> : null}
      {state === "TIMEOUT" ? <p role="alert">Сервер не ответил вовремя. Повторите проверку.</p> : null}
      {state === "ERROR" ? <p role="alert">Не удалось подтвердить статус на сервере. Повторите проверку.</p> : null}
      {state === "READY" && status ? (
        <dl role="status">
          {checkedAt ? <><dt>Проверено в APGIC</dt><dd><time dateTime={checkedAt.toISOString()}>{checkedAt.toLocaleString("ru-RU")}</time></dd></> : null}
          <dt>Сумма заказа</dt><dd>{money(status.total_amount_minor, status.currency)}</dd>
          {typeof status.platform_fee_minor === "number" ? (
            <><dt>Комиссия платформы</dt><dd>{money(status.platform_fee_minor, status.currency)} (политика {status.commission_policy_version})</dd></>
          ) : null}
          {typeof status.beneficiary_amount_minor === "number" ? (
            <><dt>{beneficiaryAmountLabel(status)}</dt><dd>{money(status.beneficiary_amount_minor, status.currency)}</dd></>
          ) : null}
          <dt>Расчёт</dt><dd>{describeSettlement(status)}</dd>
          <dt>Выплата</dt><dd>{describePayout(status)}</dd>
          <dt>Сверка</dt><dd>{reconciliationLabels[status.reconciliation_outcome]}</dd>
          {status.discrepancy_status !== "NONE" ? (
            <><dt>Расхождение</dt><dd>{DISCREPANCY_LABELS[status.discrepancy_status]}</dd></>
          ) : null}
          {status.disputed_amount_minor > 0 ? (
            <><dt>Оспорено через провайдера</dt><dd>{money(status.disputed_amount_minor, status.currency)}</dd></>
          ) : null}
        </dl>
      ) : null}
    </section>
  );
}
