import assert from "node:assert/strict";
import test from "node:test";

import {
  extractCanonicalDeepLinkToken,
  extractAccountEmailLink,
  resolveCanonicalUniversalLink,
  blockedDeepLinkMessage,
  observeNativeLinks,
} from "./mobile-deep-link-client.ts";

const token = "v1.c2VhbGVkLWFlYWQtYmxvYg";

test("canonical universal-link parser rejects alternate origins and URL smuggling", () => {
  assert.equal(extractCanonicalDeepLinkToken(`https://apgic.ru/l/${token}`), token);
  for (const value of [
    `http://apgic.ru/l/${token}`,
    `https://evil.example/l/${token}`,
    `https://apgic.ru.evil.example/l/${token}`,
    `https://user@apgic.ru/l/${token}`,
    `https://apgic.ru/l/${token}?next=https://evil.example`,
    `https://apgic.ru/l/${token}#fragment`,
    "https://apgic.ru/l/not-a-signed-token",
    `https://apgic.ru/l/v1.${"A".repeat(4097)}`,
  ]) {
    assert.equal(extractCanonicalDeepLinkToken(value), null, value);
  }
});

test("native client only opens canonical path after server ALLOW", async () => {
  const action = await resolveCanonicalUniversalLink(
    `https://apgic.ru/l/${token}`,
    {
      apiOrigin: "http://127.0.0.1:43114",
      sessionCookie: "__Host-apgic_session=signed",
      request: async (url, options) => {
        assert.match(url, /\/v1\/mobile\/deep-links\/resolve\?token=/);
        assert.equal(options?.headers?.Cookie, "__Host-apgic_session=signed");
        return {
          status: 200,
          async json() {
            return {
              decision: "ALLOW",
              reason_code: "DEEPLINK_ALLOWED",
              canonical_path: "/bookings/booking-1",
              canonical_web_fallback: "https://apgic.ru/bookings/booking-1",
              expires_at: "2026-10-01T12:15:00Z",
            };
          },
        };
      },
    },
  );
  assert.deepEqual(action, {action: "OPEN_APP_PATH", target: "/bookings/booking-1"});
});

test("native deep-link resolution carries only a validated selected workspace scope", async () => {
  let requestedURL = "";
  const action = await resolveCanonicalUniversalLink(
    `https://apgic.ru/l/${token}`,
    {
      apiOrigin: "http://127.0.0.1:43114",
      sessionCookie: "__Host-apgic_session=signed",
      selectedWorkspaceID: "client:identity-1",
      request: async (url) => {
        requestedURL = url;
        return {
          status: 200,
          async json() {
            return {
              decision: "ALLOW",
              reason_code: "DEEPLINK_ALLOWED",
              canonical_path: "/bookings/booking-1",
              canonical_web_fallback: "https://apgic.ru/bookings/booking-1",
              expires_at: "2026-10-01T12:15:00Z",
            };
          },
        };
      },
    },
  );
  assert.match(requestedURL, /workspace_id=client%3Aidentity-1/);
  assert.deepEqual(action, {action: "OPEN_APP_PATH", target: "/bookings/booking-1"});

  let called = false;
  assert.deepEqual(
    await resolveCanonicalUniversalLink(`https://apgic.ru/l/${token}`, {
      apiOrigin: "http://127.0.0.1:43114",
      selectedWorkspaceID: "organization:../foreign",
      request: async () => {
        called = true;
        throw new Error("invalid workspace must fail before network");
      },
    }),
    {action: "BLOCK"},
  );
  assert.equal(called, false);
});

test("native client fails closed on invalid or denied server responses", async () => {
  assert.deepEqual(
    await resolveCanonicalUniversalLink("https://evil.example/l/" + token),
    {action: "BLOCK"},
  );
  const denied = await resolveCanonicalUniversalLink(
    `https://apgic.ru/l/${token}`,
    {
      apiOrigin: "http://127.0.0.1:43114",
      request: async () => ({
        status: 200,
        async json() {
          return {decision: "DENY", reason_code: "DEEPLINK_EXPIRED"};
        },
      }),
    },
  );
  assert.deepEqual(denied, {action: "BLOCK", reason: "EXPIRED"});
  assert.match(blockedDeepLinkMessage("EXPIRED"), /Срок действия ссылки истёк/);
  assert.doesNotMatch(blockedDeepLinkMessage(), /истёк/);
});


test("native client rejects alternate API origins and malformed ALLOW payloads", async () => {
  let called = false;
  assert.deepEqual(
    await resolveCanonicalUniversalLink(`https://apgic.ru/l/${token}`, {
      apiOrigin: "https://evil.example",
      request: async () => {
        called = true;
        throw new Error("must not call alternate origin");
      },
    }),
    {action: "BLOCK"},
  );
  assert.equal(called, false);

  for (const payload of [
    {
      decision: "DENY",
      reason_code: "DEEPLINK_AUTHORIZATION_DENY",
      canonical_web_fallback: "https://apgic.ru/bookings/booking-1",
    },
    {
      decision: "ALLOW",
      reason_code: "DEEPLINK_ALLOWED",
      canonical_path: "//evil.example",
      canonical_web_fallback: "https://evil.example/",
      expires_at: "2026-10-01T12:15:00Z",
    },
    {
      decision: "ALLOW",
      reason_code: "DEEPLINK_ALLOWED",
      canonical_path: "/bookings/booking-1",
      canonical_web_fallback: "https://apgic.ru/bookings/other-booking",
      expires_at: "2026-10-01T12:15:00Z",
    },
  ]) {
    const action = await resolveCanonicalUniversalLink(
      `https://apgic.ru/l/${token}`,
      {
        apiOrigin: "http://127.0.0.1:43114",
        request: async () => ({
          status: 200,
          async json() {
            return payload;
          },
        }),
      },
    );
    assert.deepEqual(action, {action: "BLOCK"});
  }
});

test("native client accepts canonical owner-scoped finance order path", async () => {
  const action = await resolveCanonicalUniversalLink(`https://apgic.ru/l/${token}`, {
    apiOrigin: "http://127.0.0.1:43114",
    sessionCookie: "__Host-apgic_session=signed",
    request: async () => ({
      status: 200,
      async json() {
        return {
          decision: "ALLOW",
          reason_code: "DEEPLINK_ALLOWED",
          canonical_path: "/orders/00000000-0000-0000-0000-000000000711/finance",
          canonical_web_fallback: "https://apgic.ru/orders/00000000-0000-0000-0000-000000000711/finance",
          expires_at: "2026-10-15T12:15:00Z",
        };
      },
    }),
  });
  assert.deepEqual(action, {action: "OPEN_APP_PATH", target: "/orders/00000000-0000-0000-0000-000000000711/finance"});
});

test("account email links accept only exact canonical origin, path and proof", () => {
  const proof = "A".repeat(43);
  for (const purpose of ["verify", "register", "reset"] as const) {
    assert.deepEqual(extractAccountEmailLink("https://apgic.ru/account#" + purpose + "=" + proof), {purpose, token: proof});
  }
  for (const url of [
    "https://evil.example/account#verify=" + proof,
    "https://apgic.ru.evil.example/account#verify=" + proof,
    "http://apgic.ru/account#verify=" + proof,
    "https://user@apgic.ru/account#verify=" + proof,
    "https://apgic.ru/account?next=evil#verify=" + proof,
    "https://apgic.ru/account#verify=" + proof + "A",
    "https://apgic.ru/account#login=" + proof,
    "https://apgic.ru/other#verify=" + proof,
  ]) assert.equal(extractAccountEmailLink(url), null);
});

test("rapid finance links only open the latest order, not a delayed launch link or response", async () => {
  const finance = (id: string) => "/orders/00000000-0000-4000-8000-00000000000" + id + "/finance";
  const urls = ["launch", "old", "new", "dispose"].map(key => "https://apgic.ru/l/v1." + key);
  let launch!: (url: string) => void, emit!: (url: string) => void;
  let unsubscribed = false;
  const releases = new Map<string, () => void>();
  const opened: string[] = [];
  const received: string[] = [];
  const answers = new Map(urls.slice(1).map((url, i) => [url, finance(String(i + 1))]));
  const stop = observeNativeLinks({
    readInitial: () => new Promise(resolve => { launch = resolve; }),
    subscribe: receive => { emit = receive; return () => { unsubscribed = true; }; },
    handle: async (url, current) => {
      received.push(url);
      const result = await resolveCanonicalUniversalLink(url, {
        request: () => new Promise(resolve => releases.set(url, () => resolve({
          status: 200,
          async json() {
            const target = answers.get(url);
            return {decision:"ALLOW", reason_code:"DEEPLINK_ALLOWED", canonical_path:target,
              canonical_web_fallback:"https://apgic.ru" + target, expires_at:"2090-10-01T12:15:00Z"};
          },
        }))),
      });
      if (current() && result.action === "OPEN_APP_PATH") opened.push(result.target);
    },
  });
  const flush = () => new Promise<void>(resolve => setImmediate(resolve));
  emit(urls[1]); emit(urls[2]);
  launch(urls[0]);
  releases.get(urls[2])!(); await flush();
  releases.get(urls[1])!(); await flush();
  emit(urls[3]); stop();
  releases.get(urls[3])!(); await flush();
  assert.equal(unsubscribed, true);
  assert.deepEqual(received, urls.slice(1));
  assert.deepEqual(opened, [finance("2")]);
});

test("deep-link native summary replaces the entire state subtree and never carries an old target", async () => {
  const {nativeDeepLinkSummary}=await import("./mobile-deep-link-client.ts");
  const pending=nativeDeepLinkSummary({status:"RESOLVING"});
  assert.equal(pending?.label,"deep-link-state:RESOLVING");
  assert.equal(pending?.detail,undefined);
  const opened=nativeDeepLinkSummary({status:"OPEN",target:"/specialists/e2e-specialist"});
  assert.notEqual(opened?.key,pending?.key);
  assert.equal(opened?.label,"deep-link-state:OPEN");
  assert.deepEqual(opened?.detail,{label:"deep-link-target:/specialists/e2e-specialist",copy:"/specialists/e2e-specialist"});
  assert.notEqual(opened?.key,nativeDeepLinkSummary({status:"OPEN",target:"/specialists/other"})?.key);
  for(const current of [
    {status:"BLOCKED",reason:"EXPIRED"} as const,
    {status:"FAIL",reason:"internal"} as const,
    {status:"RESOLVING"} as const,
  ]) {
    const next=nativeDeepLinkSummary(current);
    assert.notEqual(next?.key,opened?.key);
    assert.equal(next?.detail,undefined);
  }
  assert.equal(nativeDeepLinkSummary({status:"IDLE"}),null);
  const fallback=nativeDeepLinkSummary({status:"FALLBACK",target:"https://apgic.ru/specialists/e2e-specialist"});
  assert.notEqual(fallback?.key,opened?.key);
  assert.match(fallback?.detail?.label??"",/^deep-link-fallback:/);
});
