#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
APK="$ROOT/apps/mobile/android/app/build/outputs/apk/debug/app-debug.apk"
EVIDENCE_DIR="$ROOT/evidence"
SDK_ROOT="${ANDROID_SDK_ROOT:-${ANDROID_HOME:-}}"
AVD_NAME="apgic-native-e2e"
AVD_HOME="${ANDROID_AVD_HOME:-$HOME/.android/avd}"
SYSTEM_IMAGE="${APGIC_ANDROID_E2E_IMAGE:-system-images;android-36;google_apis;x86_64}"
METRO_LOG="/tmp/apgic-metro-android.log"
EMULATOR_LOG="/tmp/apgic-emulator.log"
METRO_PID=""
EMULATOR_PID=""
SERVER_PID=""
ADB=""
SERVER_LOG="/tmp/apgic-mobile-installation-server-android.log"
SESSION_COOKIE=""
DEEP_LINK_URL=""
OFFLINE_HOLD_ID=""
OFFLINE_IDEMPOTENCY_KEY="mobile-offline-e2e-android"
COMPATIBILITY_BASE_URL="http://127.0.0.1:43113"
COMPATIBILITY_CONTRACT_VERSION="0.10.0-r0-remote-config"
REMOTE_CONFIG_E2E_KEY_ID="mobile027-e2e-key"
REMOTE_CONFIG_E2E_PUBLIC_KEY_BASE64="W2SJycf9Dc9QVF58FkiG70BJHsBsfxsSMEF5foEXU14="

fail() {
  echo "ANDROID CAPABILITY NATIVE E2E: FAIL: $*" >&2
  if [[ -f "$METRO_LOG" ]]; then
    tail -n 120 "$METRO_LOG" >&2 || true
  fi
  if [[ -f "$EMULATOR_LOG" ]]; then
    tail -n 120 "$EMULATOR_LOG" >&2 || true
  fi
  if [[ -f "$SERVER_LOG" ]]; then
    tail -n 120 "$SERVER_LOG" >&2 || true
  fi
  exit 1
}

dump_until_labels_visible() {
  local remote="$1"
  local output="$2"
  shift 2
  local attempt
  local label
  local matched

  for attempt in $(seq 1 12); do
    if "$ADB" shell uiautomator dump "$remote" >/dev/null 2>&1 &&
       "$ADB" pull "$remote" "$output" >/dev/null 2>&1; then
      matched=true
      for label in "$@"; do
        if ! grep -Fq "$label" "$output"; then
          matched=false
          break
        fi
      done
      if [[ "$matched" == "true" ]]; then
        return 0
      fi
    fi

    # React Native renders long journeys in a ScrollView. Follow the same
    # vertical gesture a user would use instead of assuming all evidence is
    # present in the first 320x640 viewport.
    "$ADB" shell input swipe 160 540 160 180 250 >/dev/null 2>&1 || true
    sleep 1
  done
  return 1
}

tap_accessibility_label() {
  local label="$1"
  local remote="$2"
  local output="$3"
  local coords=""

  for _ in $(seq 1 20); do
    if "$ADB" shell uiautomator dump "$remote" >/dev/null 2>&1 &&
       "$ADB" pull "$remote" "$output" >/dev/null 2>&1; then
      coords="$(
        python3 - "$output" "$label" <<'PY'
import re
import sys
import xml.etree.ElementTree as ET

path, label = sys.argv[1:]
root = ET.parse(path).getroot()
for node in root.iter("node"):
    if node.attrib.get("content-desc") != label:
        continue
    if node.attrib.get("enabled") != "true":
        continue
    match = re.fullmatch(r"\[(\d+),(\d+)\]\[(\d+),(\d+)\]", node.attrib.get("bounds", ""))
    if not match:
        continue
    x1, y1, x2, y2 = map(int, match.groups())
    print(f"{(x1+x2)//2} {(y1+y2)//2}")
    break
PY
      )"
      if [[ -n "$coords" ]]; then
        # shellcheck disable=SC2086
        "$ADB" shell input tap $coords >/dev/null
        return 0
      fi
    fi
    "$ADB" shell input swipe 160 480 160 140 250 >/dev/null 2>&1 || true
    sleep 1
  done
  return 1
}


# Android UiAutomator exposes only the current ScrollView viewport. A real
# participant can scroll through the screen, so a multi-stage user journey
# must verify each control by its actual visible accessibility state rather
# than requiring distant controls to coexist in one 320x640 XML snapshot.
# Never synthesize missing labels, ignore disabled controls, or accept a
# cropped offscreen node as a tappable target.
seek_demand_accessibility_node() {
  local label="$1"
  local checked="$2"       # "true"/"false" for checkbox, "" for any
  local action="$3"        # "tap" or "observe"
  local remote="$4"
  local output="$5"
  local cycle page position
  [[ "$action" == "tap" || "$action" == "observe" ]] || return 1

  # Check the current viewport BEFORE moving it. Earlier automation ran 18
  # unconditional upward swipes ending directly ON the primary confirmation
  # button, so Android's ScrollView touch responder could still own the
  # pointer when the following tap arrived. Every navigation gesture now
  # runs in the x=300 gutter, outside all x=24..296 interactive controls.
  # After scrolling, require a fresh snapshot after motion settles before
  # tapping any action.
  for cycle in 1 2; do
    for page in $(seq 1 14); do
      position=""
      if "$ADB" shell uiautomator dump "$remote" >/dev/null 2>&1 &&
         "$ADB" pull "$remote" "$output" >/dev/null 2>&1; then
        position="$(python3 "$ROOT/tools/android_ui_accessibility.py" "$output" "$label" "$checked" "$action")"
        if [[ -n "$position" ]]; then
          if [[ "$action" == "tap" ]]; then
            # Require a stable position in two consecutive fresh accessibility
            # snapshots before dispatching the real tap.
            local previous_position="$position" stable=false settle
            for settle in 1 2 3 4 5; do
              sleep 0.5
              "$ADB" shell uiautomator dump "$remote" >/dev/null 2>&1 || return 1
              "$ADB" pull "$remote" "$output" >/dev/null 2>&1 || return 1
              position="$(python3 "$ROOT/tools/android_ui_accessibility.py" "$output" "$label" "$checked" "$action")"
              [[ -n "$position" ]] || break
              if [[ "$position" == "$previous_position" ]]; then
                stable=true
                break
              fi
              previous_position="$position"
            done
            [[ "$stable" == true && -n "$position" ]] || continue
            # UiAutomator has just confirmed an enabled, clickable and
            # stationary native accessibility node. Dispatch a regular Android
            # tap rather than a 180-ms swipe gesture: ScrollView's native
            # responder can classify swipe injection as scrolling and swallow
            # Pressable.onPress even if the start and end coordinates match.
            sleep 0.8
            # Capture the exact interactive viewport and the coordinates we
            # actually inject. A11y clickability does not guarantee hit testing.
            if [[ "$label" == "Подтвердить темы запроса" ]]; then
              echo "Android confirmation tap target (screen px): $position" >&2
              cp "$output" "$EVIDENCE_DIR/android-confirm-before-tap.xml" 2>/dev/null || true
              "$ADB" exec-out screencap -p > "$EVIDENCE_DIR/android-confirm-before-tap.png" 2>/dev/null || true
              "$ADB" shell dumpsys window 2>/dev/null | grep -E 'mCurrentFocus|mFocusedWindow' >&2 || true
            fi
            "$ADB" shell input touchscreen tap $position >/dev/null 2>&1 || return 1
          fi
          return 0
        fi
      fi
      "$ADB" shell input swipe 300 540 300 180 600 >/dev/null 2>&1 || return 1
      sleep 0.6
    done
    for _ in $(seq 1 14); do
      "$ADB" shell input swipe 300 180 300 540 600 >/dev/null 2>&1 || return 1
      sleep 0.6
    done
  done
  # Report bounded, real accessibility evidence on failure. The root cause
  # may be a missing UI semantic, a failed API request, wrong checkbox state
  # or a native scroll regression; don't merely report a generic timeout.
  if [[ -s "$output" ]]; then
    python3 - "$output" "$label" "$checked" <<'PY'
import sys
import xml.etree.ElementTree as ET
path, expected, checked = sys.argv[1:]
try:
    root = ET.parse(path).getroot()
except (OSError, ET.ParseError) as exc:
    print(f"Android semantic lookup failed: {expected!r}, unreadable UI tree: {exc}", file=sys.stderr)
    sys.exit(0)
nodes = list(root.iter("node"))
visible = [(n.attrib.get("content-desc", ""), n.attrib.get("text", ""),
            n.attrib.get("checked", ""), n.attrib.get("bounds", ""))
           for n in nodes]
relevant = [n for n in visible if any(
    term in (n[0] + " " + n[1]).lower()
    for term in ("тема", "диагноз", "запрос", "ошиб", "anxiety", "sleep", "confirm", "demand")
)]
print(f"Android UI semantic mismatch: expected={expected!r}, checked={checked!r}; "
      f"nodes={len(nodes)}, relevant_visible_nodes={relevant[:18]!r}", file=sys.stderr)
PY
  fi
  return 1
}

cleanup() {
  local status=$?
  trap - EXIT
  if [[ -n "$METRO_PID" ]]; then
    kill "$METRO_PID" 2>/dev/null || true
  fi
  if [[ -n "$SERVER_PID" ]]; then
    kill "$SERVER_PID" 2>/dev/null || true
  fi
  if [[ -n "$ADB" ]]; then
    "$ADB" emu kill >/dev/null 2>&1 || true
  fi
  if [[ -n "$EMULATOR_PID" ]]; then
    kill "$EMULATOR_PID" 2>/dev/null || true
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
  curl -fsS -D "$headers" -o /tmp/apgic-installation-bootstrap-android.json \
    -H 'content-type: application/json' \
    --data '{"free_text":"android native installation e2e"}' \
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
  local confirm_output="$EVIDENCE_DIR/android-offline-confirm.json"
  local slots_output="$EVIDENCE_DIR/android-offline-slots.json"
  local hold_output="$EVIDENCE_DIR/android-offline-hold.json"

  intent_id="$(
    python3 - /tmp/apgic-installation-bootstrap-android.json <<'PY'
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
  local output="$EVIDENCE_DIR/android-deeplink-issued.json"
  curl -fsS     -H 'content-type: application/json'     --data '{"kind":"SPECIALIST","target_id":"e2e-specialist"}'     http://127.0.0.1:43113/v1/mobile/deep-links     -o "$output"
  DEEP_LINK_URL="$(
    python3 "$ROOT/tools/mobile_deep_link_evidence.py" issued "$output"
  )" || fail "deep-link issue did not return a fresh canonical signed lifetime"
  [[ -n "$DEEP_LINK_URL" ]] || fail "deep-link issue did not return canonical universal URL"
}

[[ -f "$APK" ]] || fail "debug APK missing: $APK"
[[ -n "$SDK_ROOT" ]] || fail "ANDROID_SDK_ROOT/ANDROID_HOME is not set"

SDKMANAGER="$SDK_ROOT/cmdline-tools/latest/bin/sdkmanager"
AVDMANAGER="$SDK_ROOT/cmdline-tools/latest/bin/avdmanager"
[[ -x "$SDKMANAGER" ]] || SDKMANAGER="$(command -v sdkmanager || true)"
[[ -x "$AVDMANAGER" ]] || AVDMANAGER="$(command -v avdmanager || true)"
[[ -x "$SDKMANAGER" ]] || fail "sdkmanager not found"
[[ -x "$AVDMANAGER" ]] || fail "avdmanager not found"

yes | "$SDKMANAGER" --licenses >/dev/null || true

install_android_sdk_packages() {
  local attempt
  for attempt in 1 2 3; do
    if "$SDKMANAGER" "platform-tools" "emulator" "$SYSTEM_IMAGE"; then
      return 0
    fi
    echo "Android SDK package install attempt $attempt failed; clearing transient cache before retry" >&2
    rm -rf "$HOME/.android/cache" >/dev/null 2>&1 || true
    sleep $((attempt * 2))
  done
  return 1
}

install_android_sdk_packages ||
  fail "Android SDK package installation failed after bounded retries"

ADB="$SDK_ROOT/platform-tools/adb"
[[ -x "$ADB" ]] || ADB="$(command -v adb || true)"
[[ -x "$ADB" ]] || fail "platform-tools installed but adb binary not found"

EMULATOR="$SDK_ROOT/emulator/emulator"
[[ -x "$EMULATOR" ]] || EMULATOR="$(command -v emulator || true)"
[[ -x "$EMULATOR" ]] || fail "emulator package installed but binary not found"

export ANDROID_AVD_HOME="$AVD_HOME"
mkdir -p "$ANDROID_AVD_HOME"
"$AVDMANAGER" delete avd -n "$AVD_NAME" >/dev/null 2>&1 || true
echo "no" | "$AVDMANAGER" create avd --force -n "$AVD_NAME" -k "$SYSTEM_IMAGE"
"$EMULATOR" -list-avds | grep -Fxq "$AVD_NAME" ||
  fail "AVD $AVD_NAME was created outside emulator search path $ANDROID_AVD_HOME"

# GitHub hosted runners can have less than 7 GiB free after installing
# the pinned NDK and building the APK. Android 36's default AVD userdata
# partition may exceed that free space, causing the emulator to exit before
# adb ever sees it. Size the real userdata partition explicitly instead of
# masking a deterministic disk failure with longer adb timeouts.
ANDROID_E2E_USERDATA_MB=2048
# The emulator can honor the AVD's persisted disk.dataPartition.size over
# -partition-size. Android 36's generated profile requests ~7 GiB and fails
# before adb starts on hosted runners with less free space. Pin both sources
# to the same bounded size; do not skip the native device proof.
AVD_CONFIG="$ANDROID_AVD_HOME/$AVD_NAME.avd/config.ini"
[[ -f "$AVD_CONFIG" ]] || fail "AVD configuration missing: $AVD_CONFIG"
sed -i '/^disk\.dataPartition\.size=/d' "$AVD_CONFIG"
printf 'disk.dataPartition.size=%sM\n' "$ANDROID_E2E_USERDATA_MB" >> "$AVD_CONFIG"
available_avd_mb="$(df -Pm "$ANDROID_AVD_HOME" | awk 'END {print $4}')"
[[ "$available_avd_mb" =~ ^[0-9]+$ ]] ||
  fail "cannot determine free disk space for Android emulator"
if (( available_avd_mb < ANDROID_E2E_USERDATA_MB + 1024 )); then
  fail "insufficient disk for Android emulator: available=${available_avd_mb}MiB, userdata=${ANDROID_E2E_USERDATA_MB}MiB, required reserve=1024MiB"
fi

if [[ -e /dev/kvm ]]; then
  sudo chmod 666 /dev/kvm
fi

"$EMULATOR"   -avd "$AVD_NAME"   -partition-size "$ANDROID_E2E_USERDATA_MB"   -no-window   -no-audio   -no-snapshot   -no-boot-anim   -gpu swiftshader_indirect   >"$EMULATOR_LOG" 2>&1 &
EMULATOR_PID=$!

if ! timeout 120 "$ADB" wait-for-device; then
  fail "emulator did not become visible to adb within 120 seconds"
fi

for _ in $(seq 1 120); do
  if ! kill -0 "$EMULATOR_PID" 2>/dev/null; then
    fail "emulator process exited before boot completed"
  fi
  if [[ "$("$ADB" shell getprop sys.boot_completed 2>/dev/null | tr -d '\r')" == "1" ]]; then
    break
  fi
  sleep 2
done
[[ "$("$ADB" shell getprop sys.boot_completed 2>/dev/null | tr -d '\r')" == "1" ]] ||
  fail "emulator did not finish booting within 240 seconds"

"$ADB" shell settings put global window_animation_scale 0
"$ADB" shell settings put global transition_animation_scale 0
"$ADB" shell settings put global animator_duration_scale 0

(
  cd "$ROOT/apps/mobile"
  npx react-native start --port 8081 >"$METRO_LOG" 2>&1
) &
METRO_PID=$!

for _ in $(seq 1 60); do
  if curl -fsS http://127.0.0.1:8081/status 2>/dev/null | grep -q "packager-status:running"; then
    break
  fi
  sleep 1
done
curl -fsS http://127.0.0.1:8081/status | grep -q "packager-status:running" ||
  fail "Metro did not become ready"
curl -fsS --max-time 120 "http://127.0.0.1:8081/index.bundle?platform=android&dev=true&minify=false" \
  -o /tmp/apgic-android-e2e.bundle ||
  fail "Metro Android bundle did not become ready"

start_installation_server
bootstrap_installation_session
# Reserve the checkout hold only when the offline mutation test starts:
# the preceding native capability checks can exceed the hold TTL.

"$ADB" reverse tcp:8081 tcp:8081
"$ADB" reverse tcp:43113 tcp:43113
"$ADB" install -r "$APK" >/dev/null
mkdir -p "$EVIDENCE_DIR"

assert_state() {
  local state="$1"
  local reason="$2"
  local remote="/sdcard/apgic-capability-${state}.xml"
  local local_file="$EVIDENCE_DIR/android-capability-e2e-${state}.xml"

  "$ADB" shell am force-stop com.apgic.ci
  "$ADB" shell am start -W     -n com.apgic.ci/.MainActivity     --es APGIC_E2E_CAPABILITY_STATE "$state"     --es APGIC_E2E_COMPATIBILITY_BASE_URL "$COMPATIBILITY_BASE_URL"     --es APGIC_E2E_CONTRACT_VERSION "$COMPATIBILITY_CONTRACT_VERSION"     >/dev/null

  for _ in $(seq 1 30); do
    if "$ADB" shell uiautomator dump "$remote" >/dev/null 2>&1 &&
       "$ADB" pull "$remote" "$local_file" >/dev/null 2>&1 &&
       grep -q "capability-state:${state}" "$local_file" &&
       grep -q "capability-fallback:${reason}" "$local_file"; then
      echo "Android native E2E state $state: PASS"
      return 0
    fi
    sleep 1
  done

  [[ -f "$local_file" ]] && cat "$local_file" >&2 || true
  fail "state $state did not expose expected fallback $reason"
}

assert_state "DENIED" "PERMISSION_DENIED"
assert_state "RESTRICTED" "OS_RESTRICTED"
assert_state "UNAVAILABLE" "CAPABILITY_UNAVAILABLE"

assert_compatibility_policy() {
  local supported_output="$EVIDENCE_DIR/android-compatibility-supported.xml"
  local update_output="$EVIDENCE_DIR/android-compatibility-update-required.xml"
  local supported_installation_id
  supported_installation_id="$(python3 -c 'import uuid; print(uuid.uuid4())')"

  "$ADB" shell am force-stop com.apgic.ci
  "$ADB" shell am start -W \
    -n com.apgic.ci/.MainActivity \
    --es APGIC_E2E_CAPABILITY_STATE GRANTED \
    --es APGIC_E2E_COMPATIBILITY_BASE_URL http://127.0.0.1:43113 \
    --es APGIC_E2E_CONTRACT_VERSION 0.8.0-r2-offline-sync \
    --es APGIC_E2E_INSTALLATION_BASE_URL http://127.0.0.1:43113 \
    --es APGIC_E2E_SESSION_COOKIE "$SESSION_COOKIE" \
    --es APGIC_E2E_INSTALLATION_ID "$supported_installation_id" \
    --es APGIC_E2E_INSTALLATION_PLATFORM ANDROID \
    >/dev/null

  for _ in $(seq 1 60); do
    if dump_until_labels_visible /sdcard/apgic-compatibility-supported.xml "$supported_output"          'installation-e2e:PASS'          'installation-e2e-state:REVOKED'          'installation-e2e-generation:2' &&
       ! grep -q 'compatibility-status:UPDATE_REQUIRED' "$supported_output"; then
      echo "Android supported previous contract remained operational: PASS"
      break
    fi
    sleep 1
  done
  grep -q 'installation-e2e:PASS' "$supported_output" ||
    fail "supported previous Android contract did not remain usable under the updated backend contract"

  "$ADB" shell am force-stop com.apgic.ci
  "$ADB" shell am start -W \
    -n com.apgic.ci/.MainActivity \
    --es APGIC_E2E_CAPABILITY_STATE GRANTED \
    --es APGIC_E2E_COMPATIBILITY_BASE_URL http://127.0.0.1:43113 \
    --es APGIC_E2E_CONTRACT_VERSION 0.7.0-unsupported \
    >/dev/null

  for _ in $(seq 1 60); do
    if dump_until_labels_visible /sdcard/apgic-compatibility-update.xml "$update_output"          'compatibility-e2e:PASS'          'compatibility-status:UPDATE_REQUIRED'          'compatibility-reason:CLIENT_CONTRACT_UNSUPPORTED'          'compatibility-update-reason:INCOMPATIBLE_CRITICAL'          'compatibility-update-action'; then
      echo "Android installed-app compatibility + governed update path: PASS"
      return 0
    fi
    sleep 1
  done

  [[ -f "$update_output" ]] && cat "$update_output" >&2 || true
  fail "incompatible Android client did not expose governed update-required UX"
}

assert_remote_config_kill_switch() {
  local network_output="$EVIDENCE_DIR/android-remote-config-network.xml"
  local cached_output="$EVIDENCE_DIR/android-remote-config-last-known-safe.xml"
  local network_proved=false
  local network_requests_before
  local consultation_id="mobile027-android-kill-switch"
  local events="MICROPHONE_PERMISSION_GRANTED,NETWORK_TRANSPORT_CHANGED:CELLULAR,APP_FOREGROUND"
  network_requests_before="$(grep -c 'APGIC native signed remote config HTTP status=200' "$SERVER_LOG" || true)"
  rm -f "$network_output" "$cached_output"

  "$ADB" shell am force-stop com.apgic.ci
  "$ADB" shell am start -W     -n com.apgic.ci/.MainActivity     --es APGIC_E2E_CAPABILITY_STATE GRANTED     --es APGIC_E2E_COMPATIBILITY_BASE_URL "$COMPATIBILITY_BASE_URL"     --es APGIC_E2E_CONTRACT_VERSION "$COMPATIBILITY_CONTRACT_VERSION"     --es APGIC_E2E_REMOTE_CONFIG_BASE_URL http://127.0.0.1:43113     --es APGIC_E2E_REMOTE_CONFIG_KEY_ID "$REMOTE_CONFIG_E2E_KEY_ID"     --es APGIC_E2E_REMOTE_CONFIG_PUBLIC_KEY_BASE64 "$REMOTE_CONFIG_E2E_PUBLIC_KEY_BASE64"     --es APGIC_E2E_REALTIME_EVENTS "$events"     --es APGIC_E2E_REALTIME_CONSULTATION_ID "$consultation_id"     >/dev/null

  for _ in $(seq 1 60); do
    if "$ADB" shell uiautomator dump /sdcard/apgic-remote-config-network.xml >/dev/null 2>&1 &&
       "$ADB" pull /sdcard/apgic-remote-config-network.xml "$network_output" >/dev/null 2>&1 &&
       python3 "$ROOT/tools/mobile_remote_config_evidence.py" android NETWORK "$network_output" &&
       [[ "$(grep -c 'APGIC native signed remote config HTTP status=200' "$SERVER_LOG" || true)" -gt "$network_requests_before" ]]; then
      network_proved=true
      break
    fi
    sleep 1
  done

  if [[ "$network_proved" != true ]]; then
    echo "Signed remote config HTTP requests before=$network_requests_before after=$(grep -c 'APGIC native signed remote config HTTP status=200' "$SERVER_LOG" || true)" >&2
    [[ -f "$network_output" ]] && cat "$network_output" >&2 || true
    fail "Android did not prove the complete signed remote config and realtime kill switch from canonical backend"
  fi

  "$ADB" shell am force-stop com.apgic.ci
  "$ADB" shell am start -W     -n com.apgic.ci/.MainActivity     --es APGIC_E2E_CAPABILITY_STATE GRANTED     --es APGIC_E2E_COMPATIBILITY_BASE_URL "$COMPATIBILITY_BASE_URL"     --es APGIC_E2E_CONTRACT_VERSION "$COMPATIBILITY_CONTRACT_VERSION"     --es APGIC_E2E_REMOTE_CONFIG_BASE_URL http://127.0.0.1:43199     --es APGIC_E2E_REMOTE_CONFIG_KEY_ID "$REMOTE_CONFIG_E2E_KEY_ID"     --es APGIC_E2E_REMOTE_CONFIG_PUBLIC_KEY_BASE64 "$REMOTE_CONFIG_E2E_PUBLIC_KEY_BASE64"     --es APGIC_E2E_REALTIME_EVENTS "$events"     --es APGIC_E2E_REALTIME_CONSULTATION_ID "$consultation_id"     >/dev/null

  for _ in $(seq 1 60); do
    if "$ADB" shell uiautomator dump /sdcard/apgic-remote-config-cache.xml >/dev/null 2>&1 &&
       "$ADB" pull /sdcard/apgic-remote-config-cache.xml "$cached_output" >/dev/null 2>&1 &&
       python3 "$ROOT/tools/mobile_remote_config_evidence.py" android LAST_KNOWN_SAFE "$cached_output"; then
      echo "Android signed remote config kill-switch + restart last-known-safe: PASS"
      return 0
    fi
    sleep 1
  done

  [[ -f "$cached_output" ]] && cat "$cached_output" >&2 || true
  fail "Android did not preserve last-known-safe remote config across restart"
}

assert_installation_lifecycle() {
  local installation_id
  local output="$EVIDENCE_DIR/android-installation-e2e.xml"
  installation_id="$(python3 -c 'import uuid; print(uuid.uuid4())')"

  "$ADB" shell am force-stop com.apgic.ci
  "$ADB" shell am start -W \
    -n com.apgic.ci/.MainActivity \
    --es APGIC_E2E_CAPABILITY_STATE GRANTED \
    --es APGIC_E2E_COMPATIBILITY_BASE_URL "$COMPATIBILITY_BASE_URL" \
    --es APGIC_E2E_CONTRACT_VERSION "$COMPATIBILITY_CONTRACT_VERSION" \
    --es APGIC_E2E_INSTALLATION_BASE_URL http://127.0.0.1:43113 \
    --es APGIC_E2E_SESSION_COOKIE "$SESSION_COOKIE" \
    --es APGIC_E2E_INSTALLATION_ID "$installation_id" \
    --es APGIC_E2E_INSTALLATION_PLATFORM ANDROID \
    >/dev/null

  if dump_until_labels_visible /sdcard/apgic-installation-e2e.xml "$output" \
       'installation-e2e:PASS' \
       'installation-e2e-state:REVOKED' \
       'installation-e2e-generation:2'; then
    curl -fsS -H "Cookie: $SESSION_COOKIE" http://127.0.0.1:43113/v1/mobile/installations \
      -o "$EVIDENCE_DIR/android-installation-server-state.json"
    python3 - "$EVIDENCE_DIR/android-installation-server-state.json" "$installation_id" <<'PY'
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
    echo "Android installed-app installation lifecycle: PASS"
    return 0
  fi

  [[ -f "$output" ]] && cat "$output" >&2 || true
  fail "installed app did not complete register/rotate/revoke lifecycle"
}


assert_deep_link_runtime() {
  local output="$EVIDENCE_DIR/android-deeplink-e2e.xml"
  local expected_target="/specialists/e2e-specialist"

  # The signed link expires after 15 minutes; issue at its actual journey.
  issue_deep_link

  "$ADB" shell am force-stop com.apgic.ci
  "$ADB" shell am start -W     -a android.intent.action.VIEW     -c android.intent.category.BROWSABLE     -d "$DEEP_LINK_URL"     -p com.apgic.ci     --es APGIC_E2E_COMPATIBILITY_BASE_URL "$COMPATIBILITY_BASE_URL"     --es APGIC_E2E_CONTRACT_VERSION "$COMPATIBILITY_CONTRACT_VERSION"     --es APGIC_E2E_DEEP_LINK_BASE_URL http://127.0.0.1:43113     >/dev/null

  for _ in $(seq 1 60); do
    if "$ADB" shell uiautomator dump /sdcard/apgic-deeplink-e2e.xml >/dev/null 2>&1 &&
       "$ADB" pull /sdcard/apgic-deeplink-e2e.xml "$output" >/dev/null 2>&1 &&
       grep -q 'deep-link-state:OPEN' "$output" &&
       grep -q "deep-link-target:${expected_target}" "$output" &&
       python3 "$ROOT/tools/mobile_deep_link_evidence.py" android "$expected_target" "$output"; then
      echo "Android installed-app canonical deep-link VIEW intent: PASS"
      return 0
    fi
    sleep 1
  done

  [[ -f "$output" ]] && cat "$output" >&2 || true
  fail "installed Android app did not resolve canonical deep-link VIEW intent"
}

assert_notification_runtime() {
  local output="$EVIDENCE_DIR/android-notification-e2e.xml"
  local delivery_id="00000000-0000-0000-0000-00000000e701"
  local intent_id="00000000-0000-0000-0000-00000000e702"

  "$ADB" shell am force-stop com.apgic.ci
  "$ADB" shell am start -W \
    -n com.apgic.ci/.MainActivity \
    --es APGIC_E2E_CAPABILITY_STATE GRANTED \
    --es APGIC_E2E_COMPATIBILITY_BASE_URL "$COMPATIBILITY_BASE_URL" \
    --es APGIC_E2E_CONTRACT_VERSION "$COMPATIBILITY_CONTRACT_VERSION" \
    --es APGIC_E2E_NOTIFICATION_BASE_URL http://127.0.0.1:43113 \
    --es APGIC_E2E_NOTIFICATION_SESSION_COOKIE "$SESSION_COOKIE" \
    --es APGIC_E2E_NOTIFICATION_DELIVERY_ID "$delivery_id" \
    --es APGIC_E2E_NOTIFICATION_INTENT_ID "$intent_id" \
    >/dev/null

  for _ in $(seq 1 60); do
    if "$ADB" shell uiautomator dump /sdcard/apgic-notification-e2e.xml >/dev/null 2>&1 &&
       "$ADB" pull /sdcard/apgic-notification-e2e.xml "$output" >/dev/null 2>&1 &&
       grep -q 'notification-e2e:PASS' "$output" &&
       grep -q "notification-e2e-intent:$intent_id" "$output" &&
       grep -q 'notification-e2e-preview:GENERIC' "$output"; then
      echo "Android installed-app canonical notification transport: PASS"
      return 0
    fi
    sleep 1
  done

  [[ -f "$output" ]] && cat "$output" >&2 || true
  fail "installed Android app did not resolve canonical notification transport"
}

assert_offline_mutation_restart() {
  local pending_output="$EVIDENCE_DIR/android-offline-mutation-pending.xml"
  local confirmed_output="$EVIDENCE_DIR/android-offline-mutation-confirmed.xml"
  local replay_output="$EVIDENCE_DIR/android-offline-mutation-server-replay.json"
  local side_effect

  "$ADB" shell am force-stop com.apgic.ci
  "$ADB" shell am start -W \
    -n com.apgic.ci/.MainActivity \
    --es APGIC_E2E_CAPABILITY_STATE GRANTED \
    --es APGIC_E2E_COMPATIBILITY_BASE_URL "$COMPATIBILITY_BASE_URL" \
    --es APGIC_E2E_CONTRACT_VERSION "$COMPATIBILITY_CONTRACT_VERSION" \
    --es APGIC_E2E_OFFLINE_MUTATION_BASE_URL http://127.0.0.1:43113 \
    --es APGIC_E2E_OFFLINE_MUTATION_SESSION_COOKIE "$SESSION_COOKIE" \
    --es APGIC_E2E_OFFLINE_MUTATION_HOLD_ID "$OFFLINE_HOLD_ID" \
    --es APGIC_E2E_OFFLINE_MUTATION_IDEMPOTENCY_KEY "$OFFLINE_IDEMPOTENCY_KEY" \
    --es APGIC_E2E_OFFLINE_MUTATION_METHOD_CODE BANK_CARD \
    >/dev/null

  for _ in $(seq 1 60); do
    if "$ADB" shell uiautomator dump /sdcard/apgic-offline-pending.xml >/dev/null 2>&1 &&
       "$ADB" pull /sdcard/apgic-offline-pending.xml "$pending_output" >/dev/null 2>&1 &&
       grep -q 'offline-mutation-e2e:LOCAL_PENDING' "$pending_output" &&
       grep -q 'offline-mutation-attempts:1' "$pending_output"; then
      break
    fi
    sleep 1
  done
  grep -q 'offline-mutation-e2e:LOCAL_PENDING' "$pending_output" ||
    fail "offline checkout did not remain LOCAL_PENDING after committed response was lost"

  "$ADB" shell am force-stop com.apgic.ci
  "$ADB" shell am start -W \
    -n com.apgic.ci/.MainActivity \
    --es APGIC_E2E_CAPABILITY_STATE GRANTED \
    --es APGIC_E2E_COMPATIBILITY_BASE_URL "$COMPATIBILITY_BASE_URL" \
    --es APGIC_E2E_CONTRACT_VERSION "$COMPATIBILITY_CONTRACT_VERSION" \
    --es APGIC_E2E_OFFLINE_MUTATION_BASE_URL http://127.0.0.1:43113 \
    --es APGIC_E2E_OFFLINE_MUTATION_SESSION_COOKIE "$SESSION_COOKIE" \
    >/dev/null

  for _ in $(seq 1 60); do
    if "$ADB" shell uiautomator dump /sdcard/apgic-offline-confirmed.xml >/dev/null 2>&1 &&
       "$ADB" pull /sdcard/apgic-offline-confirmed.xml "$confirmed_output" >/dev/null 2>&1 &&
       grep -q 'offline-mutation-e2e:SERVER_CONFIRMED' "$confirmed_output" &&
       grep -q 'offline-mutation-attempts:2' "$confirmed_output" &&
       grep -q 'offline-mutation-side-effect:checkout/' "$confirmed_output"; then
      break
    fi
    sleep 1
  done
  grep -q 'offline-mutation-e2e:SERVER_CONFIRMED' "$confirmed_output" ||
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
  grep -q "offline-mutation-side-effect:${side_effect}" "$confirmed_output" ||
    fail "installed app and server replay disagree on canonical checkout side effect"

  echo "Android installed-app offline checkout restart/retry: PASS"
}

assert_workspace_switch() {
  local output="$EVIDENCE_DIR/android-workspace-e2e.xml"

  "$ADB" shell am force-stop com.apgic.ci
  "$ADB" shell am start -W \
    -n com.apgic.ci/.MainActivity \
    --es APGIC_E2E_CAPABILITY_STATE GRANTED \
    --es APGIC_E2E_COMPATIBILITY_BASE_URL "$COMPATIBILITY_BASE_URL" \
    --es APGIC_E2E_CONTRACT_VERSION "$COMPATIBILITY_CONTRACT_VERSION" \
    --es APGIC_E2E_WORKSPACE_BASE_URL http://127.0.0.1:43113 \
    --es APGIC_E2E_WORKSPACE_SESSION_COOKIE "$SESSION_COOKIE" \
    >/dev/null

  if dump_until_labels_visible /sdcard/apgic-workspace-e2e.xml "$output" \
       'workspace-e2e:PASS' \
       'workspace-e2e-kinds:CLIENT|SPECIALIST|ORGANIZATION' \
       'workspace-e2e-foreign-denied:true'; then
    echo "Android installed-app one-Identity multi-role workspace switching: PASS"
    return 0
  fi

  [[ -f "$output" ]] && cat "$output" >&2 || true
  fail "installed Android app did not prove CLIENT/SPECIALIST/ORGANIZATION workspace switching"
}

assert_realtime_lifecycle() {
  local output="$EVIDENCE_DIR/android-realtime-e2e.xml"
  local rejoin_output="$EVIDENCE_DIR/android-realtime-rejoin.xml"
  local consultation_id="mobile009-android-rejoin"
  local events="MICROPHONE_PERMISSION_REVOKED,NETWORK_OFFLINE,NETWORK_ONLINE,MICROPHONE_PERMISSION_GRANTED,NETWORK_TRANSPORT_CHANGED:CELLULAR,SCREEN_LOCKED,SCREEN_UNLOCKED,JOIN_AUTH_EXPIRED,APP_BACKGROUND,APP_FOREGROUND,INTERRUPTION_BEGAN,NETWORK_ONLINE,INTERRUPTION_ENDED,AUDIO_ROUTE_CHANGED:BLUETOOTH"

  "$ADB" shell pm grant com.apgic.ci android.permission.RECORD_AUDIO >/dev/null ||
    fail "failed to grant Android microphone permission for realtime E2E"

  launch_realtime() {
    "$ADB" shell am force-stop com.apgic.ci
    "$ADB" shell am start -W       -n com.apgic.ci/.MainActivity       --es APGIC_E2E_CAPABILITY_STATE GRANTED       --es APGIC_E2E_COMPATIBILITY_BASE_URL "$COMPATIBILITY_BASE_URL"       --es APGIC_E2E_CONTRACT_VERSION "$COMPATIBILITY_CONTRACT_VERSION"       --es APGIC_E2E_REALTIME_EVENTS "$events"       --es APGIC_E2E_REALTIME_CONSULTATION_ID "$consultation_id"       >/dev/null
  }

  realtime_ready() {
    local target="$1"
    local viewport="${target}.viewport.xml"
    local attempt
    local phase

    : >"$target"
    for attempt in $(seq 1 60); do
      if "$ADB" shell uiautomator dump /sdcard/apgic-realtime-e2e.xml >/dev/null 2>&1 &&
         "$ADB" pull /sdcard/apgic-realtime-e2e.xml "$viewport" >/dev/null 2>&1; then
        cat "$viewport" >>"$target"
        if grep -q 'realtime-e2e:PASS' "$target" &&
           grep -q 'realtime-phase:CONNECTED' "$target" &&
           grep -q 'realtime-business-transition:NONE' "$target" &&
           grep -Eq 'realtime-audio-route:(SPEAKER|EARPIECE|BLUETOOTH|WIRED|UNKNOWN)' "$target" &&
           grep -Eq 'realtime-audio-route-observed:[^"]*BLUETOOTH' "$target" &&
           grep -q 'realtime-app-state:FOREGROUND' "$target" &&
           grep -q 'realtime-network-state:ONLINE' "$target" &&
           grep -Eq 'realtime-network-transport:(WIFI|CELLULAR|ETHERNET|OTHER|UNKNOWN)' "$target" &&
           grep -Eq 'realtime-network-transport-observed:[^"]*CELLULAR' "$target" &&
           grep -q 'realtime-screen-state:UNLOCKED' "$target" &&
           grep -q 'realtime-join-auth-state:VALID' "$target" &&
           grep -q "realtime-consultation-id:${consultation_id}" "$target" &&
           grep -q 'realtime-action-connect:true' "$target" &&
           grep -q 'realtime-action-reconnect:true' "$target" &&
           grep -q 'realtime-action-pause:true' "$target" &&
           grep -q 'realtime-action-route:true' "$target" &&
           grep -Eq 'realtime-provider-actions:[^"]*REFRESH_JOIN_AUTH' "$target"; then
          rm -f "$viewport"
          return 0
        fi
      fi

      # Sweep the ScrollView down and back up so evidence that spans more than
      # one emulator viewport is collected without assuming a fixed screen size.
      phase=$(( (attempt - 1) % 16 ))
      if (( phase < 8 )); then
        "$ADB" shell input swipe 160 540 160 180 250 >/dev/null 2>&1 || true
      else
        "$ADB" shell input swipe 160 180 160 540 250 >/dev/null 2>&1 || true
      fi
      sleep 1
    done
    rm -f "$viewport"
    return 1
  }

  launch_realtime
  if ! realtime_ready "$output"; then
    [[ -f "$output" ]] && tail -n 40 "$output" >&2 || true
    fail "installed Android app did not complete native realtime lifecycle proof"
  fi

  launch_realtime
  if realtime_ready "$rejoin_output"; then
    echo "Android installed-app native realtime lifecycle + restart/rejoin: PASS"
    return 0
  fi

  [[ -f "$rejoin_output" ]] && tail -n 40 "$rejoin_output" >&2 || true
  fail "installed Android app did not rejoin the same canonical consultation after process restart"
}

assert_accessibility_and_device_matrix() {
  local output="$EVIDENCE_DIR/android-accessibility-e2e.xml"
  local matrix="$EVIDENCE_DIR/android-device-matrix.json"
  local density
  local target_px

  density="$("$ADB" shell wm density | sed -n 's/.*Physical density: //p' | tr -d '\r' | tail -n1)"
  if [[ -z "$density" ]]; then
    density="$("$ADB" shell wm density | grep -Eo '[0-9]+' | head -n1)"
  fi
  [[ -n "$density" ]] || fail "could not determine Android display density"
  target_px="$(python3 - "$density" <<'PY'
import math
import sys
print(math.ceil(44 * int(sys.argv[1]) / 160))
PY
)"

  ensure_demand_backend_bridge || fail "Android accessibility local compatibility transport unavailable before launch"
  "$ADB" shell settings put system font_scale 1.30
  "$ADB" shell am force-stop com.apgic.ci
  "$ADB" shell am start -W \
    -n com.apgic.ci/.MainActivity \
    --es APGIC_E2E_CAPABILITY_STATE GRANTED \
    --es APGIC_E2E_COMPATIBILITY_BASE_URL "$COMPATIBILITY_BASE_URL" \
    --es APGIC_E2E_CONTRACT_VERSION "$COMPATIBILITY_CONTRACT_VERSION" \
    --ez APGIC_E2E_ACCESSIBILITY true \
    >/dev/null
  ensure_demand_backend_bridge || fail "Android accessibility local compatibility transport unavailable after launch"

  for attempt in $(seq 1 60); do
    if "$ADB" shell uiautomator dump /sdcard/apgic-accessibility.xml >/dev/null 2>&1 &&
       "$ADB" pull /sdcard/apgic-accessibility.xml "$output" >/dev/null 2>&1; then
      if grep -Eq 'compatibility-e2e:FAIL|compatibility-status:UPDATE_REQUIRED' "$output"; then
        fail "Android accessibility blocked by actual compatibility gate; inspect $output"
      fi
      if grep -q 'a11y-action-primary' "$output" &&
         grep -q 'a11y-action-secondary' "$output" &&
         grep -q 'a11y-font-scale:' "$output" &&
         grep -q 'a11y-reduced-motion:' "$output"; then
        break
      fi
    fi
    # UiAutomator exposes only the current ScrollView viewport. Move through
    # the real rendered screen instead of retrying an unchanged top viewport.
    if (( attempt % 3 == 0 )); then
      "$ADB" shell input swipe 300 530 300 180 280 >/dev/null 2>&1 || true
    fi
    sleep 1
  done

  python3 - "$output" "$target_px" <<'PY'
import re
import sys
import xml.etree.ElementTree as ET

path = sys.argv[1]
target_px = int(sys.argv[2])
root = ET.parse(path).getroot()
nodes = list(root.iter("node"))

def find(label):
    for node in nodes:
        if node.attrib.get("content-desc") == label:
            return node
    raise SystemExit(f"missing accessibility node {label}")

primary = find("a11y-action-primary")
secondary = find("a11y-action-secondary")
for label, node in (("primary", primary), ("secondary", secondary)):
    if node.attrib.get("clickable") != "true":
        raise SystemExit(f"{label} action is not clickable")
    if node.attrib.get("enabled") != "true":
        raise SystemExit(f"{label} action is not enabled")
    bounds = node.attrib.get("bounds", "")
    match = re.fullmatch(r"\[(\d+),(\d+)\]\[(\d+),(\d+)\]", bounds)
    if not match:
        raise SystemExit(f"{label} action bounds missing: {bounds!r}")
    x1, y1, x2, y2 = map(int, match.groups())
    if x2 - x1 < target_px or y2 - y1 < target_px:
        raise SystemExit(
            f"{label} action below 44dp touch target: {(x2-x1)}x{(y2-y1)} px < {target_px}px"
        )

labels = [node.attrib.get("content-desc") for node in nodes]
if labels.index("a11y-action-primary") >= labels.index("a11y-action-secondary"):
    raise SystemExit("critical action accessibility order is not deterministic")
PY

  python3 - "$ADB" "$EVIDENCE_DIR" "$matrix" "$COMPATIBILITY_BASE_URL" "$COMPATIBILITY_CONTRACT_VERSION" <<'PY'
import json
import pathlib
import re
import subprocess
import sys
import time
import urllib.request
import xml.etree.ElementTree as ET

adb, evidence_dir, output, compatibility_base, contract_version = sys.argv[1:]

def ensure_bridge():
    with urllib.request.urlopen(compatibility_base + "/healthz", timeout=5) as response:
        if response.status != 200:
            raise SystemExit("Android accessibility local compatibility backend is unavailable")
    pattern = r"tcp:43113\s+tcp:43113(?:\s|$)"
    routes = subprocess.check_output([adb, "reverse", "--list"], text=True)
    if not re.search(pattern, routes):
        subprocess.run([adb, "reverse", "tcp:43113", "tcp:43113"], check=True, stdout=subprocess.DEVNULL)
        routes = subprocess.check_output([adb, "reverse", "--list"], text=True)
    if not re.search(pattern, routes):
        raise SystemExit("Android accessibility local compatibility reverse bridge unavailable")

profiles = [
    ("PHONE_COMPACT", "720x1280", "320"),
    ("PHONE_LARGE", "1080x2400", "420"),
    ("TABLET", "1600x2560", "320"),
]
result = []
for name, size, density in profiles:
    ensure_bridge()
    subprocess.run([adb, "shell", "wm", "size", size], check=True, stdout=subprocess.DEVNULL)
    subprocess.run([adb, "shell", "wm", "density", density], check=True, stdout=subprocess.DEVNULL)
    subprocess.run([adb, "shell", "am", "force-stop", "com.apgic.ci"], check=True, stdout=subprocess.DEVNULL)
    subprocess.run(
        [adb, "shell", "am", "start", "-W", "-n", "com.apgic.ci/.MainActivity",
         "--es", "APGIC_E2E_CAPABILITY_STATE", "GRANTED",
         "--es", "APGIC_E2E_COMPATIBILITY_BASE_URL", compatibility_base,
         "--es", "APGIC_E2E_CONTRACT_VERSION", contract_version,
         "--ez", "APGIC_E2E_ACCESSIBILITY", "true"],
        check=True,
        stdout=subprocess.DEVNULL,
    )
    ensure_bridge()
    remote = f"/sdcard/apgic-a11y-{name.lower()}.xml"
    local = pathlib.Path(evidence_dir) / f"android-a11y-{name.lower()}.xml"
    ready = False
    for attempt in range(45):
        if subprocess.run([adb, "shell", "uiautomator", "dump", remote], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL).returncode == 0:
            if subprocess.run([adb, "pull", remote, str(local)], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL).returncode == 0:
                root = ET.parse(local).getroot()
                labels = [n.attrib.get("content-desc") for n in root.iter("node")]
                if "compatibility-e2e:FAIL" in labels or "compatibility-status:UPDATE_REQUIRED" in labels:
                    raise SystemExit(f"{name}: actual compatibility gate blocked accessibility; inspect {local}")
                if "a11y-action-primary" in labels and "a11y-action-secondary" in labels:
                    ready = True
                    break
        if attempt % 3 == 2:
            subprocess.run([adb, "shell", "input", "swipe", "300", "530", "300", "180", "280"],
                           stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        time.sleep(1)
    if not ready:
        raise SystemExit(f"{name}: accessibility controls not operable at representative size")
    result.append({"device_class": name, "size_px": size, "density_dpi": int(density), "status": "PASS"})

pathlib.Path(output).write_text(json.dumps({"version": 1, "profiles": result}, indent=2) + "\n", encoding="utf-8")
PY

  "$ADB" shell wm size reset >/dev/null
  "$ADB" shell wm density reset >/dev/null
  "$ADB" shell settings put system font_scale 1.0
  echo "Android accessibility semantics + text scaling + device matrix: PASS"
}

# An IME window can cover a visually accessible React Native button. Dismiss
# it before tapping; preserve fail-closed verification of server confirmation.
# React Native debug builds can show a developer warning banner above the
# application. UiAutomator still reports the underlying button as clickable
# although the banner consumes its touch (proven by archived screenshot).
# Dismiss the actual native banner close control, then verify it is absent.
# This does not suppress warnings or change confirmation/server assertions.
dismiss_android_debug_warning_overlay() {
  local remote="$1" output="$2" close_position attempt
  # React Native LogBox notifications are not part of the customer flow and
  # can intercept a genuine native press. Locate the warning's native close
  # affordance, never touch an arbitrary guessed coordinate outside its bounds.
  for attempt in 1 2 3 4; do
    local dump_ok=false retry
    for retry in 1 2 3 4; do
      if "$ADB" shell uiautomator dump "$remote" >/dev/null 2>&1 &&
         "$ADB" pull "$remote" "$output" >/dev/null 2>&1; then
        dump_ok=true
        break
      fi
      sleep 1
    done
    if [[ "$dump_ok" != true ]]; then
      echo "Android UIAutomator hierarchy unavailable while checking native overlay" >&2
      return 1
    fi
    close_position="$(python3 - "$output" <<'PY'
import re
import sys
import xml.etree.ElementTree as ET

root = ET.parse(sys.argv[1]).getroot()
nodes = list(root.iter("node"))
for idx, node in enumerate(nodes):
    attrs = node.attrib
    if "Open debugger to view warnings." not in attrs.get("content-desc", ""):
        continue
    # Prefer an actual native dismissal affordance when exposed by LogBox.
    # Otherwise use the last 20dp INSIDE the measured warning bounds, as
    # React Native's close icon occupies that region on supported builds.
    match = re.fullmatch(r"\[(\d+),(\d+)\]\[(\d+),(\d+)\]", attrs.get("bounds", ""))
    if match is None:
        raise SystemExit("Android debug warning has invalid native bounds")
    x1, y1, x2, y2 = map(int, match.groups())
    if x2 - x1 < 100 or y2 - y1 < 30:
        raise SystemExit("Android debug warning has invalid native hit target")
    for candidate in nodes[idx + 1:idx + 8]:
        desc = (candidate.attrib.get("content-desc", "") + " " +
                candidate.attrib.get("text", "")).strip().lower()
        if desc not in ("close", "dismiss", "закрыть"):
            continue
        b = re.fullmatch(r"\[(\d+),(\d+)\]\[(\d+),(\d+)\]", candidate.attrib.get("bounds", ""))
        if b:
            a, c, d, e = map(int, b.groups())
            if x1 <= a < d <= x2 and y1 <= c < e <= y2:
                print((a + d) // 2, (c + e) // 2)
                raise SystemExit(0)
    print(x2 - 20, (y1 + y2) // 2)
    break
PY
)" || return 1
    if [[ -z "$close_position" ]]; then
      return 0
    fi
    echo "Android native debug overlay detected; tapping its measured close control at $close_position" >&2
    "$ADB" shell input touchscreen tap $close_position >/dev/null 2>&1 || return 1
    sleep 1.2
  done

  # Some RN debug versions present the banner as a dismissible native
  # overlay without a tappable close affordance. Back closes that overlay,
  # but may also navigate away; the caller's real accessibility and HTTP
  # assertions must still succeed, and we verify the banner is absent.
  "$ADB" shell input keyevent KEYCODE_BACK >/dev/null 2>&1 || return 1
  sleep 1.2
  "$ADB" shell uiautomator dump "$remote" >/dev/null 2>&1 || return 1
  "$ADB" pull "$remote" "$output" >/dev/null 2>&1 || return 1
  if grep -q 'Open debugger to view warnings.' "$output"; then
    echo "Android debug warning overlay still intercepts native touches" >&2
    cp "$output" "$EVIDENCE_DIR/android-debug-warning-overlay-failure.xml" 2>/dev/null || true
    "$ADB" exec-out screencap -p > "$EVIDENCE_DIR/android-debug-warning-overlay-failure.png" 2>/dev/null || true
    "$ADB" logcat -d -s ReactNativeJS:V ReactNative:W ReactNative:V > "$EVIDENCE_DIR/android-debug-warning-logcat.txt" 2>/dev/null || true
    return 1
  fi
}

# Observe the current IME insets from WindowManager (actual rendered surface).
# Some Android images no longer expose the legacy InputMethodManager booleans.
# Never infer a hidden keyboard from missing telemetry.
android_ime_visibility() {
  local windows state ime
  windows="$("$ADB" shell dumpsys window insets 2>/dev/null)" || windows=""
  ime="$(printf '%s\n' "$windows" | grep -Ei 'InsetsSource.*(type=ime|type=IME|mType=ime|mType=IME)' || true)"
  if grep -Eq 'visible=true|mVisible=true' <<<"$ime"; then
    echo visible
    return 0
  fi
  if grep -Eq 'visible=false|mVisible=false' <<<"$ime"; then
    echo hidden
    return 0
  fi
  state="$("$ADB" shell dumpsys input_method 2>/dev/null)" || return 1
  if grep -qE 'mInputShown=true|isInputViewShown=true' <<<"$state"; then
    echo visible
  elif grep -qE 'mInputShown=false|isInputViewShown=false' <<<"$state"; then
    echo hidden
  else
    return 1
  fi
}

dismiss_android_ime() {
  local state="" i poll
  for i in 0 1 2 3; do
    for poll in 1 2 3 4 5; do
      state="$(android_ime_visibility)" || state=unknown
      if [[ "$state" == hidden ]]; then
        return 0
      fi
      sleep 0.4
    done
    # Back is safe only when actual IME visibility has been established.
    if (( i < 3 )) && [[ "$state" == visible ]]; then
      "$ADB" shell input keyevent KEYCODE_BACK >/dev/null 2>&1 || return 1
    fi
  done
  echo "Android IME did not reach a verified hidden state: $state" >&2
  return 1
}

# The installed Android app reaches the isolated backend through adb reverse.
# Device/ADB transport changes during the long native suite may invalidate it.
# Verify the actual bridge before asserting a user-visible server confirmation.
ensure_demand_backend_bridge() {
  if ! kill -0 "$SERVER_PID" 2>/dev/null ||
     ! curl --fail --silent --show-error --max-time 5 http://127.0.0.1:43113/healthz >/dev/null; then
    echo "Android HelpIntent backend is unavailable on the host" >&2
    return 1
  fi
  local reverse_routes
  reverse_routes="$("$ADB" reverse --list 2>/dev/null)" || return 1
  if ! grep -Eq 'tcp:43113[[:space:]]+tcp:43113([[:space:]]|$)' <<<"$reverse_routes"; then
    echo "Android HelpIntent reverse TCP bridge missing; restoring actual device forwarding" >&2
    "$ADB" reverse tcp:43113 tcp:43113 || return 1
  fi
  "$ADB" reverse --list | grep -Eq 'tcp:43113[[:space:]]+tcp:43113([[:space:]]|$)' ||
    return 1
}

assert_help_intent_confirmation() {
  ensure_demand_backend_bridge ||
    fail "Android HelpIntent network transport is unavailable before native confirmation"
  local output="$EVIDENCE_DIR/android-demand-e2e.xml"
  local remote="/sdcard/apgic-demand-e2e.xml"
  local confirm_count_before
  confirm_count_before="$(grep -c 'APGIC native UI HelpIntent HTTP CONFIRM status=200 session_cookie_present=true' "$SERVER_LOG" 2>/dev/null || true)"

  "$ADB" shell am force-stop com.apgic.ci
  "$ADB" shell am start -W \
    -n com.apgic.ci/.MainActivity \
    --es APGIC_E2E_CAPABILITY_STATE GRANTED \
    --es APGIC_E2E_COMPATIBILITY_BASE_URL "$COMPATIBILITY_BASE_URL" \
    --es APGIC_E2E_CONTRACT_VERSION "$COMPATIBILITY_CONTRACT_VERSION" \
    --es APGIC_E2E_DEMAND_BASE_URL http://127.0.0.1:43113 \
    --es APGIC_E2E_DEMAND_SESSION_COOKIE "$SESSION_COOKIE" \
    >/dev/null

  # Android app restart and Metro reload can reset adb reverse during the
  # earlier installation/device journeys. Revalidate the transport at the
  # moment of the actual HelpIntent request, not only before app startup.
  ensure_demand_backend_bridge ||
    fail "Android HelpIntent transport lost after native activity restart"

  # A successful adb input command does not prove React Native received its
  # onChangeText event. Focus can be stolen by a late layout/keyboard transition.
  # Require the *real editable native node* to expose the requested text before
  # pressing interpret. Never manufacture an interpretation or skip this journey.
  local input_confirmed=false input_attempt
  for input_attempt in 1 2 3; do
    # Previous installed-app journeys may leave the scroll container at the
    # bottom, with the EditText clipped to y=0 while the submit button still
    # receives focus. Restore the input to a visible viewport before every
    # real touch; never count adb typing as successful without EditText readback.
    for _ in 1 2 3; do
      "$ADB" shell input swipe 300 180 300 540 450 >/dev/null 2>&1 ||
        fail "Android HelpIntent could not restore input viewport"
    done
    sleep 0.8
    seek_demand_accessibility_node "С чем нужна помощь" "" tap "$remote" "$output" ||
      fail "Android HelpIntent text input not operable in scrollable app"
    # RN multiline TextInput can lose focus after the accessibility tap due
    # to an asynchronous native layout. Verify the actual focused editable
    # field before typing rather than trusting adb's exit code.
    "$ADB" shell uiautomator dump "$remote" >/dev/null 2>&1 || true
    "$ADB" pull "$remote" "$output" >/dev/null 2>&1 || true
    if ! python3 - "$output" <<'PY'
import sys
import xml.etree.ElementTree as ET
try:
    nodes = ET.parse(sys.argv[1]).getroot().iter("node")
    found = any(n.get("focused") == "true" and
                (n.get("class", "").endswith("EditText") or n.get("editable") == "true")
                for n in nodes)
except (OSError, ET.ParseError):
    found = False
raise SystemExit(0 if found else 1)
PY
    then
      echo "Android TextInput tap did not focus native editable node; retrying focus" >&2
      seek_demand_accessibility_node "С чем нужна помощь" "" tap "$remote" "$output" ||
        fail "Android HelpIntent native editable focus lost"
    fi
    # Replace rather than append after a partially delivered input attempt.
    "$ADB" shell input keyevent KEYCODE_MOVE_END >/dev/null 2>&1 || true
    "$ADB" shell input keyevent --longpress KEYCODE_DEL >/dev/null 2>&1 || true
    "$ADB" shell input text 'anxiety%ssleep' >/dev/null ||
      fail "Android adb could not type HelpIntent text"
    for _ in 1 2 3 4 5; do
      sleep 0.5
      "$ADB" shell uiautomator dump "$remote" >/dev/null 2>&1 || continue
      "$ADB" pull "$remote" "$output" >/dev/null 2>&1 || continue
      if python3 - "$output" <<'PY'
import sys
import xml.etree.ElementTree as ET
try:
    root = ET.parse(sys.argv[1]).getroot()
except (OSError, ET.ParseError):
    raise SystemExit(1)
# RN may surface the accessible label on a wrapper and the edited text
# on its child EditText. Only accept an actual edit control containing both
# terms, not unrelated labels or explanatory text elsewhere in the app.
for node in root.iter("node"):
    if not (node.attrib.get("class", "").endswith("EditText") or
            node.attrib.get("editable") == "true"):
        continue
    value = node.attrib.get("text", "").lower()
    if "anxiety" in value and "sleep" in value:
        raise SystemExit(0)
raise SystemExit(1)
PY
      then
        input_confirmed=true
        break
      fi
    done
    [[ "$input_confirmed" == true ]] && break
    echo "Android HelpIntent typing not reflected in real TextInput; refocusing attempt $input_attempt" >&2
  done
  if [[ "$input_confirmed" != true ]]; then
    cp "$output" "$EVIDENCE_DIR/android-helpintent-input-failure.xml" 2>/dev/null || true
    "$ADB" exec-out screencap -p > "$EVIDENCE_DIR/android-helpintent-input-failure.png" 2>/dev/null || true
    python3 - "$output" <<'PY' >&2 || true
import sys
import xml.etree.ElementTree as ET
try:
    root = ET.parse(sys.argv[1]).getroot()
    for n in root.iter("node"):
        if n.get("focused") == "true" or "помощь" in (n.get("content-desc","")+" "+n.get("text","")).lower():
            print("Android actual input node:",
                  {k: n.get(k) for k in ("class","content-desc","text","focused","bounds")})
except (OSError, ET.ParseError) as exc:
    print("Android input tree unavailable:", exc)
PY
    fail "Android HelpIntent TextInput did not retain typed user request"
  fi
  # Dismiss the IME deterministically before navigating to the real
  # interpretation button: a still-visible keyboard intercepts scrolls,
  # making the enabled native control unreachable on small emulators.
  dismiss_android_ime || fail "Android IME blocks HelpIntent interpretation navigation"
  sleep 1
  ensure_demand_backend_bridge ||
    fail "Android HelpIntent transport lost before native interpretation request"
  # The accessibility tree can report a stationary Pressable while a late
  # React Native/IME surface still intercepts its first tap. A successful
  # adb input exit code does NOT prove the interpretation ran. Require the
  # real native semantic transition, and retry the actual user action with
  # a fresh, measured hit target (never fabricate a response).
  local interpretation_verified=false interpretation_attempt
  for interpretation_attempt in 1 2 3; do
    ensure_demand_backend_bridge ||
      fail "Android HelpIntent backend connection lost during interpretation"
    dismiss_android_ime ||
      fail "Android IME intercepts interpretation action"
    dismiss_android_debug_warning_overlay "$remote" "$output" ||
      fail "Android debug warning blocks interpretation action"
    seek_demand_accessibility_node "Разобрать запрос" "" tap "$remote" "$output" ||
      fail "Android HelpIntent interpret button not operable"
    # Diagnosis and checkboxes need not fit in one viewport: verify the
    # actual app accessibility state, not the input command's return code.
    if seek_demand_accessibility_node 'native-demand-diagnosis:false' "" observe "$remote" "$output"; then
      interpretation_verified=true
      break
    fi
    echo "Android native interpretation attempt $interpretation_attempt: no verified semantic transition" >&2
  done
  [[ "$interpretation_verified" == true ]] ||
    fail "Android interpretation did not clearly reject automated diagnosis"
  seek_demand_accessibility_node 'Тема anxiety' true observe "$remote" "$output" ||
    fail "Android interpretation did not offer selected anxiety topic"
  seek_demand_accessibility_node 'Тема sleep' true observe "$remote" "$output" ||
    fail "Android interpretation did not offer selected sleep topic"

  seek_demand_accessibility_node 'Тема anxiety' true tap "$remote" "$output" ||
    fail "Android suggested anxiety topic not correctable by touch"
  seek_demand_accessibility_node 'Тема anxiety' false observe "$remote" "$output" ||
    fail "Android correction did not actually uncheck anxiety topic"
  seek_demand_accessibility_node 'Тема sleep' true observe "$remote" "$output" ||
    fail "Android correction inadvertently unchecked chosen sleep topic"
  # Android ScrollView can consume the first touch immediately after a scroll.
  # Require a real state transition from DRAFT before accepting the press.
  # Retry the actual accessible button, never synthesize confirmation.
  # A fresh coordinate is obtained by the accessibility locator. After the
  # tap, DO NOT sweep the ScrollView while waiting for React Native to deliver
  # its press: such sweeps can reclaim the responder and mask the transition.
  # Observe this action in place, then independently verify the server result.
  local press_accepted=false
  local attempt tick press_log_count confirm_http_count
  "$ADB" logcat -c >/dev/null 2>&1 || true
  for attempt in 1 2 3; do
    dismiss_android_ime || fail "Android IME still intercepts confirmation taps"
    dismiss_android_debug_warning_overlay "$remote" "$output" || fail "Android native debug warning overlay blocks confirmation button"
    seek_demand_accessibility_node "Подтвердить темы запроса" "" tap "$remote" "$output" ||
      fail "Android confirmed-topic action inaccessible after scrolling"
    for tick in $(seq 1 12); do
      sleep 1
      "$ADB" shell uiautomator dump "$remote" >/dev/null 2>&1 || true
      "$ADB" pull "$remote" "$output" >/dev/null 2>&1 || true
      if grep -qE 'native-demand-status:(RUNNING|CONFIRMED|FAIL)' "$output"; then
        press_accepted=true
        break
      fi
      # A native onPress may finish the server round-trip between UI dumps.
      # The authenticated incremental HTTP outcome is checked separately.
      confirm_http_count="$(grep -c 'APGIC native UI HelpIntent HTTP CONFIRM status=200 session_cookie_present=true' "$SERVER_LOG" 2>/dev/null || true)"
      if (( confirm_http_count > confirm_count_before )); then
        press_accepted=true
        break
      fi
    done
    [[ "$press_accepted" == true ]] && break
  done
  if [[ "$press_accepted" != true ]]; then
    press_log_count="$("$ADB" logcat -d -s ReactNativeJS:V 2>/dev/null | grep -c 'APGIC_CONFIRM_PRESS$' || true)"
    echo "Android APGIC_CONFIRM_PRESS_IN count: $("$ADB" logcat -d -s ReactNativeJS:V 2>/dev/null | grep -c 'APGIC_CONFIRM_PRESS_IN' || true)" >&2
    echo "Android APGIC_CONFIRM_PRESS_OUT count: $("$ADB" logcat -d -s ReactNativeJS:V 2>/dev/null | grep -c 'APGIC_CONFIRM_PRESS_OUT' || true)" >&2
    echo "Android ReactNativeJS lines: $("$ADB" logcat -d -s ReactNativeJS:V 2>/dev/null | grep -c . || true)" >&2
    echo "Android UI-visible touch evidence:" >&2
    grep -oE 'native-demand-touch:down:[0-9]+:up:[0-9]+:press:[0-9]+' "$output" | tail -n 1 >&2 || true
    cp "$output" "$EVIDENCE_DIR/android-confirm-failure.xml" 2>/dev/null || true
    "$ADB" exec-out screencap -p > "$EVIDENCE_DIR/android-confirm-failure.png" 2>/dev/null || true
    "$ADB" shell dumpsys input_method 2>/dev/null | grep -E 'mInputShown|isInputViewShown' >&2 || true
    "$ADB" shell dumpsys window 2>/dev/null | grep -E 'mCurrentFocus|mFocusedWindow' >&2 || true
    echo "Android APGIC_CONFIRM_PRESS logcat count: ${press_log_count:-0}" >&2
    "$ADB" logcat -d -s ReactNativeJS:V 2>/dev/null | tail -n 40 >&2 || true
    fail "Android confirmation did not leave DRAFT after three actual taps (onPress count=${press_log_count:-0})"
  fi

  # Confirmation is above the bottom action button in a long ScrollView.
  # UiAutomator includes only the visible viewport; checking the stationary
  # bottom viewport reports NOT_VISIBLE even after a successful server response.
  # Follow the actual accessibility node into view before reading its state.
  # Never infer success from HTTP logs or from a missing/hidden UI node.
  local confirm_state=""
  local confirm_attempt
  for confirm_attempt in $(seq 1 3); do
    if seek_demand_accessibility_node 'native-demand-status:CONFIRMED' "" observe "$remote" "$output"; then
      confirm_state="CONFIRMED"
      break
    fi
    if seek_demand_accessibility_node 'native-demand-status:FAIL' "" observe "$remote" "$output"; then
      confirm_state="FAIL"
      seek_demand_accessibility_node 'native-demand-error' "" observe "$remote" "$output" || true
      [[ -f "$output" ]] && grep -oE 'content-desc="native-demand-error"[^>]*|text="[^"]*"' "$output" | tail -n 12 >&2 || true
      fail "Android real confirmation failed; inspect backend HTTP outcome and native user-visible error"
    fi
    # RUNNING is not completion. An absent label must never count as a pass.
    sleep 1
  done
  [[ "$confirm_state" == "CONFIRMED" ]] ||
    fail "Android confirmation did not reach a visible server-acknowledged state; inspect HelpIntent HTTP outcomes and accessibility evidence"
  # A visible confirmation alone is not evidence that the canonical server
  # accepted a NEW request. Previous checkout tests may already have issued
  # successful confirmations, so demand an incremental owner-session HTTP
  # success within this actual installed-app journey.
  local confirm_count_after
  confirm_count_after="$(grep -c 'APGIC native UI HelpIntent HTTP CONFIRM status=200 session_cookie_present=true' "$SERVER_LOG" 2>/dev/null || true)"
  (( confirm_count_after > confirm_count_before )) ||
    fail "Android user-visible confirmation lacked a new authenticated HTTP 200 server outcome"

  seek_demand_accessibility_node 'native-demand-confirmed' "" observe "$remote" "$output" ||
    fail "Android canonical HelpIntent did not confirm after user correction"
  seek_demand_accessibility_node 'native-demand-diagnosis:false' "" observe "$remote" "$output" ||
    fail "Android confirmed HelpIntent lost no-diagnosis safeguard"
  seek_demand_accessibility_node 'Тема sleep' true observe "$remote" "$output" ||
    fail "Android canonical confirmed HelpIntent lost the remaining topic"
  # Suggested topics remain rendered after correction: require a checked=false
  # UI checkbox, which proves the user's exclusion persisted without treating
  # missing accessibility data as evidence of success.
  seek_demand_accessibility_node 'Тема anxiety' false observe "$remote" "$output" ||
    fail "Android confirmed HelpIntent silently reselected or hid explicitly removed anxiety topic"
  echo "Android installed-app production HelpIntent interpretation/correction/no-diagnosis: PASS"
}

assert_tenant_isolation() {
  local output="$EVIDENCE_DIR/android-capability-e2e-auth001.xml"

  "$ADB" shell am force-stop com.apgic.ci
  "$ADB" shell am start -W \
    -n com.apgic.ci/.MainActivity \
    --es APGIC_E2E_CAPABILITY_STATE GRANTED \
    --es APGIC_E2E_COMPATIBILITY_BASE_URL "$COMPATIBILITY_BASE_URL" \
    --es APGIC_E2E_CONTRACT_VERSION "$COMPATIBILITY_CONTRACT_VERSION" \
    --es APGIC_E2E_AUTHZ_BASE_URL http://127.0.0.1:43113 \
    --es APGIC_E2E_AUTHZ_SESSION_COOKIE "$SESSION_COOKIE" \
    --es APGIC_E2E_AUTHZ_OWN_ORGANIZATION_ID 00000000-0000-0000-0000-00000000a001 \
    --es APGIC_E2E_AUTHZ_FOREIGN_ORGANIZATION_ID 00000000-0000-0000-0000-00000000b001 \
    --es APGIC_E2E_AUTHZ_FOREIGN_PRIVATE_MARKER "AUTH001_FOREIGN_PRIVATE_SENTINEL_7F4A9C" \
    --es APGIC_E2E_AUTHZ_SURFACE ANDROID \
    >/dev/null

  if dump_until_labels_visible /sdcard/apgic-auth001-e2e.xml "$output" \
       'authz-e2e:PASS' \
       'authz-e2e-own-allowed:true' \
       'authz-e2e-cross-denied:true' \
       'authz-e2e-forged-denied:true' \
       'authz-e2e-disclosure-blocked:true' \
       'authz-e2e-cross-audit:true' \
       'authz-e2e-forged-audit:true'; then
    if grep -Fq 'AUTH001_FOREIGN_PRIVATE_SENTINEL_7F4A9C' "$output"; then
      fail "installed Android AUTH-001 proof disclosed foreign private marker"
    fi
    echo "Android installed-app AUTH-001 tenant isolation + audit: PASS"
    return 0
  fi

  [[ -f "$output" ]] && cat "$output" >&2 || true
  fail "installed Android app did not prove AUTH-001 tenant isolation"
}


assert_organization_product_lifecycle() {
  local headers
  local org_product_base_url="${APGIC_NATIVE_ORG_PRODUCT_BASE_URL:-}"
  [[ "$org_product_base_url" =~ ^http://127\.0\.0\.1:([1-9][0-9]{0,4})$ ]] && (( BASH_REMATCH[1] <= 65535 )) \
    || fail "canonical isolated Organization/Product API required"
  local org_product_port="${BASH_REMATCH[1]}"
  "$ADB" reverse "tcp:$org_product_port" "tcp:$org_product_port"
  local org_product_session_cookie
  local output="$EVIDENCE_DIR/android-org-product-e2e.xml"
  headers="$(mktemp)"
  curl -fsS -D "$headers" -o "$EVIDENCE_DIR/android-org-product-bootstrap.json" \
    -H 'content-type: application/json' \
    --data '{"free_text":"android native organization product isolated proof"}' \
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

  "$ADB" shell am force-stop com.apgic.ci
  "$ADB" shell am start -W \
    -n com.apgic.ci/.MainActivity \
    --es APGIC_E2E_CAPABILITY_STATE GRANTED \
    --es APGIC_E2E_COMPATIBILITY_BASE_URL "$COMPATIBILITY_BASE_URL" \
    --es APGIC_E2E_CONTRACT_VERSION "$COMPATIBILITY_CONTRACT_VERSION" \
    --es APGIC_E2E_ORG_PRODUCT_BASE_URL "$org_product_base_url" \
    --es APGIC_E2E_ORG_PRODUCT_SESSION_COOKIE "$org_product_session_cookie" \
    --es APGIC_E2E_ORG_PRODUCT_SURFACE ANDROID \
    >/dev/null

  if dump_until_labels_visible /sdcard/apgic-org-product-e2e.xml "$output" \
       'org-product-e2e:PASS' \
       'org-product-e2e-created:true' \
       'org-product-e2e-direction-created:true' \
       'org-product-e2e-product-published:true' \
       'org-product-e2e-direction-archived:true' \
       'org-product-e2e-product-preserved:true' \
       'org-product-e2e-explicit-roles:true'; then
    echo "Android installed-app isolated PostgreSQL Organization/Product lifecycle: PASS"
    return 0
  fi

  [[ -f "$output" ]] && cat "$output" >&2 || true
  fail "installed Android app did not complete isolated PostgreSQL Organization/Product lifecycle"
}

assert_account_deletion() {
  local output="$EVIDENCE_DIR/android-deletion-e2e.xml"
  local identity_id
  local request_id="android-deletion-e2e-request"

  identity_id="$(
    python3 - /tmp/apgic-installation-bootstrap-android.json <<'PY'
import json
import sys
payload = json.load(open(sys.argv[1], encoding="utf-8"))
value = payload.get("client_identity_id", "")
if not value:
    raise SystemExit("bootstrap identity id missing")
print(value)
PY
  )"

  "$ADB" shell am force-stop com.apgic.ci
  "$ADB" shell am start -W \
    -n com.apgic.ci/.MainActivity \
    --es APGIC_E2E_CAPABILITY_STATE GRANTED \
    --es APGIC_E2E_COMPATIBILITY_BASE_URL "$COMPATIBILITY_BASE_URL" \
    --es APGIC_E2E_CONTRACT_VERSION "$COMPATIBILITY_CONTRACT_VERSION" \
    --es APGIC_E2E_DELETION_BASE_URL http://127.0.0.1:43113 \
    --es APGIC_E2E_DELETION_SESSION_COOKIE "$SESSION_COOKIE" \
    --es APGIC_E2E_DELETION_IDENTITY_ID "$identity_id" \
    --es APGIC_E2E_DELETION_REQUEST_ID "$request_id" \
    --es APGIC_E2E_DELETION_PLATFORM ANDROID \
    >/dev/null

  if dump_until_labels_visible /sdcard/apgic-deletion-e2e.xml "$output" \
       'deletion-e2e:PASS' \
       'deletion-e2e-state:PARTIALLY_RETAINED_WITH_REASON' \
       'deletion-e2e-deactivation:false' \
       'deletion-e2e-profile-erased:true' \
       'deletion-e2e-ledger-retained:true' \
       'deletion-e2e-idempotent:true'; then
    echo "Android installed-app canonical account deletion + idempotent replay: PASS"
    return 0
  fi

  [[ -f "$output" ]] && cat "$output" >&2 || true
  fail "installed Android app did not complete canonical account deletion"
}

assert_compatibility_policy
assert_remote_config_kill_switch
assert_installation_lifecycle
assert_workspace_switch
assert_tenant_isolation
assert_deep_link_runtime
assert_notification_runtime
prepare_offline_checkout
assert_offline_mutation_restart
assert_realtime_lifecycle
assert_accessibility_and_device_matrix
assert_help_intent_confirmation
assert_account_deletion
assert_organization_product_lifecycle

echo "ANDROID CAPABILITY + COMPATIBILITY + INSTALLATION + AUTHZ + DEMAND + DELETION + ORG-PRODUCT + DEEP-LINK + NOTIFICATION + OFFLINE-SYNC + REALTIME + ACCESSIBILITY NATIVE E2E: PASS"
