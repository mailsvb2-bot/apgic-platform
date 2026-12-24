import type { DeepLinkResolution } from "../../../packages/contracts/src/generated/apgic-v1";
import { resolveNativeDeepLink } from "./r1-cross-surface.ts";

export const canonicalAPGICOrigin = "https://apgic.ru";
const maxDeepLinkTokenLength = 4096;
const maxWorkspaceIDLength = 256;
const canonicalWorkspaceIDPattern = /^(?:client|specialist|organization):[A-Za-z0-9._~-]+$/;
const canonicalPathPattern = /^\/(?:(?:bookings|specialists|notifications)\/[A-Za-z0-9._~-]+|orders\/[A-Za-z0-9._~-]+\/finance)$/;

type FetchOptions = {
  method?: string;
  headers?: Record<string, string>;
  credentials?: "include";
};

type FetchResponse = {
  status: number;
  json(): Promise<unknown>;
};

type FetchLike = (url: string, options?: FetchOptions) => Promise<FetchResponse>;

const defaultFetch: FetchLike = (url, options) => fetch(url, options);

export type NativeDeepLinkAction =
  | { action: "OPEN_APP_PATH"; target: string }
  | { action: "OPEN_WEB_FALLBACK"; target: string }
  | { action: "BLOCK"; reason?: "EXPIRED" };

export function extractCanonicalDeepLinkToken(rawURL: string): string | null {
  let parsed: URL;
  try {
    parsed = new URL(rawURL);
  } catch {
    return null;
  }
  if (
    parsed.protocol !== "https:" ||
    parsed.hostname.toLowerCase() !== "apgic.ru" ||
    (parsed.port !== "" && parsed.port !== "443") ||
    parsed.username !== "" ||
    parsed.password !== "" ||
    parsed.search !== "" ||
    parsed.hash !== ""
  ) {
    return null;
  }
  const match = /^\/l\/(v1\.[A-Za-z0-9_-]+)$/.exec(parsed.pathname);
  const token = match?.[1] ?? null;
  return token && token.length <= maxDeepLinkTokenLength ? token : null;
}

function parseResolution(value: unknown): DeepLinkResolution | null {
  if (!value || typeof value !== "object") {
    return null;
  }
  const candidate = value as Partial<DeepLinkResolution>;
  if (
    (candidate.decision !== "ALLOW" && candidate.decision !== "DENY") ||
    typeof candidate.reason_code !== "string" ||
    candidate.reason_code.length === 0
  ) {
    return null;
  }
  if (candidate.decision === "DENY") {
    if (
      candidate.canonical_path !== undefined ||
      candidate.canonical_web_fallback !== undefined ||
      candidate.expires_at !== undefined
    ) {
      return null;
    }
    return candidate as DeepLinkResolution;
  }
  if (
    candidate.reason_code !== "DEEPLINK_ALLOWED" ||
    typeof candidate.canonical_path !== "string" ||
    !canonicalPathPattern.test(candidate.canonical_path) ||
    typeof candidate.canonical_web_fallback !== "string" ||
    typeof candidate.expires_at !== "string" ||
    Number.isNaN(Date.parse(candidate.expires_at))
  ) {
    return null;
  }
  try {
    const fallback = new URL(candidate.canonical_web_fallback);
    if (
      fallback.protocol !== "https:" ||
      fallback.hostname.toLowerCase() !== "apgic.ru" ||
      (fallback.port !== "" && fallback.port !== "443") ||
      fallback.username !== "" ||
      fallback.password !== "" ||
      fallback.search !== "" ||
      fallback.hash !== "" ||
      fallback.pathname !== candidate.canonical_path
    ) {
      return null;
    }
  } catch {
    return null;
  }
  return candidate as DeepLinkResolution;
}

export async function resolveCanonicalUniversalLink(
  rawURL: string,
  options?: {
    apiOrigin?: string;
    sessionCookie?: string;
    selectedWorkspaceID?: string;
    request?: FetchLike;
  },
): Promise<NativeDeepLinkAction> {
  const token = extractCanonicalDeepLinkToken(rawURL);
  if (!token) {
    return {action: "BLOCK"};
  }
  const apiOrigin = (options?.apiOrigin ?? canonicalAPGICOrigin).replace(/\/$/, "");
  if (
    apiOrigin !== canonicalAPGICOrigin &&
    !/^http:\/\/127\.0\.0\.1(?::\d+)?$/.test(apiOrigin)
  ) {
    return {action: "BLOCK"};
  }
  const request = options?.request ?? defaultFetch;
  const headers: Record<string, string> = {Accept: "application/json", "Cache-Control": "no-cache"};
  if (options?.sessionCookie) {
    headers.Cookie = options.sessionCookie;
  }
  const selectedWorkspaceID = options?.selectedWorkspaceID?.trim();
  if (
    selectedWorkspaceID &&
    (selectedWorkspaceID.length > maxWorkspaceIDLength ||
      !canonicalWorkspaceIDPattern.test(selectedWorkspaceID))
  ) {
    return {action: "BLOCK"};
  }
  const workspaceQuery = selectedWorkspaceID
    ? `&workspace_id=${encodeURIComponent(selectedWorkspaceID)}`
    : "";
  const response = await request(
    `${apiOrigin}/v1/mobile/deep-links/resolve?token=${encodeURIComponent(token)}${workspaceQuery}`,
    {
      method: "GET",
      headers,
      credentials: "include",
    },
  );
  if (response.status !== 200) {
    return {action: "BLOCK"};
  }
  const resolution = parseResolution(await response.json());
  if (!resolution) {
    return {action: "BLOCK"};
  }
  if (resolution.decision === "DENY" && resolution.reason_code === "DEEPLINK_EXPIRED") {
    return {action: "BLOCK", reason: "EXPIRED"};
  }
  return resolveNativeDeepLink(resolution);
}

export function extractAccountEmailLink(raw: string): {purpose:"verify"|"register"|"reset"; token:string}|null {
  const match = /^https:\/\/apgic\.ru\/account#(verify|register|reset)=([A-Za-z0-9_-]{43})$/.exec(raw);
  if (!match) return null;
  return {purpose:match[1] as "verify"|"register"|"reset",token:match[2]};
}

// A live URL supersedes the launch URL and any older in-flight response.
export function observeNativeLinks(options: {
  readInitial: () => Promise<string | null | undefined>;
  subscribe: (receive: (url: string) => void) => () => void;
  handle: (url: string, isCurrent: () => boolean) => Promise<void>;
}): () => void {
  let active = true;
  let generation = 0;
  const receive = (url: string | null | undefined) => {
    if (!active || !url) return;
    const current = ++generation;
    void options.handle(url, () => active && generation === current);
  };
  const unsubscribe = options.subscribe(receive);
  void options.readInitial().then(url => {
    if (generation === 0) receive(url);
  }, () => {});
  return () => { active = false; unsubscribe(); };
}

// Do not expose protected resource existence or raw backend error codes.
export function blockedDeepLinkMessage(reason?: "EXPIRED"): string {
  return reason === "EXPIRED"
    ? "Срок действия ссылки истёк. Запросите новую ссылку."
    : "Ссылка недоступна. Проверьте её или запросите новую.";
}

/** One immutable presentation of the current link generation. A different key
 * replaces the native accessibility subtree instead of recycling the Text tag
 * from the resolving/previous-target state. */
export type NativeDeepLinkState =
  | {status:"IDLE"|"RESOLVING"}
  | {status:"OPEN"|"FALLBACK";target:string}
  | {status:"BLOCKED";reason?:"EXPIRED"}
  | {status:"FAIL";reason:string};

export function nativeDeepLinkSummary(state:NativeDeepLinkState):null|{
  key:string;label:string;copy:string;detail?:{label:string;copy:string}
} {
  const label=`deep-link-state:${state.status}`;
  if(state.status==="IDLE")return null;
  if(state.status==="OPEN"||state.status==="FALLBACK"){
    const detail={label:`deep-link-${state.status==="OPEN"?"target":"fallback"}:${state.target}`,
      copy:state.status==="OPEN"?state.target:"Web fallback"};
    return {key:JSON.stringify([label,detail.label]),label,copy:"Ссылка проверена.",detail};
  }
  const copy=state.status==="BLOCKED"?blockedDeepLinkMessage(state.reason):
    state.status==="RESOLVING"?"Проверяем ссылку…":"Не удалось проверить ссылку. Повторите попытку позже.";
  return {key:JSON.stringify([label,copy]),label,copy};
}
