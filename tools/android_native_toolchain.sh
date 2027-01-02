#!/usr/bin/env bash
# Install only the pinned native build packages on the disposable CI SDK.
# A broken SDK archive is an installation failure, not a Gradle retry.
set -euo pipefail
if [[ "${GITHUB_ACTIONS:-}" != true || "${RUNNER_ENVIRONMENT:-}" != github-hosted ]]; then
  echo "Android SDK installer requires a disposable GitHub-hosted CI runner" >&2; exit 2
fi
SDK_ROOT="${ANDROID_SDK_ROOT:-${ANDROID_HOME:-}}"
test -n "$SDK_ROOT"
SDK_ROOT="$(realpath "$SDK_ROOT")"
test -d "$SDK_ROOT"
test "$SDK_ROOT" != /
SDKMANAGER="$SDK_ROOT/cmdline-tools/latest/bin/sdkmanager"
if [ ! -x "$SDKMANAGER" ]; then
  SDKMANAGER="$(command -v sdkmanager || true)"
fi
test -n "$SDKMANAGER"
yes | "$SDKMANAGER" --sdk_root="$SDK_ROOT" --licenses >/dev/null || true
revision() {
  test -f "$1/source.properties" &&
  awk -F= '/^[[:space:]]*Pkg.Revision[[:space:]]*=/ {gsub(/[[:space:]]/,"",$2); print $2}' "$1/source.properties"
}
verify_component() {
  local kind="$1" version="$2" dir="$3"
  local installed
  installed="$(revision "$dir" || true)"
  if [[ "$installed" != "$version" ]]; then
    printf 'Android %s package revision: expected %s, observed %s\n' "$kind" "$version" "${installed:-missing}" >&2
    return 1
  fi
  case "$kind" in
    ndk)
      local clang="$dir/toolchains/llvm/prebuilt/linux-x86_64/bin/clang"
      test -x "$clang" && "$clang" --version >/dev/null
      ;;
    cmake)
      if [[ ! -x "$dir/bin/cmake" || ! -x "$dir/bin/ninja" ]]; then
        echo "Android CMake or Ninja executable missing" >&2; return 1
      fi
      # CMake's human-readable version may include a vendor suffix. Its
      # capabilities JSON is the authoritative numeric version contract.
      "$dir/bin/cmake" -E capabilities | python3 -c '
import json, sys
try:
    version = json.load(sys.stdin)["version"]
    actual = ".".join(str(version[k]) for k in ("major", "minor", "patch"))
except (ValueError, KeyError, TypeError) as exc:
    sys.exit(f"Invalid CMake capabilities: {exc}")
print(f"CMake capabilities version: {actual} (expected {sys.argv[1]})")
sys.exit(0 if actual == sys.argv[1] else 1)
' "$version" && "$dir/bin/ninja" --version

      ;;
    *) return 1 ;;
  esac
}
install_component() {
  local kind="$1" version="$2" dir="$SDK_ROOT/$1/$2" attempt
  # The resolved package path must remain inside this SDK.
  test "$(realpath -m "$dir")" = "$dir"
  if verify_component "$kind" "$version" "$dir"; then
    echo "Verified existing Android $kind $version"
    return 0
  fi
  for attempt in 1 2 3; do
    echo "Installing pinned Android $kind $version (attempt $attempt/3)"
    rm -rf --one-file-system -- "$dir"
    # sdkmanager leaves failed package operations here. Do not remove other
    # SDK packages, cache directories, or data outside the dedicated SDK.
    if [ -d "$SDK_ROOT/.temp" ] && [ ! -L "$SDK_ROOT/.temp" ]; then
      find "$SDK_ROOT/.temp" -mindepth 1 -maxdepth 1 -type d -name 'PackageOperation*' -exec rm -rf --one-file-system -- {} +
    fi
    if "$SDKMANAGER" --sdk_root="$SDK_ROOT" "$kind;$version" &&
       verify_component "$kind" "$version" "$dir"; then
      echo "Verified Android $kind $version"
      return 0
    fi
    rm -rf --one-file-system -- "$dir"
    if [ "$attempt" -lt 3 ]; then sleep $((attempt * 5)); fi
  done
  echo "Failed to install verified Android $kind $version after 3 attempts" >&2
  return 1
}
install_component ndk 27.1.12297006
install_component cmake 3.22.1
