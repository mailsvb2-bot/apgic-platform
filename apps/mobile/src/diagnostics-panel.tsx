import React, {useRef, useState} from "react";
import {Platform, Pressable, Text, View} from "react-native";
import {runDiagnostics, type DiagnosticSource} from "./diagnostics-center.ts";
import {readNativeDiagnosticSnapshot} from "./native-realtime-lifecycle.ts";
import type {MobileDiagnosticReportV1} from "../../../packages/contracts/src/mobile-diagnostics";

type Props = {
  appVersion?: string;
  compatibilityStatus: DiagnosticSource["compatibility"]["clientStatus"];
};

export default function DiagnosticsPanel({appVersion, compatibilityStatus}: Props) {
  const [open, setOpen] = useState(false);
  const [busy, setBusy] = useState(false);
  const [report, setReport] = useState<MobileDiagnosticReportV1 | null>(null);
  const [failed, setFailed] = useState(false);
  const request = useRef(0);

  async function refresh() {
    const id = ++request.current;
    setBusy(true);
    setFailed(false);
    setReport(null);
    try {
      const raw = await readNativeDiagnosticSnapshot();
      if (typeof raw !== "object" || raw === null) throw new Error("snapshot unavailable");
      const data = raw as Record<string, unknown>;
      if (Platform.OS !== "ios" && Platform.OS !== "android") throw new Error("unsupported platform");
      const permission = data.pushPermission === "GRANTED" || data.pushPermission === "DENIED" || data.pushPermission === "RESTRICTED" ? data.pushPermission : "UNKNOWN";
      const next = runDiagnostics({
        platform: Platform.OS === "ios" ? "IOS" : "ANDROID",
        appVersion: appVersion ?? "UNKNOWN", osVersion: String(Platform.Version),
        network: {state: data.networkState as DiagnosticSource["network"]["state"], transport: data.transport as DiagnosticSource["network"]["transport"]},
        push: {state: permission === "GRANTED" ? "PASS" : permission === "UNKNOWN" ? "UNKNOWN" : "WARN", permission},
        microphone: data.microphone as DiagnosticSource["microphone"],
        realtime: {state: "UNKNOWN", phase: "UNKNOWN", reconnectAttempt: 0, audioRoute: "UNKNOWN", appState: "UNKNOWN"},
        compatibility: {state: compatibilityStatus === "SUPPORTED" ? "PASS" : compatibilityStatus === "UPDATE_REQUIRED" ? "FAIL" : compatibilityStatus === "DEPRECATED_BUT_SUPPORTED" ? "WARN" : "UNKNOWN", clientStatus: compatibilityStatus},
      }, new Date());
      if (id === request.current) setReport(next);
    } catch {
      if (id === request.current) setFailed(true);
    } finally {
      if (id === request.current) setBusy(false);
    }
  }

  return <View>
    <Pressable accessibilityRole="button" onPress={() => {
      if (open) { ++request.current; setOpen(false); setBusy(false); setReport(null); setFailed(false); }
      else { setOpen(true); void refresh(); }
    }}><Text>{open ? "Закрыть диагностику" : "Диагностика приложения"}</Text></Pressable>
    {open ? <View>
      <Text accessibilityRole="header">Центр диагностики</Text>
      <Pressable accessibilityRole="button" disabled={busy} onPress={() => void refresh()}><Text>Обновить диагностику</Text></Pressable>
      {busy ? <Text>Проверяем устройство…</Text> : null}
      {failed ? <Text accessibilityRole="alert">Диагностика недоступна. Повторите проверку.</Text> : null}
      {report ? <View accessibilityRole="summary">
        <Text>Сеть: {report.network.state} · {report.network.transport}</Text>
        <Text>Микрофон: {report.permissions.microphone}</Text>
        <Text>Разрешение уведомлений: {report.push.permission}</Text>
        <Text>Совместимость: {report.compatibility.client_status}</Text>
        <Text>Состояние видеосвязи: пока не проверено</Text>
        <Text>Проверка не подтверждает доставку уведомлений или доступность сервера.</Text>
      </View> : null}
    </View> : null}
  </View>;
}
