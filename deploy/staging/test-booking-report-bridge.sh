#!/usr/bin/env bash
# Exact-revision source gate tests. The synthetic runtime metadata here is
# complemented by the signed PostgreSQL fixture executing the bridge binary.
set -euo pipefail
repo="${1:?repository}"
base="${2:?pre-bridge commit}"
bridge="${3:?verified bridge commit}"
active="${4:?participant-schema commit}"
forward="${5:?forward descendant}"
gate="$repo/deploy/staging/check-booking-report-bridge.sh"
meta() { printf '{"service":"apgic-api","commit_sha":"%s","booking_report_compatibility":"participant-receipts-v1"}' "$1"; }
deny() { if bash "$gate" "$@" >/dev/null 2>&1; then echo "gate unexpectedly passed: $1 $2 $3" >&2; exit 1; fi; }
allow() { bash "$gate" "$@" >/dev/null; }

# Base to bridge introduces no migration. Base to active must fail independently
# of a forged metadata claim, before any migration can be invoked.
allow "$repo" "$base" "$bridge" ""
deny "$repo" "$base" "$active" "$(meta "$base")"
allow "$repo" "$bridge" "$active" "$(meta "$bridge")"
deny "$repo" "$bridge" "$active" "$(meta "$base")"
deny "$repo" "$bridge" "$active" '{"service":"apgic-api"}'
deny "$repo" "$bridge" "$active" ""
allow "$repo" "$active" "$forward" "$(meta "$active")"
deny "$repo" "$active" "$forward" "$(meta "$bridge")"
deny "$repo" "$active" "$bridge" "$(meta "$active")"
echo 'BOOKING_REPORT_BRIDGE_GATE_EXACT_SOURCE_AND_RUNTIME_METADATA_OK'
