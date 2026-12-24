import type {ClientCompatibilityDecision} from "./api-contract.ts";
import type {MobilePlatform} from "../../../packages/contracts/src/mobile-policy.ts";

export type CompatibilityRequest = {
  baseURL: string;
  platform: MobilePlatform;
  appVersion: string;
  buildNumber: string;
  contractVersion: string;
};

export type CompatibilityState =
  | {status: "IDLE" | "RUNNING"}
  | {status: "PASS"; decision: ClientCompatibilityDecision}
  | {status: "FAIL"; reason: string};

export function allowsCompatibleRuntime(required: boolean, state: CompatibilityState): boolean {
  return !required || (state.status === "PASS" && state.decision.status !== "UPDATE_REQUIRED");
}

const statuses = new Set([
  "SUPPORTED",
  "DEPRECATED_BUT_SUPPORTED",
  "UPDATE_REQUIRED",
]);
const reasons = new Set([
  "CLIENT_VERSION_SUPPORTED",
  "CLIENT_VERSION_DEPRECATED",
  "CLIENT_VERSION_BELOW_MINIMUM",
  "CLIENT_BUILD_BELOW_MINIMUM",
  "CLIENT_CONTRACT_UNSUPPORTED",
]);
const updateReasons = new Set([
  "SECURITY_CRITICAL",
  "LEGAL_CRITICAL",
  "INCOMPATIBLE_CRITICAL",
]);

export async function fetchClientCompatibility(
  input: CompatibilityRequest,
): Promise<ClientCompatibilityDecision> {
  const baseURL = input.baseURL.replace(/\/+$/, "");
  const query = [
    ["platform", input.platform],
    ["app_version", input.appVersion],
    ["build_number", input.buildNumber],
    ["contract_version", input.contractVersion],
  ]
    .map(([key, value]) => `${key}=${encodeURIComponent(value)}`)
    .join("&");

  const response = await fetch(`${baseURL}/v1/mobile/compatibility?${query}`, {
    method: "GET",
    headers: {accept: "application/json", "cache-control": "no-cache"},
  });
  if (!response.ok) {
    throw new Error(`CLIENT_COMPATIBILITY_HTTP_${response.status}`);
  }

  const payload: unknown = await response.json();
  if (!isCompatibilityDecision(payload)) {
    throw new Error("CLIENT_COMPATIBILITY_RESPONSE_INVALID");
  }
  return payload;
}

export function isCompatibilityDecision(
  value: unknown,
): value is ClientCompatibilityDecision {
  if (!value || typeof value !== "object") {
    return false;
  }
  const decision = value as Record<string, unknown>;
  if (
    typeof decision.status !== "string" ||
    !statuses.has(decision.status) ||
    typeof decision.reason_code !== "string" ||
    !reasons.has(decision.reason_code) ||
    typeof decision.policy_version !== "string" ||
    decision.policy_version.length === 0 ||
    typeof decision.contract_version !== "string" ||
    decision.contract_version.length === 0
  ) {
    return false;
  }

  if (decision.status === "UPDATE_REQUIRED") {
    return (
      (decision.reason_code === "CLIENT_VERSION_BELOW_MINIMUM" ||
        decision.reason_code === "CLIENT_BUILD_BELOW_MINIMUM" ||
        (decision.reason_code === "CLIENT_CONTRACT_UNSUPPORTED" && decision.update_reason === "INCOMPATIBLE_CRITICAL")) &&
      typeof decision.update_reason === "string" &&
      updateReasons.has(decision.update_reason) &&
      typeof decision.update_url === "string" &&
      decision.update_url.startsWith("https://")
    );
  }

  const expectedReason = decision.status === "SUPPORTED" ? "CLIENT_VERSION_SUPPORTED" : "CLIENT_VERSION_DEPRECATED";
  return decision.reason_code === expectedReason && decision.update_reason === undefined && decision.update_url === undefined;
}
