import React, {useLayoutEffect, useRef, useState} from "react";
import {AppState, Pressable, Text, TextInput, View} from "react-native";

import {
  FINANCE_STATUS_REFRESH_MS,
  beneficiaryAmountLabel,
  describeDiscrepancy,
  formatMinor,
  describePayout,
  describeRevenueAssurance,
  readOwnedFinanceStatus,
  reconciliationLabels,
  describeSettlement,
} from "./mobile-finance-status-client.ts";
import type {FinanceOrderStatus} from "../../../packages/contracts/src/generated/apgic-v1.ts";

const validOrderID = /^[0-9a-fA-F]{8}(-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}$/;

type Props = {baseURL: string; sessionCookie?: string; enabled: boolean; initialOrderID?: string};

const errorText: Record<string, string> = {
  FINANCE_STATUS_TIMEOUT: "Сервер не ответил вовремя. Повторите проверку.",
  FINANCE_SESSION_REQUIRED: "Войдите, чтобы увидеть финансовый статус заказа.",
  FINANCE_ORDER_NOT_FOUND: "Заказ не найден или недоступен для вашей учётной записи.",
};

/**
 * iOS/Android owner view of R4 provider-executed settlement, payout and
 * reconciliation. Status is always re-read from APGIC; nothing is cached on
 * the device and no APGIC-held balance exists to display.
 */
export default function NativeFinanceStatus({baseURL, sessionCookie, enabled, initialOrderID}: Props) {
  const [inputID, setInputID] = useState("");
  const [status, setStatus] = useState<FinanceOrderStatus | null>(null);
  const [state, setState] = useState<"IDLE" | "LOADING" | "READY" | "ERROR">("IDLE");
  const [error, setError] = useState("");
  const epoch = useRef(0);

  const pendingRequest = useRef<AbortController | null>(null);
  const requestedOrder = useRef("");
  const [checkedAt, setCheckedAt] = useState<Date | null>(null);

  function cancelStatusRequest() {
    epoch.current += 1;
    pendingRequest.current?.abort();
    pendingRequest.current = null;
  }

  function clearStatus(forgetOrder = true) {
    cancelStatusRequest();
    if (forgetOrder) requestedOrder.current = "";
    setStatus(null);
    setCheckedAt(null);
    setError("");
    setState("IDLE");
  }

  async function read(requestedOrderID = inputID.trim()) {
    cancelStatusRequest();
    const current = epoch.current;
    const orderID = requestedOrderID.trim();
    if (!validOrderID.test(orderID)) {
      requestedOrder.current = "";
      setCheckedAt(null);
      setState("ERROR"); setStatus(null); setError("Укажите идентификатор заказа.");
      return;
    }
    requestedOrder.current = orderID;
    setState("LOADING"); setStatus(null); setCheckedAt(null); setError("");
    const controller = new AbortController();
    pendingRequest.current = controller;
    try {
      const fresh = await readOwnedFinanceStatus({baseURL, sessionCookie, signal: controller.signal}, orderID);
      if (current !== epoch.current) return;
      setStatus(fresh); setCheckedAt(new Date()); setState("READY");
    } catch (cause) {
      if (current !== epoch.current) return;
      const code = cause instanceof Error ? cause.message : "";
      if (code === "FINANCE_SESSION_REQUIRED" || code === "FINANCE_ORDER_NOT_FOUND") requestedOrder.current = "";
      setState("ERROR");
      setError(errorText[code] ?? "Финансовый статус временно недоступен. Попробуйте позже.");
    } finally {
      if (pendingRequest.current === controller) pendingRequest.current = null;
    }
  }

  useLayoutEffect(() => {
    const orderID = initialOrderID?.trim() ?? "";
    setInputID(enabled ? orderID : "");
    clearStatus();
    if (enabled && orderID) {
      if (AppState.currentState === "background" || AppState.currentState === "inactive") requestedOrder.current = orderID;
      else void read(orderID);
    }
    const subscription = AppState.addEventListener("change", state => {
      if (state !== "active") {
        // Preserve the requested order, not its possibly outdated payout.
        clearStatus(false);
      } else if (enabled && requestedOrder.current && !pendingRequest.current) {
        void read(requestedOrder.current);
      }
    });
    const refresh = setInterval(() => {
      if (enabled && AppState.currentState === "active" && requestedOrder.current && !pendingRequest.current) void read(requestedOrder.current);
    }, FINANCE_STATUS_REFRESH_MS);
    return () => {
      clearInterval(refresh);
      subscription.remove();
      cancelStatusRequest();
    };
  }, [initialOrderID, baseURL, sessionCookie, enabled]);

  if (!enabled) return null;
  return (
    <View accessibilityLabel="native-finance-status">
      <Text accessibilityRole="header">Финансовый статус заказа</Text>
      <Text>Деньги проводит и выплачивает платёжный провайдер; APGIC не хранит средства.</Text>
      <TextInput
        accessibilityLabel="native-finance-order-id"
        autoCapitalize="none"
        autoCorrect={false}
        value={inputID}
        onChangeText={value => { clearStatus(); setInputID(value); }}
        placeholder="Идентификатор заказа"
      />
      <Pressable accessibilityRole="button" accessibilityLabel="native-finance-refresh" disabled={state === "LOADING"} onPress={() => void read()}>
        <Text>{state === "LOADING" ? "Загружаем…" : "Показать статус"}</Text>
      </Pressable>
      {state === "ERROR" ? <Text accessibilityRole="alert" accessibilityLabel="native-finance-error">{error}</Text> : null}
      {state === "READY" && status ? (
        <View accessibilityLabel={`native-finance-state:${status.settlement_status}:${status.payout_status}:${status.discrepancy_status}`}>
          {checkedAt ? <Text>Проверено в APGIC: {checkedAt.toLocaleString("ru-RU")}</Text> : null}
          <Text>Сумма заказа: {formatMinor(status.total_amount_minor, status.currency)}</Text>
          {status.platform_fee_minor !== undefined ? (
            <Text>Комиссия платформы: {formatMinor(status.platform_fee_minor, status.currency)}</Text>
          ) : null}
          {status.beneficiary_amount_minor !== undefined ? (
            <Text>{beneficiaryAmountLabel(status)}: {formatMinor(status.beneficiary_amount_minor, status.currency)}</Text>
          ) : null}
          <Text>Расчёт: {describeSettlement(status)}</Text>
          <Text>Выплата: {describePayout(status)}</Text>
          <Text>Сверка: {reconciliationLabels[status.reconciliation_outcome]}</Text>
          <Text>Финансовое завершение: {describeRevenueAssurance(status)}</Text>
          {status.discrepancy_status !== "NONE" ? <Text>Расхождение: {describeDiscrepancy(status)}</Text> : null}
          {status.disputed_amount_minor > 0 ? (
            <Text>Оспорено через провайдера: {formatMinor(status.disputed_amount_minor, status.currency)}</Text>
          ) : null}
        </View>
      ) : null}
    </View>
  );
}
