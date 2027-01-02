#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
APP="$ROOT/apps/mobile/ios/build/derived/Build/Products/Debug-iphonesimulator/APGIC.app"
EVIDENCE_DIR="$ROOT/evidence"
SERVER_PID=""
UDID=""
SIMULATOR_CREATED=0
SERVER_LOG="/tmp/apgic-mobile-installation-server-ios.log"
SESSION_COOKIE=""
DEEP_LINK_URL=""
OFFLINE_HOLD_ID=""
OFFLINE_IDEMPOTENCY_KEY="mobile-offline-e2e-ios"
COMPATIBILITY_BASE_URL="http://127.0.0.1:43113"
COMPATIBILITY_CONTRACT_VERSION="0.10.0-r0-remote-config"
REMOTE_CONFIG_E2E_KEY_ID="mobile027-e2e-key"
REMOTE_CONFIG_E2E_PUBLIC_KEY_BASE64="W2SJycf9Dc9QVF58FkiG70BJHsBsfxsSMEF5foEXU14="

fail() {
  echo "IOS CAPABILITY NATIVE E2E: FAIL: $*" >&2
  if [[ -f "$SERVER_LOG" ]]; then
    tail -n 120 "$SERVER_LOG" >&2 || true
  fi
  exit 1
}

cleanup() {
  local status=$?
  trap - EXIT
  if [[ -n "$SERVER_PID" ]]; then
    kill "$SERVER_PID" 2>/dev/null || true
  fi
  if [[ -n "$UDID" ]]; then
    xcrun simctl shutdown "$UDID" >/dev/null 2>&1 || true
    if [[ "$SIMULATOR_CREATED" -eq 1 ]]; then
      xcrun simctl delete "$UDID" >/dev/null 2>&1 || true
    fi
  fi
  exit "$status"
}
trap cleanup EXIT

start_installation_server() {
  local binary="/tmp/apgic-mobile-installation-e2e-server"
  (
    cd "$ROOT/backend"
    go build -o "$binary" ./cmd/mobile-installation-e2e-server
  ) || fail "mobile installation E2E server build failed"
  APGIC_MOBILE_E2E_ADDR=127.0.0.1:43113 "$binary" >"$SERVER_LOG" 2>&1 &
  SERVER_PID=$!

  for _ in $(seq 1 60); do
    if curl -fsS http://127.0.0.1:43113/healthz >/dev/null 2>&1; then
      return 0
    fi
    if ! kill -0 "$SERVER_PID" 2>/dev/null; then
      fail "mobile installation E2E server exited before becoming ready"
    fi
    sleep 1
  done
  fail "mobile installation E2E server did not become ready"
}

bootstrap_installation_session() {
  local headers
  headers="$(mktemp)"
  curl -fsS -D "$headers" -o /tmp/apgic-installation-bootstrap-ios.json \
    -H 'content-type: application/json' \
    --data '{"free_text":"ios native installation e2e"}' \
    http://127.0.0.1:43113/v1/help-intents >/dev/null
  SESSION_COOKIE="$(
    python3 - "$headers" <<'PY'
import sys
for raw in open(sys.argv[1], encoding="utf-8", errors="ignore"):
    if raw.lower().startswith("set-cookie:"):
        cookie = raw.split(":", 1)[1].strip().split(";", 1)[0]
        if cookie.startswith("__Host-apgic_session="):
            print(cookie)
            break
PY
  )"
  rm -f "$headers"
  [[ -n "$SESSION_COOKIE" ]] || fail "signed client session cookie was not issued"
}


prepare_offline_checkout() {
  local intent_id
  local slot_id
  local confirm_output="$EVIDENCE_DIR/ios-offline-confirm.json"
  local slots_output="$EVIDENCE_DIR/ios-offline-slots.json"
  local hold_output="$EVIDENCE_DIR/ios-offline-hold.json"

  intent_id="$(
    python3 - /tmp/apgic-installation-bootstrap-ios.json <<'PY'
import json
import sys
payload = json.load(open(sys.argv[1], encoding="utf-8"))
value = payload.get("id", "")
if not value:
    raise SystemExit("bootstrap intent id missing")
print(value)
PY
  )"

  curl -fsS \
    -H "Cookie: $SESSION_COOKIE" \
    -H 'content-type: application/json' \
    --data '{"topics":["sleep"],"goals":[],"context":{}}' \
    "http://127.0.0.1:43113/v1/help-intents/$intent_id/confirm" \
    -o "$confirm_output"

  curl -fsS \
    -H "Cookie: $SESSION_COOKIE" \
    http://127.0.0.1:43113/v1/specialists/spec-lebedeva/slots \
    -o "$slots_output"

  slot_id="$(
    python3 - "$slots_output" <<'PY'
import json
import sys
payload = json.load(open(sys.argv[1], encoding="utf-8"))
slots = payload.get("slots", [])
if not slots:
    raise SystemExit("offline E2E slot missing")
print(slots[0]["id"])
PY
  )"

  curl -fsS \
    -H "Cookie: $SESSION_COOKIE" \
    -H 'content-type: application/json' \
    --data "{\"help_intent_id\":\"$intent_id\",\"slot_id\":\"$slot_id\"}" \
    http://127.0.0.1:43113/v1/slot-holds \
    -o "$hold_output"

  OFFLINE_HOLD_ID="$(
    python3 - "$hold_output" <<'PY'
import json
import sys
payload = json.load(open(sys.argv[1], encoding="utf-8"))
value = payload.get("id", "")
if not value:
    raise SystemExit("offline E2E hold id missing")
print(value)
PY
  )"
  [[ -n "$OFFLINE_HOLD_ID" ]] || fail "offline E2E hold was not created"
}

issue_deep_link() {
  local output="$EVIDENCE_DIR/ios-deeplink-issued.json"
  curl -fsS     -H 'content-type: application/json'     --data '{"kind":"SPECIALIST","target_id":"e2e-specialist"}'     http://127.0.0.1:43113/v1/mobile/deep-links     -o "$output"
  DEEP_LINK_URL="$(
    python3 "$ROOT/tools/mobile_deep_link_evidence.py" issued "$output"
  )" || fail "deep-link issue did not return a fresh canonical signed lifetime"
  [[ -n "$DEEP_LINK_URL" ]] || fail "deep-link issue did not return canonical universal URL"
}

[[ -d "$APP" ]] || fail "simulator app missing: $APP"

xcrun simctl shutdown all >/dev/null 2>&1 || true

IOS_RUNTIME="$(
  python3 - <<'PYRUNTIME'
import json
import re
import subprocess

payload = json.loads(subprocess.check_output(
    ["xcrun", "simctl", "list", "runtimes", "-j"],
    text=True,
))
candidates = []
for runtime in payload.get("runtimes", []):
    if not runtime.get("isAvailable", False):
        continue
    name = str(runtime.get("name", ""))
    identifier = str(runtime.get("identifier", ""))
    if not name.startswith("iOS ") or not identifier:
        continue
    version = tuple(int(part) for part in re.findall(r"\d+", name))
    candidates.append((version, identifier))
if not candidates:
    raise SystemExit("no available iOS simulator runtime")
candidates.sort(reverse=True)
print(candidates[0][1])
PYRUNTIME
)"
[[ -n "$IOS_RUNTIME" ]] || fail "could not select iOS simulator runtime"

IOS_DEVICE_TYPES=()
while IFS= read -r device_type; do
  if [[ -n "$device_type" ]]; then
    IOS_DEVICE_TYPES+=("$device_type")
  fi
done < <(
  python3 - <<'PYDEVICES'
import json
import subprocess

payload = json.loads(subprocess.check_output(
    ["xcrun", "simctl", "list", "devicetypes", "-j"],
    text=True,
))
types = {
    str(item.get("name", "")): str(item.get("identifier", ""))
    for item in payload.get("devicetypes", [])
    if item.get("identifier")
}
preferred = (
    "iPhone 16 Pro",
    "iPhone 16",
    "iPhone 15 Pro",
    "iPhone 15",
    "iPhone 17 Pro",
    "iPhone 17",
)
emitted = set()
for name in preferred:
    identifier = types.get(name)
    if identifier and identifier not in emitted:
        print(identifier)
        emitted.add(identifier)

for name in sorted(types):
    if not name.startswith("iPhone") or "Air" in name:
        continue
    identifier = types[name]
    if identifier and identifier not in emitted:
        print(identifier)
        emitted.add(identifier)
PYDEVICES
)

if [[ "${#IOS_DEVICE_TYPES[@]}" -eq 0 ]]; then
  fail "no supported non-Air iPhone simulator device type is available"
fi

for device_type in "${IOS_DEVICE_TYPES[@]}"; do
  candidate_name="APGIC-CI-DEVICE"
  if UDID="$(xcrun simctl create "$candidate_name" "$device_type" "$IOS_RUNTIME" 2>/tmp/apgic-ios-sim-create.log)"; then
    if [[ -n "$UDID" ]]; then
      SIMULATOR_CREATED=1
      break
    fi
  fi
  UDID=""
done

if [[ -z "$UDID" ]]; then
  cat /tmp/apgic-ios-sim-create.log >&2 2>/dev/null || true
  fail "could not create dedicated non-Air iPhone simulator"
fi

SIMULATOR_BOOT_LOG="/tmp/apgic-ios-simulator-boot.log"

boot_simulator_with_recovery() {
  local boot_attempt
  local boot_status

  for boot_attempt in 1 2; do
    rm -f "$SIMULATOR_BOOT_LOG"

    if ! xcrun simctl boot "$UDID" >/dev/null 2>&1; then
      boot_status=1
    else
      if xcrun simctl bootstatus "$UDID" -b 2>&1 | tee "$SIMULATOR_BOOT_LOG"; then
        boot_status=0
      else
        boot_status=$?
      fi
    fi

    if [[ "$boot_status" -eq 0 ]] &&
       ! grep -q "Data Migration Failed" "$SIMULATOR_BOOT_LOG" 2>/dev/null; then
      return 0
    fi

    if [[ "$boot_attempt" -eq 1 ]]; then
      echo "iOS simulator boot/data migration failed; erasing and retrying once" >&2
      xcrun simctl shutdown "$UDID" >/dev/null 2>&1 || true
      xcrun simctl erase "$UDID" >/dev/null 2>&1 ||
        fail "iOS simulator erase failed after boot/data-migration failure"
      continue
    fi

    [[ -f "$SIMULATOR_BOOT_LOG" ]] && cat "$SIMULATOR_BOOT_LOG" >&2 || true
    return 1
  done

  return 1
}

boot_simulator_with_recovery ||
  fail "iOS simulator failed clean boot after bounded migration recovery"
xcrun simctl install "$UDID" "$APP"

EMBEDDED_BUNDLE="$APP/main.jsbundle"
[[ -s "$EMBEDDED_BUNDLE" ]] ||
  fail "installed iOS E2E artifact is missing embedded main.jsbundle"
export SIMCTL_CHILD_APGIC_E2E_USE_EMBEDDED_BUNDLE=true

start_installation_server
bootstrap_installation_session
# Do not reserve the offline checkout hold before the long iOS simulator
# capability suite: it can expire before the checkout/replay proof runs.

export SIMCTL_CHILD_APGIC_E2E_COMPATIBILITY_BASE_URL=http://127.0.0.1:43113
export SIMCTL_CHILD_APGIC_E2E_CONTRACT_VERSION=0.10.0-r0-remote-config

install_idb_with_retry() {
  if command -v idb >/dev/null 2>&1; then
    return 0
  fi

  brew tap facebook/fb
  for formula in idb idb-cli idb-companion; do
    brew trust --formula "facebook/fb/$formula"
  done

  local max_attempts=4
  local attempt
  for attempt in $(seq 1 "$max_attempts"); do
    echo "Installing idb (attempt $attempt/$max_attempts)..."
    if HOMEBREW_NO_AUTO_UPDATE=1 brew install facebook/fb/idb; then
      return 0
    fi
    if [[ "$attempt" -lt "$max_attempts" ]]; then
      # A transient GitHub Releases/Homebrew resource failure must not turn a
      # healthy installed-app E2E into a false product regression. Retry the
      # dependency download, but keep the E2E itself strictly fail-closed.
      sleep $((attempt * 10))
    fi
  done

  return 1
}

install_idb_with_retry || fail "idb CLI installation failed after bounded retries"
IDB="$(command -v idb || true)"
[[ -x "$IDB" ]] || fail "idb CLI was not installed"

mkdir -p "$EVIDENCE_DIR"

# A loop of 30 or 60 observations is not a time bound: on a wedged
# AXBridge, describe-all itself can block for many seconds on every poll.
# Keep the original observation counts, but also cap each elapsed observation
# window. A 15-second call deadline lets slow healthy snapshots complete and
# still leaves time for the existing fresh simulator/launch recovery.
ax_poll_begin() {
  AX_POLL_DEADLINE=$((SECONDS + $1))
  AX_CONSECUTIVE_FAILURES=0
  AX_RECONNECT_ATTEMPTED=0
}

ax_poll_active() {
  (( SECONDS < AX_POLL_DEADLINE ))
}

ax_snapshot() {
  local output="$1"
  local remaining=$((AX_POLL_DEADLINE - SECONDS))
  # Truncate even on timeout, so a preceding genuine snapshot cannot masquerade
  # as this attempt's evidence. The collector publishes only intact JSON.
  : >"$output"
  if (( remaining <= 0 )); then
    return 124
  fi
  if (( remaining > 15 )); then
    remaining=15
  fi
  local status
  if python3 "$ROOT/tools/ios_native_ax_probe.py" "$remaining" "$IDB" "$UDID" >"$output"; then
    AX_CONSECUTIVE_FAILURES=0
    return 0
  else
    status=$?
  fi
  # Only repair the observation transport, at most once inside this existing
  # wall-clock window. A successful reconnect itself is never UI proof.
  AX_CONSECUTIVE_FAILURES=$((AX_CONSECUTIVE_FAILURES + 1))
  remaining=$((AX_POLL_DEADLINE - SECONDS))
  if (( AX_CONSECUTIVE_FAILURES >= 3 && AX_RECONNECT_ATTEMPTED == 0 && remaining >= 5 )); then
    AX_RECONNECT_ATTEMPTED=1
    if (( remaining > 8 )); then remaining=8; fi
    python3 "$ROOT/tools/ios_native_ax_probe.py" --reconnect "$remaining" "$IDB" "$UDID" || true
  fi
  return "$status"
}

json_has_ax_label() {
  local file="$1"
  local expected="$2"
  python3 - "$file" "$expected" <<'PY'
import json
import sys

try:
    with open(sys.argv[1], encoding="utf-8") as stream:
        payload = json.load(stream)
except (OSError, json.JSONDecodeError):
    # idb may produce empty or partial JSON while AXBridge reconnects.
    # That observation must be retried, never misreported as a passed state.
    raise SystemExit(1)
expected = sys.argv[2]

def walk(value):
    if isinstance(value, dict):
        if value.get("AXLabel") == expected:
            return True
        return any(walk(item) for item in value.values())
    if isinstance(value, list):
        return any(walk(item) for item in value)
    return False

raise SystemExit(0 if walk(payload) else 1)
PY
}

# CoreSimulator may acknowledge an install before SpringBoard/FrontBoard
# registers the bundle after a fresh install or simulator reboot. Prove the
# app is registered, then recover only the observed NotFound launch race.
# Never interpret a launch error as successful native capability evidence.
# All native probes share the same bounded registration recovery. Environment
# assignments at the call site remain scoped to the real simctl launch.
launch_registered_app() {
  local launch_log
  launch_log="$(mktemp)"
  local attempt
  for attempt in 1 2 3; do
    if ! xcrun simctl get_app_container "$UDID" com.apgic.ci app >/dev/null 2>&1; then
      if ! xcrun simctl install "$UDID" "$APP"; then
        rm -f "$launch_log"
        return 1
      fi
      sleep 2
    fi
    if xcrun simctl launch "$@" >"$launch_log" 2>&1; then
      cat "$launch_log"
      rm -f "$launch_log"
      return 0
    fi
    cat "$launch_log" >&2
    if ! grep -Eiq 'unknown to FrontBoard|NotFound.*[Aa]pplication|Application.*unknown' "$launch_log"; then
      rm -f "$launch_log"
      return 1
    fi
    if [[ "$attempt" -lt 3 ]]; then
      echo "iOS FrontBoard registration race; reinstall and retry ($attempt/3)" >&2
      if ! xcrun simctl install "$UDID" "$APP"; then
        rm -f "$launch_log"
        return 1
      fi
      sleep 2
    fi
  done
  rm -f "$launch_log"
  return 1
}

launch_installed_capability_state() {
  SIMCTL_CHILD_APGIC_E2E_CAPABILITY_STATE="$1" \
    launch_registered_app --terminate-running-process "$UDID" com.apgic.ci
}

assert_state() {
  local state="$1"
  local reason="$2"
  local output="$EVIDENCE_DIR/ios-capability-e2e-${state}.json"

  # simctl termination is asynchronous and AXBridge can briefly return a
  # stale accessibility tree from the prior app process. Use bounded, real
  # relaunches, but accept ONLY the fresh requested state and fallback.
  local launch_attempt observation
  for launch_attempt in 1 2 3; do
    # After an AXBridge transition failure, reset the simulator process too.
    # Merely reinstalling the app does not reset an unhealthy SpringBoard /
    # accessibility daemon. Keep the same device and built artifact.
    if [[ "$launch_attempt" -gt 1 ]]; then
      xcrun simctl shutdown "$UDID" >/dev/null 2>&1 || true
      xcrun simctl boot "$UDID" ||
        fail "state $state: simulator reboot failed"
      xcrun simctl bootstatus "$UDID" -b ||
        fail "state $state: simulator did not complete reboot"
    fi
    xcrun simctl terminate "$UDID" com.apgic.ci >/dev/null 2>&1 || true
    # A fresh container eliminates cached native permission snapshots and AX
    # bridge elements left behind by the previous OS capability scenario.
    # Reinstall the same already-built app; never synthesize an AX result.
    xcrun simctl uninstall "$UDID" com.apgic.ci >/dev/null 2>&1 || true
    xcrun simctl install "$UDID" "$APP" ||
      fail "state $state: failed to reinstall isolated simulator app"
    rm -f "$output"
    launch_installed_capability_state "$state" ||
      fail "state $state: simulator could not launch registered app"
    ax_poll_begin 90
    for observation in $(seq 1 30); do
      ax_poll_active || break
      if ax_snapshot "$output" &&
         json_has_ax_label "$output" "capability-state:${state}" &&
         json_has_ax_label "$output" "capability-fallback:${reason}"; then
        echo "iOS native E2E state $state: PASS"
        return 0
      fi
      sleep 1
    done
    echo "iOS state $state attempt $launch_attempt: no verified accessibility transition" >&2
    xcrun simctl spawn "$UDID" launchctl list 2>/dev/null | grep -F "com.apgic.ci" >&2 || true
    if [[ -s "$output" ]]; then
      python3 - "$output" <<'PY' >&2 || true
import json,sys
try:
    data=json.load(open(sys.argv[1]))
    found=[]
    def walk(node):
        if isinstance(node,dict):
            for key,value in node.items():
                if isinstance(value,str) and ("capability-state:" in value or "capability-fallback:" in value):
                    found.append((key,value[:180]))
                elif isinstance(value,(dict,list)):
                    walk(value)
        elif isinstance(node,list):
            for value in node: walk(value)
    walk(data)
    print("iOS observed capability AX labels:",found[:12],file=sys.stderr)
except (OSError,ValueError) as exc:
    print("iOS AX evidence unreadable:",type(exc).__name__,file=sys.stderr)
PY
    fi
  done

  [[ -f "$output" ]] && cat "$output" >&2 || true
  fail "state $state did not expose expected fallback $reason"
}

assert_state "DENIED" "PERMISSION_DENIED"
assert_state "RESTRICTED" "OS_RESTRICTED"
assert_state "UNAVAILABLE" "CAPABILITY_UNAVAILABLE"

assert_compatibility_policy() {
  local supported_output="$EVIDENCE_DIR/ios-compatibility-supported.json"
  local update_output="$EVIDENCE_DIR/ios-compatibility-update-required.json"
  local supported_installation_id
  local launch_attempt observation supported_verified=0 update_verified=0

  # AXBridge can become unhealthy during the preceding capability transitions.
  # A real simulator reboot after a failed observation restores the daemon,
  # and a fresh installation ID ensures a partially completed register/rotate/
  # revoke lifecycle cannot poison the next attempt's initial registration.
  # The same embedded app and mandatory AX/server assertions remain in force.
  for launch_attempt in 1 2 3; do
    if [[ "$launch_attempt" -gt 1 ]]; then
      xcrun simctl shutdown "$UDID" >/dev/null 2>&1 || true
      xcrun simctl boot "$UDID" ||
        fail "supported compatibility: simulator recovery boot failed"
      xcrun simctl bootstatus "$UDID" -b ||
        fail "supported compatibility: simulator recovery did not finish"
    fi
    supported_installation_id="$(python3 -c 'import uuid; print(uuid.uuid4())')"
    xcrun simctl terminate "$UDID" com.apgic.ci >/dev/null 2>&1 || true
    xcrun simctl uninstall "$UDID" com.apgic.ci >/dev/null 2>&1 || true
    xcrun simctl install "$UDID" "$APP" ||
      fail "supported compatibility: simulator app install failed"
    rm -f "$supported_output"
    local supported_requests_before
    supported_requests_before="$(grep -c 'APGIC native compatibility platform=IOS contract=0.8.0-r2-offline-sync status=200' "$SERVER_LOG" || true)"
    SIMCTL_CHILD_APGIC_E2E_CAPABILITY_STATE=GRANTED \
    SIMCTL_CHILD_APGIC_E2E_COMPATIBILITY_BASE_URL=http://127.0.0.1:43113 \
    SIMCTL_CHILD_APGIC_E2E_CONTRACT_VERSION=0.8.0-r2-offline-sync \
    SIMCTL_CHILD_APGIC_E2E_INSTALLATION_BASE_URL=http://127.0.0.1:43113 \
    SIMCTL_CHILD_APGIC_E2E_SESSION_COOKIE="$SESSION_COOKIE" \
    SIMCTL_CHILD_APGIC_E2E_INSTALLATION_ID="$supported_installation_id" \
    SIMCTL_CHILD_APGIC_E2E_INSTALLATION_PLATFORM=IOS \
      launch_registered_app --terminate-running-process "$UDID" com.apgic.ci --apgic-e2e-contract-version 0.8.0-r2-offline-sync >/dev/null ||
      fail "supported compatibility: app launch failed"
    ax_poll_begin 120
    for observation in $(seq 1 60); do
      ax_poll_active || break
      if ax_snapshot "$supported_output" &&
         json_has_ax_label "$supported_output" "installation-e2e:PASS" &&
         json_has_ax_label "$supported_output" "installation-e2e-state:REVOKED" &&
         json_has_ax_label "$supported_output" "installation-e2e-generation:2" &&
         ! json_has_ax_label "$supported_output" "compatibility-status:UPDATE_REQUIRED" &&
         [[ "$(grep -c 'APGIC native compatibility platform=IOS contract=0.8.0-r2-offline-sync status=200' "$SERVER_LOG" || true)" -gt "$supported_requests_before" ]]; then
        supported_verified=1
        break
      fi
      sleep 1
    done
    [[ "$supported_verified" -eq 1 ]] && break
    echo "iOS supported compatibility attempt $launch_attempt: state evidence incomplete" >&2
    xcrun simctl spawn "$UDID" launchctl list 2>/dev/null | grep -F "com.apgic.ci" >&2 || true
    describe_compatibility_evidence "$supported_output"
    [[ -f "$supported_output" ]] && cat "$supported_output" >&2 || true
  done
  [[ "$supported_verified" -eq 1 ]] ||
    fail "supported previous iOS contract did not remain usable under the updated backend contract"
  echo "iOS supported previous contract remained operational: PASS"

  for launch_attempt in 1 2 3; do
    # A failed AXBridge observation can leave SpringBoard/accessibility daemons
    # stale even after app reinstall. Reboot only after a failed attempt;
    # never accept unverified UI evidence or skip the required update action.
    if [[ "$launch_attempt" -gt 1 ]]; then
      xcrun simctl shutdown "$UDID" >/dev/null 2>&1 || true
      xcrun simctl boot "$UDID" ||
        fail "unsupported compatibility: simulator recovery boot failed"
      xcrun simctl bootstatus "$UDID" -b ||
        fail "unsupported compatibility: simulator recovery did not finish"
    fi
    xcrun simctl terminate "$UDID" com.apgic.ci >/dev/null 2>&1 || true
    xcrun simctl uninstall "$UDID" com.apgic.ci >/dev/null 2>&1 || true
    xcrun simctl install "$UDID" "$APP" ||
      fail "unsupported compatibility: simulator app install failed"
    rm -f "$update_output"
    local unsupported_requests_before
    unsupported_requests_before="$(grep -c 'APGIC native compatibility platform=IOS contract=0.7.0-unsupported status=200' "$SERVER_LOG" || true)"
    SIMCTL_CHILD_APGIC_E2E_CAPABILITY_STATE=GRANTED \
    SIMCTL_CHILD_APGIC_E2E_COMPATIBILITY_BASE_URL=http://127.0.0.1:43113 \
    SIMCTL_CHILD_APGIC_E2E_CONTRACT_VERSION=0.7.0-unsupported \
      launch_registered_app --terminate-running-process "$UDID" com.apgic.ci --apgic-e2e-contract-version 0.7.0-unsupported >/dev/null ||
      fail "unsupported compatibility: app launch failed"
    ax_poll_begin 120
    for observation in $(seq 1 60); do
      ax_poll_active || break
      if ax_snapshot "$update_output" &&
         json_has_ax_label "$update_output" "compatibility-e2e:PASS" &&
         json_has_ax_label "$update_output" "compatibility-status:UPDATE_REQUIRED" &&
         json_has_ax_label "$update_output" "compatibility-reason:CLIENT_CONTRACT_UNSUPPORTED" &&
         json_has_ax_label "$update_output" "compatibility-update-reason:INCOMPATIBLE_CRITICAL" &&
         json_has_ax_label "$update_output" "compatibility-update-action" &&
         [[ "$(grep -c 'APGIC native compatibility platform=IOS contract=0.7.0-unsupported status=200' "$SERVER_LOG" || true)" -gt "$unsupported_requests_before" ]]; then
        update_verified=1
        break
      fi
      sleep 1
    done
    [[ "$update_verified" -eq 1 ]] && break
    echo "iOS unsupported compatibility attempt $launch_attempt: state evidence incomplete" >&2
    xcrun simctl spawn "$UDID" launchctl list 2>/dev/null | grep -F "com.apgic.ci" >&2 || true
    describe_compatibility_evidence "$update_output"
  done
  [[ "$update_verified" -eq 1 ]] ||
    fail "incompatible iOS client did not expose governed update-required UX"
  echo "iOS installed-app compatibility + governed update path: PASS"
}

describe_compatibility_evidence() {
  local path="$1"
  if [[ ! -s "$path" ]]; then
    echo "iOS compatibility AX evidence missing or empty" >&2
    return 0
  fi
  python3 - "$path" <<'PY' >&2 || true
import json, sys
try:
    with open(sys.argv[1], encoding="utf-8") as stream:
        payload = json.load(stream)
    labels = []
    def visit(node):
        if isinstance(node, dict):
            label = node.get("AXLabel")
            if isinstance(label, str) and (label.startswith("installation-e2e") or
                label.startswith("compatibility-")):
                labels.append(label)
            for value in node.values():
                if isinstance(value, (list, dict)):
                    visit(value)
        elif isinstance(node, list):
            for value in node:
                visit(value)
    visit(payload)
    print("iOS observed compatibility labels:", labels[:30], file=sys.stderr)
except (OSError, ValueError) as exc:
    print("iOS compatibility AX JSON unreadable:", type(exc).__name__, file=sys.stderr)
PY
}

assert_remote_config_kill_switch() {
  local network_output="$EVIDENCE_DIR/ios-remote-config-network.json"
  local cached_output="$EVIDENCE_DIR/ios-remote-config-last-known-safe.json"
  local network_proved=false
  local network_requests_before
  local consultation_id="mobile027-ios-kill-switch"
  local events="MICROPHONE_PERMISSION_GRANTED,NETWORK_TRANSPORT_CHANGED:CELLULAR,APP_FOREGROUND"
  network_requests_before="$(grep -c 'APGIC native signed remote config HTTP status=200' "$SERVER_LOG" || true)"
  rm -f "$network_output" "$cached_output"

  # The preceding test uses an intentionally incompatible launch contract.
  # Start the policy proof with a fresh app container/process; retain the
  # container between network and offline phases so it proves persistence.
  xcrun simctl terminate "$UDID" com.apgic.ci >/dev/null 2>&1 || true
  xcrun simctl uninstall "$UDID" com.apgic.ci >/dev/null 2>&1 || true
  xcrun simctl install "$UDID" "$APP" || fail "remote config: simulator app install failed"
  SIMCTL_CHILD_APGIC_E2E_CAPABILITY_STATE=GRANTED   SIMCTL_CHILD_APGIC_E2E_COMPATIBILITY_BASE_URL="$COMPATIBILITY_BASE_URL"   SIMCTL_CHILD_APGIC_E2E_CONTRACT_VERSION="$COMPATIBILITY_CONTRACT_VERSION"   SIMCTL_CHILD_APGIC_E2E_REMOTE_CONFIG_BASE_URL=http://127.0.0.1:43113   SIMCTL_CHILD_APGIC_E2E_REMOTE_CONFIG_KEY_ID="$REMOTE_CONFIG_E2E_KEY_ID"   SIMCTL_CHILD_APGIC_E2E_REMOTE_CONFIG_PUBLIC_KEY_BASE64="$REMOTE_CONFIG_E2E_PUBLIC_KEY_BASE64"   SIMCTL_CHILD_APGIC_E2E_REALTIME_EVENTS="$events"   SIMCTL_CHILD_APGIC_E2E_REALTIME_CONSULTATION_ID="$consultation_id"     launch_registered_app --terminate-running-process "$UDID" com.apgic.ci --apgic-e2e-contract-version "$COMPATIBILITY_CONTRACT_VERSION" >/dev/null || fail "remote config: app launch failed"

  ax_poll_begin 120
  for _ in $(seq 1 60); do
    ax_poll_active || break
    if ax_snapshot "$network_output" &&
       python3 "$ROOT/tools/mobile_remote_config_evidence.py" ios NETWORK "$network_output" &&
       [[ "$(grep -c 'APGIC native signed remote config HTTP status=200' "$SERVER_LOG" || true)" -gt "$network_requests_before" ]]; then
      network_proved=true
      break
    fi
    sleep 1
  done

  if [[ "$network_proved" != true ]]; then
    echo "Signed remote config HTTP requests before=$network_requests_before after=$(grep -c 'APGIC native signed remote config HTTP status=200' "$SERVER_LOG" || true)" >&2
    [[ -f "$network_output" ]] && cat "$network_output" >&2 || true
    fail "iOS did not prove the complete signed remote config and realtime kill switch from canonical backend"
  fi

  xcrun simctl terminate "$UDID" com.apgic.ci >/dev/null 2>&1 || true
  SIMCTL_CHILD_APGIC_E2E_CAPABILITY_STATE=GRANTED   SIMCTL_CHILD_APGIC_E2E_COMPATIBILITY_BASE_URL="$COMPATIBILITY_BASE_URL"   SIMCTL_CHILD_APGIC_E2E_CONTRACT_VERSION="$COMPATIBILITY_CONTRACT_VERSION"   SIMCTL_CHILD_APGIC_E2E_REMOTE_CONFIG_BASE_URL=http://127.0.0.1:43199   SIMCTL_CHILD_APGIC_E2E_REMOTE_CONFIG_KEY_ID="$REMOTE_CONFIG_E2E_KEY_ID"   SIMCTL_CHILD_APGIC_E2E_REMOTE_CONFIG_PUBLIC_KEY_BASE64="$REMOTE_CONFIG_E2E_PUBLIC_KEY_BASE64"   SIMCTL_CHILD_APGIC_E2E_REALTIME_EVENTS="$events"   SIMCTL_CHILD_APGIC_E2E_REALTIME_CONSULTATION_ID="$consultation_id"     launch_registered_app --terminate-running-process "$UDID" com.apgic.ci --apgic-e2e-contract-version "$COMPATIBILITY_CONTRACT_VERSION" >/dev/null || fail "remote config: app launch failed"

  local cached_observations=0
  ax_poll_begin 120
  for _ in $(seq 1 60); do
    ax_poll_active || break
    if ax_snapshot "$cached_output"; then
      cached_observations=$((cached_observations + 1))
      if python3 "$ROOT/tools/mobile_remote_config_evidence.py" ios LAST_KNOWN_SAFE "$cached_output"; then
        echo "iOS signed remote config kill-switch + restart last-known-safe: PASS"
        return 0
      fi
    fi
    sleep 1
  done

  if (( cached_observations == 0 )); then
    fail "iOS last-known-safe remote config unverified: no fresh AXBridge observation after restart"
  fi
  [[ -f "$cached_output" ]] && cat "$cached_output" >&2 || true
  fail "iOS did not preserve last-known-safe remote config across restart"
}

assert_installation_lifecycle() {
  local installation_id
  local output="$EVIDENCE_DIR/ios-installation-e2e.json"
  installation_id="$(python3 -c 'import uuid; print(uuid.uuid4())')"

  xcrun simctl terminate "$UDID" com.apgic.ci >/dev/null 2>&1 || true
  SIMCTL_CHILD_APGIC_E2E_CAPABILITY_STATE=GRANTED \
  SIMCTL_CHILD_APGIC_E2E_INSTALLATION_BASE_URL=http://127.0.0.1:43113 \
  SIMCTL_CHILD_APGIC_E2E_SESSION_COOKIE="$SESSION_COOKIE" \
  SIMCTL_CHILD_APGIC_E2E_INSTALLATION_ID="$installation_id" \
  SIMCTL_CHILD_APGIC_E2E_INSTALLATION_PLATFORM=IOS \
    launch_registered_app "$UDID" com.apgic.ci >/dev/null

  ax_poll_begin 120
  for _ in $(seq 1 60); do
    ax_poll_active || break
    if ax_snapshot "$output" &&
       grep -q 'installation-e2e:PASS' "$output" &&
       grep -q 'installation-e2e-state:REVOKED' "$output" &&
       grep -q 'installation-e2e-generation:2' "$output"; then
      curl -fsS -H "Cookie: $SESSION_COOKIE" http://127.0.0.1:43113/v1/mobile/installations \
        -o "$EVIDENCE_DIR/ios-installation-server-state.json"
      python3 - "$EVIDENCE_DIR/ios-installation-server-state.json" "$installation_id" <<'PY'
import json
import sys
payload = json.load(open(sys.argv[1], encoding="utf-8"))
installation_id = sys.argv[2]
matches = [item for item in payload.get("installations", []) if item.get("id") == installation_id]
if len(matches) != 1:
    raise SystemExit("expected exactly one installation record")
item = matches[0]
if item.get("state") != "REVOKED" or item.get("push_generation") != 2 or item.get("push_endpoint"):
    raise SystemExit(f"unexpected canonical installation state: {item!r}")
PY
      echo "iOS installed-app installation lifecycle: PASS"
      return 0
    fi
    sleep 1
  done

  [[ -f "$output" ]] && cat "$output" >&2 || true
  fail "installed app did not complete register/rotate/revoke lifecycle"
}


json_has_ax_label_fragment() {
  local file="$1"
  local required_prefix="$2"
  local required_fragment="$3"
  python3 - "$file" "$required_prefix" "$required_fragment" <<'PY'
import json
import sys

payload = json.load(open(sys.argv[1], encoding="utf-8"))
prefix = sys.argv[2]
fragment = sys.argv[3]

def walk(value):
    if isinstance(value, dict):
        label = value.get("AXLabel")
        if isinstance(label, str) and label.startswith(prefix) and fragment in label:
            return True
        return any(walk(item) for item in value.values())
    if isinstance(value, list):
        return any(walk(item) for item in value)
    return False

raise SystemExit(0 if walk(payload) else 1)
PY
}

assert_workspace_switch() {
  local output="$EVIDENCE_DIR/ios-workspace-e2e.json"

  xcrun simctl terminate "$UDID" com.apgic.ci >/dev/null 2>&1 || true
  SIMCTL_CHILD_APGIC_E2E_CAPABILITY_STATE=GRANTED \
  SIMCTL_CHILD_APGIC_E2E_WORKSPACE_BASE_URL=http://127.0.0.1:43113 \
  SIMCTL_CHILD_APGIC_E2E_WORKSPACE_SESSION_COOKIE="$SESSION_COOKIE" \
    launch_registered_app "$UDID" com.apgic.ci >/dev/null

  ax_poll_begin 120
  for _ in $(seq 1 60); do
    ax_poll_active || break
    if ax_snapshot "$output" &&
       json_has_ax_label "$output" "workspace-e2e:PASS" &&
       json_has_ax_label "$output" "workspace-e2e-kinds:CLIENT|SPECIALIST|ORGANIZATION" &&
       json_has_ax_label "$output" "workspace-e2e-foreign-denied:true"; then
      echo "iOS installed-app one-Identity multi-role workspace switching: PASS"
      return 0
    fi
    sleep 1
  done

  [[ -f "$output" ]] && cat "$output" >&2 || true
  fail "installed iOS app did not prove CLIENT/SPECIALIST/ORGANIZATION workspace switching"
}

assert_deep_link_runtime() {
  local output="$EVIDENCE_DIR/ios-deeplink-e2e.json"
  local expected_target="/specialists/e2e-specialist"

  # The signed link expires after 15 minutes; issue at its actual journey.
  issue_deep_link

  xcrun simctl terminate "$UDID" com.apgic.ci >/dev/null 2>&1 || true
  SIMCTL_CHILD_APGIC_E2E_CAPABILITY_STATE=GRANTED   SIMCTL_CHILD_APGIC_E2E_DEEP_LINK_BASE_URL=http://127.0.0.1:43113   SIMCTL_CHILD_APGIC_E2E_DEEP_LINK_URL="$DEEP_LINK_URL"     launch_registered_app "$UDID" com.apgic.ci >/dev/null

  ax_poll_begin 120
  for _ in $(seq 1 60); do
    ax_poll_active || break
    if ax_snapshot "$output" &&
       json_has_ax_label "$output" "deep-link-state:OPEN" &&
       json_has_ax_label "$output" "deep-link-target:${expected_target}" &&
       python3 "$ROOT/tools/mobile_deep_link_evidence.py" ios "$expected_target" "$output"; then
      echo "iOS installed-app canonical deep-link resolution: PASS"
      return 0
    fi
    sleep 1
  done

  [[ -f "$output" ]] && cat "$output" >&2 || true
  fail "installed iOS app did not resolve canonical deep link"
}

assert_notification_runtime() {
  local output="$EVIDENCE_DIR/ios-notification-e2e.json"
  local delivery_id="00000000-0000-0000-0000-00000000e701"
  local intent_id="00000000-0000-0000-0000-00000000e702"

  xcrun simctl terminate "$UDID" com.apgic.ci >/dev/null 2>&1 || true
  SIMCTL_CHILD_APGIC_E2E_CAPABILITY_STATE=GRANTED \
  SIMCTL_CHILD_APGIC_E2E_NOTIFICATION_BASE_URL=http://127.0.0.1:43113 \
  SIMCTL_CHILD_APGIC_E2E_NOTIFICATION_SESSION_COOKIE="$SESSION_COOKIE" \
  SIMCTL_CHILD_APGIC_E2E_NOTIFICATION_DELIVERY_ID="$delivery_id" \
  SIMCTL_CHILD_APGIC_E2E_NOTIFICATION_INTENT_ID="$intent_id" \
    launch_registered_app "$UDID" com.apgic.ci >/dev/null

  ax_poll_begin 120
  for _ in $(seq 1 60); do
    ax_poll_active || break
    if ax_snapshot "$output" &&
       json_has_ax_label "$output" "notification-e2e:PASS" &&
       json_has_ax_label "$output" "notification-e2e-intent:$intent_id" &&
       json_has_ax_label "$output" "notification-e2e-preview:GENERIC"; then
      echo "iOS installed-app canonical notification transport: PASS"
      return 0
    fi
    sleep 1
  done

  [[ -f "$output" ]] && cat "$output" >&2 || true
  fail "installed iOS app did not resolve canonical notification transport"
}

assert_offline_mutation_restart() {
  local pending_output="$EVIDENCE_DIR/ios-offline-mutation-pending.json"
  local confirmed_output="$EVIDENCE_DIR/ios-offline-mutation-confirmed.json"
  local replay_output="$EVIDENCE_DIR/ios-offline-mutation-server-replay.json"
  local side_effect
  local pending_verified=false confirmed_verified=false

  xcrun simctl terminate "$UDID" com.apgic.ci >/dev/null 2>&1 || true
  SIMCTL_CHILD_APGIC_E2E_CAPABILITY_STATE=GRANTED \
  SIMCTL_CHILD_APGIC_E2E_OFFLINE_MUTATION_BASE_URL=http://127.0.0.1:43113 \
  SIMCTL_CHILD_APGIC_E2E_OFFLINE_MUTATION_SESSION_COOKIE="$SESSION_COOKIE" \
  SIMCTL_CHILD_APGIC_E2E_OFFLINE_MUTATION_HOLD_ID="$OFFLINE_HOLD_ID" \
  SIMCTL_CHILD_APGIC_E2E_OFFLINE_MUTATION_IDEMPOTENCY_KEY="$OFFLINE_IDEMPOTENCY_KEY" \
  SIMCTL_CHILD_APGIC_E2E_OFFLINE_MUTATION_METHOD_CODE=BANK_CARD \
    launch_registered_app "$UDID" com.apgic.ci >/dev/null

  ax_poll_begin 120
  for _ in $(seq 1 60); do
    ax_poll_active || break
    if ax_snapshot "$pending_output" &&
       json_has_ax_label "$pending_output" "offline-mutation-e2e:LOCAL_PENDING" &&
       json_has_ax_label "$pending_output" "offline-mutation-attempts:1"; then
      pending_verified=true
      break
    fi
    sleep 1
  done
  if [[ "$pending_verified" != true ]]; then
    echo "iOS offline checkout failed to expose LOCAL_PENDING; final genuine AX snapshot:" >&2
    if [[ -s "$pending_output" ]]; then
      python3 - "$pending_output" <<'PY' >&2 || true
import json,sys
try:
    data=json.load(open(sys.argv[1],encoding="utf-8"))
except (OSError,json.JSONDecodeError) as exc:
    print("iOS AX snapshot unavailable:",exc)
    raise SystemExit(0)
def walk(v):
    if isinstance(v,dict):
        label=v.get("AXLabel")
        if isinstance(label,str) and ("offline-mutation" in label or "Offline mutation" in label):
            print(label)
        for item in v.values(): walk(item)
    elif isinstance(v,list):
        for item in v: walk(item)
walk(data)
PY
    else
      echo "iOS idb produced no usable accessibility snapshot" >&2
    fi
    fail "offline checkout did not remain LOCAL_PENDING after committed response was lost"
  fi

  xcrun simctl terminate "$UDID" com.apgic.ci >/dev/null 2>&1 || true
  SIMCTL_CHILD_APGIC_E2E_CAPABILITY_STATE=GRANTED \
  SIMCTL_CHILD_APGIC_E2E_OFFLINE_MUTATION_BASE_URL=http://127.0.0.1:43113 \
  SIMCTL_CHILD_APGIC_E2E_OFFLINE_MUTATION_SESSION_COOKIE="$SESSION_COOKIE" \
    launch_registered_app "$UDID" com.apgic.ci >/dev/null

  ax_poll_begin 120
  for _ in $(seq 1 60); do
    ax_poll_active || break
    if ax_snapshot "$confirmed_output" &&
       json_has_ax_label "$confirmed_output" "offline-mutation-e2e:SERVER_CONFIRMED" &&
       json_has_ax_label "$confirmed_output" "offline-mutation-attempts:2"; then
      confirmed_verified=true
      break
    fi
    sleep 1
  done
  [[ "$confirmed_verified" == true ]] ||
    fail "offline checkout did not recover from persisted queue after app restart"

  curl -fsS \
    -H "Cookie: $SESSION_COOKIE" \
    -H "Idempotency-Key: $OFFLINE_IDEMPOTENCY_KEY" \
    -H "X-Correlation-Id: offline:$OFFLINE_IDEMPOTENCY_KEY" \
    -H 'content-type: application/json' \
    --data "{\"hold_id\":\"$OFFLINE_HOLD_ID\",\"method_code\":\"BANK_CARD\"}" \
    http://127.0.0.1:43113/v1/mobile/checkout-instructions \
    -o "$replay_output"

  side_effect="$(
    python3 - "$replay_output" <<'PY'
import json
import sys
payload = json.load(open(sys.argv[1], encoding="utf-8"))
if payload.get("outcome") != "DUPLICATE_APPLIED":
    raise SystemExit(f"unexpected retry outcome: {payload!r}")
side_effect = payload.get("side_effect_ref", "")
checkout = payload.get("checkout") or {}
if not side_effect.startswith("checkout/") or side_effect != "checkout/" + checkout.get("id", ""):
    raise SystemExit(f"unexpected side effect: {payload!r}")
print(side_effect)
PY
  )"
  json_has_ax_label "$confirmed_output" "offline-mutation-side-effect:${side_effect}" ||
    fail "installed app and server replay disagree on canonical checkout side effect"

  echo "iOS installed-app offline checkout restart/retry: PASS"
}

assert_realtime_lifecycle() {
  local output="$EVIDENCE_DIR/ios-realtime-e2e.json"
  local rejoin_output="$EVIDENCE_DIR/ios-realtime-rejoin.json"
  local consultation_id="mobile009-ios-rejoin"
  local events="MICROPHONE_PERMISSION_REVOKED,NETWORK_OFFLINE,NETWORK_ONLINE,MICROPHONE_PERMISSION_GRANTED,NETWORK_TRANSPORT_CHANGED:CELLULAR,SCREEN_LOCKED,SCREEN_UNLOCKED,JOIN_AUTH_EXPIRED,APP_BACKGROUND,APP_FOREGROUND,AUDIO_ROUTE_CHANGED:BLUETOOTH,INTERRUPTION_BEGAN,NETWORK_ONLINE,INTERRUPTION_ENDED"

  xcrun simctl privacy "$UDID" grant microphone com.apgic.ci >/dev/null ||
    fail "failed to grant iOS microphone permission for realtime E2E"

  launch_realtime() {
    xcrun simctl terminate "$UDID" com.apgic.ci >/dev/null 2>&1 || true
    SIMCTL_CHILD_APGIC_E2E_CAPABILITY_STATE=GRANTED     SIMCTL_CHILD_APGIC_E2E_REALTIME_EVENTS="$events"     SIMCTL_CHILD_APGIC_E2E_REALTIME_CONSULTATION_ID="$consultation_id"       launch_registered_app "$UDID" com.apgic.ci >/dev/null
  }

  realtime_ready() {
    local target="$1"
    ax_snapshot "$target" &&
      json_has_ax_label "$target" "realtime-e2e:PASS" &&
      json_has_ax_label "$target" "realtime-phase:CONNECTED" &&
      json_has_ax_label "$target" "realtime-business-transition:NONE" &&
      json_has_ax_label_fragment "$target" "realtime-audio-route:" "" &&
      json_has_ax_label_fragment "$target" "realtime-audio-route-observed:" "BLUETOOTH" &&
      json_has_ax_label "$target" "realtime-app-state:FOREGROUND" &&
      json_has_ax_label "$target" "realtime-network-state:ONLINE" &&
      json_has_ax_label_fragment "$target" "realtime-network-transport:" "" &&
      json_has_ax_label_fragment "$target" "realtime-network-transport-observed:" "CELLULAR" &&
      json_has_ax_label "$target" "realtime-screen-state:UNLOCKED" &&
      json_has_ax_label "$target" "realtime-join-auth-state:VALID" &&
      json_has_ax_label "$target" "realtime-consultation-id:${consultation_id}" &&
      json_has_ax_label "$target" "realtime-action-connect:true" &&
      json_has_ax_label "$target" "realtime-action-reconnect:true" &&
      json_has_ax_label "$target" "realtime-action-pause:true" &&
      json_has_ax_label "$target" "realtime-action-route:true" &&
      json_has_ax_label "$target" "realtime-action-auth:true"
  }

  ambient_technical_degraded() {
    local target="$1"
    [[ -f "$target" ]] &&
      json_has_ax_label "$target" "realtime-e2e:PASS" &&
      json_has_ax_label "$target" "realtime-phase:DEGRADED" &&
      json_has_ax_label "$target" "realtime-business-transition:NONE" &&
      json_has_ax_label_fragment "$target" "realtime-audio-route:" "" &&
      json_has_ax_label_fragment "$target" "realtime-audio-route-observed:" "BLUETOOTH" &&
      json_has_ax_label "$target" "realtime-app-state:FOREGROUND" &&
      json_has_ax_label "$target" "realtime-network-state:ONLINE" &&
      json_has_ax_label_fragment "$target" "realtime-network-transport:" "" &&
      json_has_ax_label_fragment "$target" "realtime-network-transport-observed:" "CELLULAR" &&
      json_has_ax_label "$target" "realtime-screen-state:UNLOCKED" &&
      json_has_ax_label "$target" "realtime-join-auth-state:VALID" &&
      json_has_ax_label "$target" "realtime-consultation-id:${consultation_id}" &&
      json_has_ax_label "$target" "realtime-action-connect:true" &&
      json_has_ax_label "$target" "realtime-action-reconnect:true" &&
      json_has_ax_label "$target" "realtime-action-pause:true" &&
      json_has_ax_label "$target" "realtime-action-route:true" &&
      json_has_ax_label "$target" "realtime-action-auth:true"
  }

  # Hosted iOS simulators can inject a real AVAudioSession interruption after
  # the scripted lifecycle reaches its terminal state. Do not accept DEGRADED
  # as success: retry the exact same canonical consultation only when every
  # other expected invariant is already proven, and keep CONNECTED mandatory.
  # Hosted simulators can transiently interrupt AVAudioSession; retry only
  # when the existing ambient-DEGRADED predicate proves all other invariants.
  # CONNECTED remains mandatory; non-ambient deviations fail immediately.
  local ambient_attempts=5
  local ambient_settle_seconds=10
  local first_pass=false
  local initial_attempt
  for initial_attempt in $(seq 1 "$ambient_attempts"); do
    launch_realtime
    ax_poll_begin 120
    for _ in $(seq 1 60); do
      ax_poll_active || break
      if realtime_ready "$output"; then
        first_pass=true
        break 2
      fi
      sleep 1
    done

    if ambient_technical_degraded "$output"; then
      echo "iOS initial realtime attempt $initial_attempt ended in ambient technical DEGRADED state; retrying same consultation"
      sleep "$ambient_settle_seconds"
      continue
    fi

    [[ -f "$output" ]] && cat "$output" >&2 || true
    fail "installed iOS app violated initial realtime lifecycle invariants"
  done
  if [[ "$first_pass" != "true" ]]; then
    [[ -f "$output" ]] && cat "$output" >&2 || true
    fail "installed iOS app did not complete native realtime lifecycle proof after bounded ambient-degradation retries"
  fi

  local rejoin_attempt
  for rejoin_attempt in $(seq 1 "$ambient_attempts"); do
    launch_realtime
    ax_poll_begin 120
    for _ in $(seq 1 60); do
      ax_poll_active || break
      if realtime_ready "$rejoin_output"; then
        echo "iOS installed-app native realtime lifecycle + restart/rejoin: PASS"
        return 0
      fi
      sleep 1
    done

    if ambient_technical_degraded "$rejoin_output"; then
      echo "iOS rejoin attempt $rejoin_attempt ended in ambient technical DEGRADED state; retrying same consultation"
      sleep "$ambient_settle_seconds"
      continue
    fi

    [[ -f "$rejoin_output" ]] && cat "$rejoin_output" >&2 || true
    fail "installed iOS app violated realtime restart/rejoin invariants"
  done

  [[ -f "$rejoin_output" ]] && cat "$rejoin_output" >&2 || true
  fail "installed iOS app did not rejoin the same canonical consultation after bounded restart retries"
}

assert_accessibility_runtime() {
  local output="$EVIDENCE_DIR/ios-accessibility-e2e.json"
  local large_text_output="$EVIDENCE_DIR/ios-accessibility-large-text.json"

  launch_accessibility_probe() {
    local target="$1"
    xcrun simctl terminate "$UDID" com.apgic.ci >/dev/null 2>&1 || true
    SIMCTL_CHILD_APGIC_E2E_CAPABILITY_STATE=GRANTED \
    SIMCTL_CHILD_APGIC_E2E_ACCESSIBILITY=true \
      launch_registered_app "$UDID" com.apgic.ci >/dev/null

    ax_poll_begin 120
    for _ in $(seq 1 60); do
      ax_poll_active || break
      if ax_snapshot "$target" &&
         json_has_ax_label "$target" "a11y-action-primary" &&
         json_has_ax_label "$target" "a11y-action-secondary"; then
        return 0
      fi
      sleep 1
    done
    return 1
  }

  launch_accessibility_probe "$output" ||
    fail "iOS AXBridge did not expose critical accessibility actions"

  python3 - "$output" <<'PY'
import json
import sys

payload = json.load(open(sys.argv[1], encoding="utf-8"))

flat = []
def walk(value):
    if isinstance(value, dict):
        flat.append(value)
        for child in value.values():
            walk(child)
    elif isinstance(value, list):
        for child in value:
            walk(child)
walk(payload)

def find(label):
    for index, node in enumerate(flat):
        if node.get("AXLabel") == label:
            return index, node
    raise SystemExit(f"missing AXLabel {label}")

primary_i, primary = find("a11y-action-primary")
secondary_i, secondary = find("a11y-action-secondary")
if primary_i >= secondary_i:
    raise SystemExit("critical iOS accessibility order is not deterministic")

for label, node in (("primary", primary), ("secondary", secondary)):
    serialized = json.dumps(node, ensure_ascii=False).lower()
    if "button" not in serialized:
        raise SystemExit(f"{label} action does not expose button semantics through AXBridge")
PY

  xcrun simctl ui "$UDID" content_size accessibility-extra-extra-large >/dev/null 2>&1 ||
    fail "iOS Simulator could not enable accessibility text size"
  launch_accessibility_probe "$large_text_output" ||
    fail "iOS critical actions became inaccessible under accessibility text scaling"
  xcrun simctl ui "$UDID" content_size medium >/dev/null 2>&1 || true

  echo "iOS AXBridge screen-reader semantics + accessibility text scaling: PASS"
}

assert_help_intent_confirmation() {
  local output="$EVIDENCE_DIR/ios-demand-e2e.json"

  xcrun simctl terminate "$UDID" com.apgic.ci >/dev/null 2>&1 || true
  SIMCTL_CHILD_APGIC_E2E_CAPABILITY_STATE=GRANTED \
  SIMCTL_CHILD_APGIC_E2E_COMPATIBILITY_BASE_URL="$COMPATIBILITY_BASE_URL" \
  SIMCTL_CHILD_APGIC_E2E_CONTRACT_VERSION="$COMPATIBILITY_CONTRACT_VERSION" \
  SIMCTL_CHILD_APGIC_E2E_DEMAND_BASE_URL=http://127.0.0.1:43113 \
  SIMCTL_CHILD_APGIC_E2E_DEMAND_SESSION_COOKIE="$SESSION_COOKIE" \
  SIMCTL_CHILD_APGIC_E2E_DEMAND_FREE_TEXT="anxiety sleep" \
  SIMCTL_CHILD_APGIC_E2E_DEMAND_CORRECTED_TOPICS="sleep" \
    launch_registered_app "$UDID" com.apgic.ci >/dev/null

  ax_poll_begin 120
  for _ in $(seq 1 60); do
    ax_poll_active || break
    if ax_snapshot "$output" &&
       json_has_ax_label "$output" "demand-e2e:PASS" &&
       json_has_ax_label "$output" "demand-e2e-diagnosis:false" &&
       json_has_ax_label "$output" "demand-e2e-correction:true" &&
       json_has_ax_label "$output" "demand-e2e-topics:sleep"; then
      echo "iOS installed-app HelpIntent interpretation/correction/no-diagnosis: PASS"
      return 0
    fi
    sleep 1
  done

  [[ -f "$output" ]] && cat "$output" >&2 || true
  fail "installed iOS app did not prove HelpIntent correction/no-diagnosis flow"
}

assert_tenant_isolation() {
  local output="$EVIDENCE_DIR/ios-capability-e2e-auth001.json"

  xcrun simctl terminate "$UDID" com.apgic.ci >/dev/null 2>&1 || true
  SIMCTL_CHILD_APGIC_E2E_CAPABILITY_STATE=GRANTED \
  SIMCTL_CHILD_APGIC_E2E_COMPATIBILITY_BASE_URL="$COMPATIBILITY_BASE_URL" \
  SIMCTL_CHILD_APGIC_E2E_CONTRACT_VERSION="$COMPATIBILITY_CONTRACT_VERSION" \
  SIMCTL_CHILD_APGIC_E2E_AUTHZ_BASE_URL=http://127.0.0.1:43113 \
  SIMCTL_CHILD_APGIC_E2E_AUTHZ_SESSION_COOKIE="$SESSION_COOKIE" \
  SIMCTL_CHILD_APGIC_E2E_AUTHZ_OWN_ORGANIZATION_ID=00000000-0000-0000-0000-00000000a001 \
  SIMCTL_CHILD_APGIC_E2E_AUTHZ_FOREIGN_ORGANIZATION_ID=00000000-0000-0000-0000-00000000b001 \
  SIMCTL_CHILD_APGIC_E2E_AUTHZ_FOREIGN_PRIVATE_MARKER="AUTH001_FOREIGN_PRIVATE_SENTINEL_7F4A9C" \
  SIMCTL_CHILD_APGIC_E2E_AUTHZ_SURFACE=IOS \
    launch_registered_app "$UDID" com.apgic.ci >/dev/null

  ax_poll_begin 120
  for _ in $(seq 1 60); do
    ax_poll_active || break
    if ax_snapshot "$output" &&
       json_has_ax_label "$output" "authz-e2e:PASS" &&
       json_has_ax_label "$output" "authz-e2e-own-allowed:true" &&
       json_has_ax_label "$output" "authz-e2e-cross-denied:true" &&
       json_has_ax_label "$output" "authz-e2e-forged-denied:true" &&
       json_has_ax_label "$output" "authz-e2e-disclosure-blocked:true" &&
       json_has_ax_label "$output" "authz-e2e-cross-audit:true" &&
       json_has_ax_label "$output" "authz-e2e-forged-audit:true" &&
       ! grep -Fq "AUTH001_FOREIGN_PRIVATE_SENTINEL_7F4A9C" "$output"; then
      echo "iOS installed-app AUTH-001 tenant isolation + audit: PASS"
      return 0
    fi
    sleep 1
  done

  [[ -f "$output" ]] && cat "$output" >&2 || true
  fail "installed iOS app did not prove AUTH-001 tenant isolation"
}


assert_organization_product_lifecycle() {
  local headers
  local org_product_base_url="${APGIC_NATIVE_ORG_PRODUCT_BASE_URL:-}"
  [[ "$org_product_base_url" =~ ^http://127\.0\.0\.1:([1-9][0-9]{0,4})$ ]] && (( BASH_REMATCH[1] <= 65535 )) \
    || fail "canonical isolated Organization/Product API required"
  local org_product_session_cookie
  local output="$EVIDENCE_DIR/ios-org-product-e2e.json"
  headers="$(mktemp)"
  curl -fsS --connect-timeout 10 --max-time 20 \
    -D "$headers" -o "$EVIDENCE_DIR/ios-org-product-bootstrap.json" \
    -H 'content-type: application/json' \
    --data '{"free_text":"ios native organization product isolated proof"}' \
    "$org_product_base_url/v1/help-intents" >/dev/null
  org_product_session_cookie="$(
    python3 - "$headers" <<'PY'
import sys
for raw in open(sys.argv[1], encoding="utf-8", errors="ignore"):
    if raw.lower().startswith("set-cookie:"):
        cookie = raw.split(":", 1)[1].strip().split(";", 1)[0]
        if cookie.startswith("__Host-apgic_session="):
            print(cookie)
            break
PY
  )"
  rm -f "$headers"
  [[ -n "$org_product_session_cookie" ]] || fail "isolated client session cookie was not issued for native Organization/Product proof"

  xcrun simctl terminate "$UDID" com.apgic.ci >/dev/null 2>&1 || true
  SIMCTL_CHILD_APGIC_E2E_CAPABILITY_STATE=GRANTED \
  SIMCTL_CHILD_APGIC_E2E_ORG_PRODUCT_BASE_URL="$org_product_base_url" \
  SIMCTL_CHILD_APGIC_E2E_ORG_PRODUCT_SESSION_COOKIE="$org_product_session_cookie" \
  SIMCTL_CHILD_APGIC_E2E_ORG_PRODUCT_SURFACE=IOS \
    launch_registered_app "$UDID" com.apgic.ci >/dev/null

  ax_poll_begin 120
  for _ in $(seq 1 60); do
    ax_poll_active || break
    if ax_snapshot "$output" &&
       json_has_ax_label "$output" "org-product-e2e:PASS" &&
       json_has_ax_label "$output" "org-product-e2e-created:true" &&
       json_has_ax_label "$output" "org-product-e2e-direction-created:true" &&
       json_has_ax_label "$output" "org-product-e2e-product-published:true" &&
       json_has_ax_label "$output" "org-product-e2e-direction-archived:true" &&
       json_has_ax_label "$output" "org-product-e2e-product-preserved:true" &&
       json_has_ax_label "$output" "org-product-e2e-explicit-roles:true"; then
      echo "iOS installed-app isolated PostgreSQL Organization/Product lifecycle: PASS"
      return 0
    fi
    sleep 1
  done

  [[ -f "$output" ]] && cat "$output" >&2 || true
  fail "installed iOS app did not complete isolated PostgreSQL Organization/Product lifecycle"
}

assert_account_deletion() {
  local output="$EVIDENCE_DIR/ios-deletion-e2e.json"
  local identity_id
  local request_id="ios-deletion-e2e-request"

  identity_id="$(
    python3 - /tmp/apgic-installation-bootstrap-ios.json <<'PY'
import json
import sys
payload = json.load(open(sys.argv[1], encoding="utf-8"))
value = payload.get("client_identity_id", "")
if not value:
    raise SystemExit("bootstrap identity id missing")
print(value)
PY
  )"

  xcrun simctl terminate "$UDID" com.apgic.ci >/dev/null 2>&1 || true
  SIMCTL_CHILD_APGIC_E2E_CAPABILITY_STATE=GRANTED \
  SIMCTL_CHILD_APGIC_E2E_COMPATIBILITY_BASE_URL="$COMPATIBILITY_BASE_URL" \
  SIMCTL_CHILD_APGIC_E2E_CONTRACT_VERSION="$COMPATIBILITY_CONTRACT_VERSION" \
  SIMCTL_CHILD_APGIC_E2E_DELETION_BASE_URL=http://127.0.0.1:43113 \
  SIMCTL_CHILD_APGIC_E2E_DELETION_SESSION_COOKIE="$SESSION_COOKIE" \
  SIMCTL_CHILD_APGIC_E2E_DELETION_IDENTITY_ID="$identity_id" \
  SIMCTL_CHILD_APGIC_E2E_DELETION_REQUEST_ID="$request_id" \
  SIMCTL_CHILD_APGIC_E2E_DELETION_PLATFORM=IOS \
    launch_registered_app "$UDID" com.apgic.ci >/dev/null

  ax_poll_begin 120
  for _ in $(seq 1 60); do
    ax_poll_active || break
    if ax_snapshot "$output" &&
       json_has_ax_label "$output" "deletion-e2e:PASS" &&
       json_has_ax_label "$output" "deletion-e2e-state:PARTIALLY_RETAINED_WITH_REASON" &&
       json_has_ax_label "$output" "deletion-e2e-deactivation:false" &&
       json_has_ax_label "$output" "deletion-e2e-profile-erased:true" &&
       json_has_ax_label "$output" "deletion-e2e-ledger-retained:true" &&
       json_has_ax_label "$output" "deletion-e2e-idempotent:true"; then
      echo "iOS installed-app canonical account deletion + idempotent replay: PASS"
      return 0
    fi
    sleep 1
  done

  [[ -f "$output" ]] && cat "$output" >&2 || true
  fail "installed iOS app did not complete canonical account deletion"
}

assert_compatibility_policy
assert_remote_config_kill_switch
assert_installation_lifecycle
assert_workspace_switch
assert_tenant_isolation
assert_deep_link_runtime
assert_notification_runtime
# Create a fresh canonical hold immediately before exercising checkout.
# A 409 caused by an expired fixture must never be mistaken for a product
# idempotency failure or fixed by relaxing the server's expiry policy.
prepare_offline_checkout
assert_offline_mutation_restart
assert_realtime_lifecycle
assert_accessibility_runtime
assert_help_intent_confirmation
assert_account_deletion
assert_organization_product_lifecycle

echo "IOS CAPABILITY + COMPATIBILITY + INSTALLATION + AUTHZ + DEMAND + DELETION + ORG-PRODUCT + DEEP-LINK + NOTIFICATION + OFFLINE-SYNC + REALTIME + ACCESSIBILITY NATIVE E2E: PASS"
