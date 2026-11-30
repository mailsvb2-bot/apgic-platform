import type {
  DiagnosticCheckState,
  MobileDiagnosticExportV1,
  MobileDiagnosticReportV1,
} from "../../../packages/contracts/src/mobile-diagnostics";

export interface DiagnosticSource {
  platform: "IOS" | "ANDROID";
  appVersion: string;
  osVersion: string;
  network: {
    state: DiagnosticCheckState;
    transport: "WIFI" | "CELLULAR" | "ETHERNET" | "UNKNOWN";
  };
  push: {
    state: DiagnosticCheckState;
    permission: "GRANTED" | "DENIED" | "RESTRICTED" | "UNKNOWN";
  };
  microphone: DiagnosticCheckState;
  realtime: {
    state: DiagnosticCheckState;
    phase: string;
    reconnectAttempt: number;
    audioRoute: string;
    appState: string;
  };
  compatibility: {
    state: DiagnosticCheckState;
    clientStatus: "SUPPORTED" | "DEPRECATED_BUT_SUPPORTED" | "UPDATE_REQUIRED" | "UNKNOWN";
  };
  untrustedDebugContext?: Record<string, unknown>;
}

export interface DiagnosticsExportPolicy {
  policyVersion: string;
  maxExportTtlSeconds: number;
}

export interface DiagnosticsExportRequest {
  exportId: string;
  confirmed: boolean;
  ttlSeconds: number;
}

function allowed<T extends string>(value: unknown, values: readonly T[], fallback: T): T {
  return values.includes(value as T) ? value as T : fallback;
}

function safeVersion(value: unknown): string {
  return typeof value === "string" && /^\d{1,4}(?:\.\d{1,4}){0,3}(?:-ci)?$/.test(value) ? value : "UNKNOWN";
}

const states = ["PASS", "WARN", "FAIL", "UNKNOWN"] as const;

export function runDiagnostics(source: DiagnosticSource, now: Date): MobileDiagnosticReportV1 {
  if (!["IOS", "ANDROID"].includes(source.platform) || Number.isNaN(now.getTime())) {
    throw new Error("invalid diagnostic source");
  }
  if (!Number.isInteger(source.realtime.reconnectAttempt) || source.realtime.reconnectAttempt < 0 || source.realtime.reconnectAttempt > 1000) {
    throw new Error("invalid reconnect attempt");
  }

  return {
    contract_version: "mobile-diagnostics-v1",
    platform: source.platform,
    app_version: safeVersion(source.appVersion),
    os_version: safeVersion(source.osVersion),
    network: {
      state: allowed(source.network.state, states, "UNKNOWN"),
      transport: allowed(source.network.transport, ["WIFI", "CELLULAR", "ETHERNET", "UNKNOWN"], "UNKNOWN"),
    },
    push: {
      state: allowed(source.push.state, states, "UNKNOWN"),
      permission: allowed(source.push.permission, ["GRANTED", "DENIED", "RESTRICTED", "UNKNOWN"], "UNKNOWN"),
    },
    permissions: { microphone: allowed(source.microphone, states, "UNKNOWN") },
    realtime: {
      state: allowed(source.realtime.state, states, "UNKNOWN"),
      phase: allowed(source.realtime.phase, ["IDLE", "CONNECTING", "CONNECTED", "RECONNECTING", "DEGRADED", "BLOCKED", "TECHNICAL_FAILURE", "DISCONNECTED", "FAILED", "UNKNOWN"], "UNKNOWN"),
      reconnect_attempt: source.realtime.reconnectAttempt,
      audio_route: allowed(source.realtime.audioRoute, ["SPEAKER", "EARPIECE", "BLUETOOTH", "WIRED", "WIRED_HEADSET", "UNKNOWN"], "UNKNOWN"),
      app_state: allowed(source.realtime.appState, ["FOREGROUND", "BACKGROUND", "INACTIVE", "UNKNOWN"], "UNKNOWN"),
    },
    compatibility: {
      state: allowed(source.compatibility.state, states, "UNKNOWN"),
      client_status: allowed(source.compatibility.clientStatus, ["SUPPORTED", "DEPRECATED_BUT_SUPPORTED", "UPDATE_REQUIRED", "UNKNOWN"], "UNKNOWN"),
    },
    redaction_applied: true,
    generated_at: now.toISOString(),
  };
}

export function createDiagnosticsExport(
  report: MobileDiagnosticReportV1,
  request: DiagnosticsExportRequest,
  policy: DiagnosticsExportPolicy,
  now: Date,
): MobileDiagnosticExportV1 {
  if (
    request.confirmed !== true ||
    typeof request.exportId !== "string" ||
    typeof policy.policyVersion !== "string" ||
    !/^diag-[0-9]{1,16}$/.test(request.exportId) ||
    !/^mobile-(?:realtime|diagnostics)-[a-z0-9-]{1,40}-v[0-9]{1,4}$/.test(policy.policyVersion) ||
    !Number.isInteger(policy.maxExportTtlSeconds) ||
    policy.maxExportTtlSeconds > 900 ||
    !Number.isInteger(request.ttlSeconds) ||
    request.ttlSeconds <= 0 ||
    request.ttlSeconds > policy.maxExportTtlSeconds ||
    policy.maxExportTtlSeconds <= 0 ||
    Number.isNaN(now.getTime())
  ) {
    throw new Error("diagnostic export denied");
  }

  const generated = new Date(report.generated_at);
  if (report.contract_version !== "mobile-diagnostics-v1" || !Number.isFinite(generated.getTime()) ||
      generated.getTime() > now.getTime() || now.getTime() - generated.getTime() >= policy.maxExportTtlSeconds * 1000) {
    throw new Error("diagnostic report expired or invalid");
  }
  const sanitized = runDiagnostics({
    platform: report.platform, appVersion: report.app_version, osVersion: report.os_version,
    network: report.network, push: report.push, microphone: report.permissions.microphone,
    realtime: {state: report.realtime.state, phase: report.realtime.phase,
      reconnectAttempt: report.realtime.reconnect_attempt, audioRoute: report.realtime.audio_route,
      appState: report.realtime.app_state},
    compatibility: {state: report.compatibility.state, clientStatus: report.compatibility.client_status},
  }, generated);
  return {
    contract_version: "mobile-diagnostic-export-v1",
    export_id: request.exportId,
    policy_version: policy.policyVersion,
    created_at: now.toISOString(),
    expires_at: new Date(Math.min(now.getTime() + request.ttlSeconds * 1000, generated.getTime() + policy.maxExportTtlSeconds * 1000)).toISOString(),
    report: sanitized,
  };
}

export type MediaObservation = {state: unknown; observedAt: number};

export function diagnosticMediaState(observation: MediaObservation | null, now: number): DiagnosticSource["realtime"] {
  const unknown: DiagnosticSource["realtime"] = {state: "UNKNOWN", phase: "UNKNOWN", reconnectAttempt: 0, audioRoute: "UNKNOWN", appState: "UNKNOWN"};
  if (!observation || !Number.isFinite(observation.observedAt) || !Number.isFinite(now) || observation.observedAt > now || now - observation.observedAt >= 24000) return unknown;
  switch (observation.state) {
    case "SCHEDULED": case "READY": case "COMPLETED": return {...unknown, phase: "IDLE"};
    case "IN_PROGRESS": return {...unknown, phase: "CONNECTED"};
    case "RECOVERING": return {...unknown, state: "WARN", phase: "RECONNECTING"};
    case "TECHNICAL_FAILURE": return {...unknown, state: "FAIL", phase: "TECHNICAL_FAILURE"};
    default: return unknown;
  }
}

/** A report is an observation, not a live session. Never carry a revoked or expired media observation into a later export. */
export function refreshDiagnosticMedia(report: MobileDiagnosticReportV1, captured: MediaObservation | null, current: MediaObservation | null, now: number): MobileDiagnosticReportV1 {
  const valid = captured !== null && current !== null && captured.observedAt === current.observedAt && captured.state === current.state;
  const media = diagnosticMediaState(valid ? captured : null, now);
  return {...report, realtime: {state: media.state, phase: media.phase, reconnect_attempt: media.reconnectAttempt, audio_route: report.realtime.audio_route, app_state: report.realtime.app_state}};
}
