from __future__ import annotations

import os
import subprocess
import tempfile
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
HARNESS = ROOT / "tools/mobile_ios_capability_e2e.sh"


def shell_function(source: str, name: str) -> str:
    start = source.index(name + "() {")
    end = source.index("\n}\n", start) + 2
    return source[start:end]


class IOSCompatibilityRecoveryTest(unittest.TestCase):
    """Execute the actual bounded compatibility harness against controlled AX failure."""

    def run_compatibility(self, mode: str) -> subprocess.CompletedProcess[str]:
        source = HARNESS.read_text(encoding="utf-8")
        with tempfile.TemporaryDirectory() as directory:
            script = r"""
set -euo pipefail
EVIDENCE_DIR="$TEST_DIR"
SERVER_LOG="$TEST_DIR/server.log"
: >"$SERVER_LOG"
UDID=test-simulator
APP=/fake/APGIC.app
SESSION_COOKIE=synthetic
IDB=mock_idb
SUPPORTED=0
UNSUPPORTED=0
REBOOTS=0
FIRST_ID=""
LAST_ID=""
sleep() { :; }
fail() { echo "HARD_FAIL $*"; exit 91; }
xcrun() {
  [[ "$1" == simctl ]] || return 78
  case "$2" in
    shutdown|terminate|uninstall|install|bootstatus) return 0 ;;
    boot) REBOOTS=$((REBOOTS + 1)); return 0 ;;
    spawn) return 0 ;;
    *) return 78 ;;
  esac
}
launch_registered_app() {
  local version="$SIMCTL_CHILD_APGIC_E2E_CONTRACT_VERSION"
  if [[ "$version" == 0.8.0-r2-offline-sync ]]; then
    SUPPORTED=$((SUPPORTED + 1))
    LAST_ID="$SIMCTL_CHILD_APGIC_E2E_INSTALLATION_ID"
    if [[ -z "$FIRST_ID" ]]; then FIRST_ID="$LAST_ID"; fi
  else
    UNSUPPORTED=$((UNSUPPORTED + 1))
  fi
  if [[ "$MOCK_MODE" != stale-server ]]; then
    echo "APGIC native compatibility platform=IOS contract=$version status=200" >>"$SERVER_LOG"
  fi
}
mock_idb() {
  if [[ "$UNSUPPORTED" -gt 0 ]]; then
    printf '%s\n' '[{"AXLabel":"compatibility-e2e:PASS"},{"AXLabel":"compatibility-status:UPDATE_REQUIRED"},{"AXLabel":"compatibility-reason:CLIENT_CONTRACT_UNSUPPORTED"},{"AXLabel":"compatibility-update-reason:INCOMPATIBLE_CRITICAL"},{"AXLabel":"compatibility-update-action"}]'
    return 0
  fi
  if [[ "$MOCK_MODE" == always-missing || "$SUPPORTED" -eq 1 || "$REBOOTS" -lt 1 || "$FIRST_ID" == "$LAST_ID" ]]; then
    return 1
  fi
  printf '%s\n' '[{"AXLabel":"installation-e2e:PASS"},{"AXLabel":"installation-e2e-state:REVOKED"},{"AXLabel":"installation-e2e-generation:2"}]'
}
ax_snapshot() { mock_idb >"$1"; }
trap 'echo "SUPPORTED=$SUPPORTED UNSUPPORTED=$UNSUPPORTED REBOOTS=$REBOOTS"; [[ "$FIRST_ID" != "$LAST_ID" ]] && echo "FRESH_ID=yes" || echo "FRESH_ID=no"' EXIT
"""
            for name in ("ax_poll_begin", "ax_poll_active", "json_has_ax_label", "describe_compatibility_evidence", "assert_compatibility_policy"):
                script += "\n" + shell_function(source, name) + "\n"
            script += "\nassert_compatibility_policy\n"
            return subprocess.run(
                ["bash", "-c", script],
                env={"PATH": os.environ.get("PATH", "/usr/bin:/bin"), "TEST_DIR": directory, "MOCK_MODE": mode},
                capture_output=True,
                text=True,
                check=False,
            )

    def test_supported_compatibility_recovers_with_fresh_installation_and_simulator(self) -> None:
        result = self.run_compatibility("missing-once")
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertIn("SUPPORTED=2 UNSUPPORTED=1 REBOOTS=1", result.stdout)
        self.assertIn("FRESH_ID=yes", result.stdout)
        self.assertIn("iOS supported previous contract remained operational: PASS", result.stdout)

    def test_supported_policy_does_not_pass_without_real_ax_evidence(self) -> None:
        result = self.run_compatibility("always-missing")
        self.assertEqual(result.returncode, 91, result.stdout + result.stderr)
        self.assertIn("SUPPORTED=3 UNSUPPORTED=0 REBOOTS=2", result.stdout)
        self.assertNotIn("previous contract remained operational: PASS", result.stdout)

    def test_supported_policy_does_not_pass_without_fresh_server_request(self) -> None:
        result = self.run_compatibility("stale-server")
        self.assertEqual(result.returncode, 91, result.stdout + result.stderr)
        self.assertIn("SUPPORTED=3 UNSUPPORTED=0 REBOOTS=2", result.stdout)
        self.assertNotIn("previous contract remained operational: PASS", result.stdout)
