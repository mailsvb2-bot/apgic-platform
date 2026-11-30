import assert from "node:assert/strict";
import test from "node:test";

import {
  createDiagnosticsExport,
  diagnosticMediaState,
  refreshDiagnosticMedia,
  runDiagnostics,
  type DiagnosticSource,
} from "./diagnostics-center.ts";

function source(): DiagnosticSource {
  return {
    platform: "ANDROID",
    appVersion: "1.0.0-ci",
    osVersion: "15",
    network: { state: "WARN", transport: "CELLULAR" },
    push: { state: "PASS", permission: "GRANTED" },
    microphone: "PASS",
    realtime: {
      state: "WARN",
      phase: "RECONNECTING",
      reconnectAttempt: 2,
      audioRoute: "BLUETOOTH",
      appState: "FOREGROUND",
    },
    compatibility: { state: "PASS", clientStatus: "SUPPORTED" },
    untrustedDebugContext: {
      token: "secret-token",
      password: "secret-password",
      payment_secret: "secret-payment",
      raw_consultation: "private session text",
      raw_transcript: "private transcript",
      raw_audio: "bytes",
      raw_video: "bytes",
      avatar_raw: "bytes",
    },
  };
}

test("diagnostics allowlist drops tokens payment secrets and raw session content", () => {
  const report = runDiagnostics(source(), new Date("2026-09-24T12:00:00Z"));
  const json = JSON.stringify(report);

  for (const forbidden of [
    "secret-token",
    "secret-password",
    "secret-payment",
    "private session text",
    "private transcript",
    "raw_audio",
    "raw_video",
    "avatar_raw",
  ]) {
    assert.equal(json.includes(forbidden), false, forbidden);
  }
  assert.equal(report.redaction_applied, true);
  assert.equal(report.realtime.phase, "RECONNECTING");
});

test("diagnostic export requires explicit confirmation and expires", () => {
  const now = new Date("2026-09-24T12:00:00Z");
  const report = runDiagnostics(source(), now);

  assert.throws(() =>
    createDiagnosticsExport(
      report,
      { exportId: "diag-1", confirmed: false, ttlSeconds: 300 },
      { policyVersion: "mobile-realtime-r3-ci-v1", maxExportTtlSeconds: 900 },
      now,
    ),
  );

  const bundle = createDiagnosticsExport(
    report,
    { exportId: "diag-1", confirmed: true, ttlSeconds: 300 },
    { policyVersion: "mobile-realtime-r3-ci-v1", maxExportTtlSeconds: 900 },
    now,
  );
  assert.equal(bundle.expires_at, "2026-09-24T12:05:00.000Z");
  assert.equal(bundle.report.redaction_applied, true);
});

test("diagnostic export cannot exceed policy ttl", () => {
  const now = new Date("2026-09-24T12:00:00Z");
  const report = runDiagnostics(source(), now);
  assert.throws(() =>
    createDiagnosticsExport(
      report,
      { exportId: "diag-2", confirmed: true, ttlSeconds: 901 },
      { policyVersion: "mobile-realtime-r3-ci-v1", maxExportTtlSeconds: 900 },
      now,
    ),
  );
});

test("export reprojects tampered reports and drops nested unknown fields", () => {
  const now = new Date("2026-09-24T12:00:00Z");
  const input = source();
  Object.assign(input.network, { token: "secret-network" });
  Object.assign(input.push, { raw_audio: "secret-audio" });
  input.realtime.phase = "secret-transcript";
  input.realtime.audioRoute = "secret-device-name";
  const report = runDiagnostics(input, now);
  Object.assign(report, { raw_consultation: "secret-consultation" });
  Object.assign(report.network, { password: "secret-password" });
  report.realtime.app_state = "secret-session";
  const bundle = createDiagnosticsExport(report,
    {exportId: "diag-3", confirmed: true, ttlSeconds: 300},
    {policyVersion: "mobile-realtime-r3-ci-v1", maxExportTtlSeconds: 900}, now);
  assert.equal(JSON.stringify(bundle).includes("secret-"), false);
  assert.equal(bundle.report.realtime.phase, "UNKNOWN");
  assert.notEqual(bundle.report, report);
});

test("export rejects stale reports and caps expiry to original observation", () => {
  const now = new Date("2026-09-24T12:00:00Z");
  const report = runDiagnostics(source(), now);
  const request = {exportId: "diag-4", confirmed: true, ttlSeconds: 300};
  const policy = {policyVersion: "mobile-realtime-r3-ci-v1", maxExportTtlSeconds: 900};
  assert.throws(() => createDiagnosticsExport(report, request, policy, new Date(now.getTime() + 900000)));
  const bundle = createDiagnosticsExport(report, request, policy, new Date(now.getTime() + 800000));
  assert.equal(bundle.expires_at, "2026-09-24T12:15:00.000Z");
  assert.throws(() => createDiagnosticsExport(report, {...request, exportId: "secret-token"}, policy, now));
});

test("export rejects runtime coercion of consent and metadata", () => {
  const now = new Date("2026-09-24T12:00:00Z");
  const report = runDiagnostics(source(), now);
  const request = {exportId: "diag-4", confirmed: true, ttlSeconds: 300};
  const policy = {policyVersion: "mobile-realtime-r3-ci-v1", maxExportTtlSeconds: 900};
  assert.throws(() => createDiagnosticsExport(report, {...request, confirmed: "false" as unknown as boolean}, policy, now));
  assert.throws(() => createDiagnosticsExport(report, {...request, exportId: ["diag-4"] as unknown as string}, policy, now));
  assert.throws(() => createDiagnosticsExport(report, request, {...policy, policyVersion: ["mobile-realtime-r3-ci-v1"] as unknown as string}, now));
});

test("media diagnostics uses only fresh provider readback and does not infer healthy tracks", () => {
  const now = 100000;
  assert.equal(diagnosticMediaState({state: "IN_PROGRESS", observedAt: now}, now).phase, "CONNECTED");
  assert.equal(diagnosticMediaState({state: "IN_PROGRESS", observedAt: now}, now).state, "UNKNOWN");
  assert.equal(diagnosticMediaState({state: "RECOVERING", observedAt: now}, now).phase, "RECONNECTING");
  assert.equal(diagnosticMediaState({state: "TECHNICAL_FAILURE", observedAt: now}, now).state, "FAIL");
  assert.equal(diagnosticMediaState({state: "IN_PROGRESS", observedAt: now - 24000}, now).phase, "UNKNOWN");
  assert.equal(diagnosticMediaState({state: "secret-token", observedAt: now}, now).phase, "UNKNOWN");
  assert.equal(diagnosticMediaState(null, now).phase, "UNKNOWN");
});

test("expired or replaced consultation observations cannot survive report export", () => {
  const now = new Date("2026-09-24T12:00:00Z");
  const observed = {state: "IN_PROGRESS", observedAt: now.getTime()};
  const report = runDiagnostics({...source(), realtime: diagnosticMediaState(observed, now.getTime())}, now);
  assert.equal(refreshDiagnosticMedia(report, observed, observed, now.getTime()).realtime.phase, "CONNECTED");
  assert.equal(refreshDiagnosticMedia(report, observed, null, now.getTime()).realtime.phase, "UNKNOWN");
  assert.equal(refreshDiagnosticMedia(report, observed, observed, now.getTime() + 24000).realtime.phase, "UNKNOWN");
  assert.equal(refreshDiagnosticMedia(report, observed, {...observed, state: "COMPLETED"}, now.getTime()).realtime.phase, "UNKNOWN");
});
