#!/usr/bin/env python3
import json
from pathlib import Path

import yaml

ROOT = Path(__file__).resolve().parents[1]

checks = {
    "apps/mobile/android/app/src/main/AndroidManifest.xml": [
        'android:autoVerify="true"',
        'android:scheme="https"',
        'android:host="apgic.ru"',
        'android:pathPrefix="/l/"',
        'android:path="/account"',
    ],
    "apps/mobile/ios/APGIC/APGIC.entitlements": [
        "com.apple.developer.associated-domains",
        "applinks:apgic.ru",
    ],
    "apps/mobile/ios/APGIC.xcodeproj/project.pbxproj": [
        "CODE_SIGN_ENTITLEMENTS = APGIC/APGIC.entitlements;",
    ],
    "apps/mobile/ios/APGIC/AppDelegate.swift": [
        "RCTLinkingManager.application",
        "continue userActivity",
    ],
    "apps/web/src/mobile-app-link-association.ts": [
        "APGIC_ANDROID_APP_LINK_PACKAGE_NAME",
        "APGIC_ANDROID_APP_LINK_SHA256_CERT_FINGERPRINTS",
        "APGIC_IOS_APP_LINK_APP_IDS",
        'paths: ["/l/*", "/account"]',
    ],
    "apps/web/app/.well-known/assetlinks.json/route.ts": [
        "androidAssetLinksFromEnv",
        "APP_LINK_ASSOCIATION_NOT_CONFIGURED",
    ],
    "apps/web/app/.well-known/apple-app-site-association/route.ts": [
        "appleAppSiteAssociationFromEnv",
        "APP_LINK_ASSOCIATION_NOT_CONFIGURED",
    ],
    "apps/mobile/src/mobile-deep-link-client.ts": [
        "extractAccountEmailLink",
    ],
    "apps/mobile/src/App.tsx": [
        "extractAccountEmailLink(url)",
        "incomingLink={accountLink}",
    ],
    "backend/internal/mobile/deeplink.go": [
        "LinkFinanceOrder",
        'return "/orders/" + targetID + "/finance", true',
    ],
    "contracts/openapi/apgic-v1.yaml": [
        "FINANCE_ORDER",
    ],
    "packages/contracts/src/generated/apgic-v1.ts": [
        '"FINANCE_ORDER"',
    ],
    "backend/internal/mobile/deeplink_token.go": [
        "aes.NewCipher",
        "cipher.NewGCM",
        "aead.Seal",
        "aead.Open",
        "MaxDeepLinkLifetime",
        "ResolveTrustedDeepLink",
    ],
    "contracts/openapi/apgic-v1.yaml": [
        "/v1/mobile/deep-links:",
        "/v1/mobile/deep-links/resolve:",
        "DeepLinkResolution:",
    ],
}

missing = []
for relative, needles in checks.items():
    path = ROOT / relative
    if not path.is_file():
        missing.append(f"missing file: {relative}")
        continue
    text = path.read_text(encoding="utf-8")
    for needle in needles:
        if needle not in text:
            missing.append(f"{relative}: missing {needle!r}")

openapi = yaml.safe_load((ROOT / "contracts/openapi/apgic-v1.yaml").read_text(encoding="utf-8"))
r1_schema = json.loads(
    (ROOT / "contracts/jsonschema/r1-mobile-cross-surface-v1.schema.json").read_text(
        encoding="utf-8"
    )
)
openapi_resolution = (
    ((openapi.get("components") or {}).get("schemas") or {}).get("DeepLinkResolution")
    or {}
)
r1_resolution = ((r1_schema.get("$defs") or {}).get("DeepLinkResolution") or {})
if set(openapi_resolution.get("required") or []) != set(r1_resolution.get("required") or []):
    missing.append(
        "deep-link response required-field drift between OpenAPI and R1 JSON schema"
    )
openapi_props = set((openapi_resolution.get("properties") or {}).keys())
r1_props = set((r1_resolution.get("properties") or {}).keys())
if openapi_props != r1_props:
    missing.append(
        "deep-link response property drift between OpenAPI and R1 JSON schema"
    )
openapi_decisions = set(
    (((openapi_resolution.get("properties") or {}).get("decision") or {}).get("enum") or [])
)
r1_decisions = set(
    (((r1_resolution.get("properties") or {}).get("decision") or {}).get("enum") or [])
)
if openapi_decisions != r1_decisions:
    missing.append(
        "deep-link response decision enum drift between OpenAPI and R1 JSON schema"
    )

association = (ROOT / "apps/web/src/mobile-app-link-association.ts").read_text(encoding="utf-8")
for forbidden in ("TEAMID.", "AA:BB:CC:", "example.com"):
    if forbidden in association:
        missing.append(f"association source contains placeholder production identity: {forbidden}")

if missing:
    print("MOBILE DEEP-LINK CONTRACT GUARD: FAIL")
    for item in missing:
        print(f"- {item}")
    raise SystemExit(1)

print("MOBILE DEEP-LINK CONTRACT GUARD: PASS")
