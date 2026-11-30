import React, {useRef, useState} from "react";
import {Alert, Platform, Pressable, Share, Text, View} from "react-native";
import {createDiagnosticsExport, diagnosticMediaState, runDiagnostics, type DiagnosticSource, type MediaObservation} from "./diagnostics-center.ts";
import {readNativeDiagnosticSnapshot} from "./native-realtime-lifecycle.ts";
import type {MobileDiagnosticReportV1} from "../../../packages/contracts/src/mobile-diagnostics";

type Props = {
  appVersion?: string;
  mediaObservation: MediaObservation | null;
  compatibilityStatus: DiagnosticSource["compatibility"]["clientStatus"];
};

export default function DiagnosticsPanel({appVersion, compatibilityStatus, mediaObservation}: Props) {
  const [open, setOpen] = useState(false);
  const [busy, setBusy] = useState(false);
  const [report, setReport] = useState<MobileDiagnosticReportV1 | null>(null);
  const [failed, setFailed] = useState(false);
  const request = useRef(0);
  const observation = useRef(mediaObservation);
  observation.current = mediaObservation;
  const [exporting, setExporting] = useState(false);
  const [exportError, setExportError] = useState(false);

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
        realtime: diagnosticMediaState(observation.current, Date.now()),
        compatibility: {state: compatibilityStatus === "SUPPORTED" ? "PASS" : compatibilityStatus === "UPDATE_REQUIRED" ? "FAIL" : compatibilityStatus === "DEPRECATED_BUT_SUPPORTED" ? "WARN" : "UNKNOWN", clientStatus: compatibilityStatus},
      }, new Date());
      if (id === request.current) setReport(next);
    } catch {
      if (id === request.current) setFailed(true);
    } finally {
      if (id === request.current) setBusy(false);
    }
  }

  async function shareReport() {
    if (!report || exporting) return;
    const generation = request.current;
    setExporting(true);
    setExportError(false);
    try {
      const now = new Date();
      const bundle = createDiagnosticsExport(report, {exportId: `diag-${now.getTime()}`, confirmed: true, ttlSeconds: 300}, {policyVersion: "mobile-diagnostics-local-v1", maxExportTtlSeconds: 900}, now);
      if (generation !== request.current) return;
      await Share.share({message: JSON.stringify(bundle, null, 2)});
    } catch { if (generation === request.current) setExportError(true); }
    finally { setExporting(false); }
  }

  function confirmExport() {
    const generation = request.current;
    Alert.alert("Поделиться диагностикой?", "Будет передан очищенный технический отчёт. Получатель может сохранить копию; срок действия отчёта не удаляет уже переданные данные.", [{text: "Отмена", style: "cancel"}, {text: "Поделиться", onPress: () => {if (generation === request.current) void shareReport();}}]);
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
        <Text>Последнее подтверждённое состояние медиасеанса: {report.realtime.phase}</Text>
        <Text>Состояние сеанса не подтверждает наличие видео или звука на устройстве.</Text>
        <Pressable accessibilityRole="button" disabled={exporting || busy} onPress={confirmExport}><Text>Поделиться защищённым отчётом</Text></Pressable>
        {exportError ? <Text accessibilityRole="alert">Экспорт недоступен. Обновите диагностику.</Text> : null}
        <Text>Проверка не подтверждает доставку уведомлений или доступность сервера.</Text>
      </View> : null}
    </View> : null}
  </View>;
}
