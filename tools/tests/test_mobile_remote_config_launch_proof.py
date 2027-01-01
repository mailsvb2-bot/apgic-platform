from __future__ import annotations

import os
import subprocess
import tempfile
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]


class RemoteConfigLaunchProof(unittest.TestCase):
    def run_ios(self, mode: str):
        source = (ROOT / 'tools/mobile_ios_capability_e2e.sh').read_text()
        begin = source.index('assert_remote_config_kill_switch() {')
        end = source.index('assert_installation_lifecycle() {', begin)
        poll_begin = source.index('ax_poll_begin() {')
        poll_end = source.index('ax_snapshot() {', poll_begin)
        helper = source[poll_begin:poll_end] + source[begin:end]
        with tempfile.TemporaryDirectory() as tmp:
            evidence = Path(tmp) / 'evidence'
            evidence.mkdir()
            log = Path(tmp) / 'requests.log'
            # Even a preexisting genuine HTTP request and matching stale labels
            # cannot establish this launch's new network proof.
            log.write_text('APGIC native signed remote config HTTP status=200\n')
            mock = '''
set -euo pipefail
UDID=fake
APP=/fake/APGIC.app
IDB=mock_idb
COMPATIBILITY_BASE_URL=http://127.0.0.1:43113
COMPATIBILITY_CONTRACT_VERSION=0.10.0-r0-remote-config
REMOTE_CONFIG_E2E_KEY_ID=test
REMOTE_CONFIG_E2E_PUBLIC_KEY_BASE64=test
UNINSTALLS=0
INSTALLS=0
LAUNCHES=0
PHASE=NETWORK
sleep() { :; }
fail() { echo "HARD_FAIL $*" >&2; exit 92; }
xcrun() {
  [[ "$1" == simctl ]] || return 78
  case "$2" in
    uninstall) UNINSTALLS=$((UNINSTALLS+1));;
    install) INSTALLS=$((INSTALLS+1));;
    terminate) :;;
    *) return 78;;
  esac
}
launch_registered_app() {
  LAUNCHES=$((LAUNCHES+1))
  [[ "$*" == *'--terminate-running-process fake com.apgic.ci --apgic-e2e-contract-version 0.10.0-r0-remote-config'* ]] || return 93
  [[ "$UNINSTALLS" == 1 && "$INSTALLS" == 1 ]] || return 94
  if [[ "$SIMCTL_CHILD_APGIC_E2E_REMOTE_CONFIG_BASE_URL" == *43199 ]]; then
    PHASE=LAST_KNOWN_SAFE
  else
    PHASE=NETWORK
    if [[ "$MODE" != stale ]]; then echo 'APGIC native signed remote config HTTP status=200' >> "$SERVER_LOG"; fi
  fi
  if [[ "$MODE" == crash ]]; then return 95; fi
}
mock_idb() {
  local reason=REMOTE_CONFIG_APPLIED status=PASS
  if [[ "$PHASE" == LAST_KNOWN_SAFE ]]; then reason=REMOTE_CONFIG_FETCH_FAILED; fi
  if [[ "$MODE" == no-ax && "$PHASE" == LAST_KNOWN_SAFE ]]; then return 1; fi
  if [[ "$MODE" == mixed && "$PHASE" == LAST_KNOWN_SAFE ]]; then status=RUNNING; fi
  printf '[{"AXLabel":"remote-config-e2e:%s"},{"AXLabel":"remote-config-source:%s"},{"AXLabel":"remote-config-reason:%s"},{"AXLabel":"remote-config-capability:REALTIME_CONSULTATION:DISABLED"}]' "$status" "$PHASE" "$reason"
}
ax_snapshot() { mock_idb >"$1"; }
'''
            return subprocess.run(['bash','-c',mock+'\n'+helper+'\nassert_remote_config_kill_switch\necho "PROVED INSTALLS=$INSTALLS LAUNCHES=$LAUNCHES UNINSTALLS=$UNINSTALLS"'],
                env={**os.environ,'ROOT':str(ROOT),'EVIDENCE_DIR':str(evidence),'SERVER_LOG':str(log),'MODE':mode},
                capture_output=True,text=True,check=False)

    def test_network_and_offline_use_one_container_and_explicit_contract(self):
        result = self.run_ios('healthy')
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn('PROVED INSTALLS=1 LAUNCHES=2 UNINSTALLS=1', result.stdout)

    def test_matching_labels_without_a_new_backend_request_fail(self):
        result = self.run_ios('stale')
        self.assertEqual(result.returncode, 92, result.stderr)
        self.assertIn('did not prove the complete signed remote config', result.stderr)

    def test_mixed_cached_tree_fails_without_reinstalling_cache(self):
        result = self.run_ios('mixed')
        self.assertEqual(result.returncode, 92, result.stderr)
        self.assertIn('did not preserve last-known-safe', result.stderr)

    def test_missing_ax_evidence_is_not_a_product_cache_verdict_or_pass(self):
        result = self.run_ios('no-ax')
        self.assertEqual(result.returncode, 92, result.stderr)
        self.assertIn('no fresh AXBridge observation after restart', result.stderr)
        self.assertNotIn('did not preserve last-known-safe', result.stderr)
        self.assertNotIn('restart last-known-safe: PASS', result.stdout)

    def test_real_launch_crash_cannot_be_accepted(self):
        result = self.run_ios('crash')
        self.assertEqual(result.returncode, 92, result.stderr)
        self.assertIn('app launch failed', result.stderr)
