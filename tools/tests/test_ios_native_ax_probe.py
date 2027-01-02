from __future__ import annotations

import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import time
import unittest

ROOT = Path(__file__).resolve().parents[2]
HARNESS = ROOT / "tools/mobile_ios_capability_e2e.sh"
PROBE = ROOT / "tools/ios_native_ax_probe.py"
GENUINE = '[{"AXLabel":"capability-state:UNAVAILABLE"},{"AXLabel":"capability-fallback:CAPABILITY_UNAVAILABLE"}]\n'


def shell_function(source: str, name: str) -> str:
    start = source.index(name + "() {")
    end = source.index("\n}\n", start) + 2
    return source[start:end]


class IOSNativeAXProbeTest(unittest.TestCase):
    def run_probe(self, source: str, timeout: float = 1.0) -> subprocess.CompletedProcess:
        with tempfile.TemporaryDirectory() as work:
            idb = Path(work) / "idb"
            idb.write_text(f"#!{sys.executable}\n" + source, encoding="utf-8")
            idb.chmod(0o700)
            return subprocess.run(
                [sys.executable, str(PROBE), str(timeout), str(idb), "isolated-simulator"],
                capture_output=True, text=True, timeout=4, check=False,
            )

    def test_exact_arguments_and_unchanged_real_tree(self):
        result = self.run_probe(
            "import sys\n"
            "assert sys.argv[1:] == ['ui','describe-all','--udid','isolated-simulator',"
            "'--api','axbridge','--json','--nested']\n"
            f"sys.stdout.write({GENUINE!r})\n"
        )
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(result.stdout, GENUINE)
        self.assertEqual(json.loads(result.stdout)[1]["AXLabel"], "capability-fallback:CAPABILITY_UNAVAILABLE")

    def test_valid_but_uncommitted_snapshot_is_not_published_after_timeout(self):
        started = time.monotonic()
        result = self.run_probe(
            "import sys,time\n"
            f"sys.stdout.write({GENUINE!r});sys.stdout.flush()\n"
            "time.sleep(20)\n", timeout=0.25,
        )
        self.assertLess(time.monotonic() - started, 3)
        self.assertEqual(result.returncode, 124, result.stderr)
        self.assertEqual(result.stdout, "")
        self.assertIn("timed out", result.stderr)

    def test_partial_json_empty_and_nonzero_are_not_evidence(self):
        for source in (
            "print('[{\"AXLabel\":')",
            "print('[]')",
            f"import sys;sys.stdout.write({GENUINE!r});sys.exit(3)",
        ):
            with self.subTest(source=source):
                result = self.run_probe(source)
                self.assertNotEqual(result.returncode, 0)
                self.assertEqual(result.stdout, "")

    def test_real_shell_window_ends_and_truncates_previous_evidence(self):
        source = HARNESS.read_text(encoding="utf-8")
        helpers = "\n".join(shell_function(source, f) for f in ("ax_poll_begin", "ax_poll_active", "ax_snapshot"))
        with tempfile.TemporaryDirectory() as work:
            output = Path(work) / "snapshot.json"
            output.write_text(GENUINE, encoding="utf-8")
            script = '''
set -euo pipefail
ax_poll_begin 1
ax_poll_active
# Simulate expiry without a native device or a one-second sleep.
SECONDS=$((AX_POLL_DEADLINE+1))
if ax_poll_active; then exit 90; fi
if ax_snapshot "$OUTPUT"; then exit 91; else status=$?; fi
[[ "$status" == 124 ]] && [[ ! -s "$OUTPUT" ]]
'''
            result = subprocess.run(
                ["bash", "-c", helpers + "\n" + script],
                env={**os.environ, "ROOT": str(ROOT), "OUTPUT": str(output), "IDB": "/nonexistent", "UDID": "unused"},
                capture_output=True, text=True, check=False,
            )
            self.assertEqual(result.returncode, 0, result.stderr)
            self.assertEqual(output.read_text(), "")

    def test_scoped_reconnect_after_three_failed_reads_never_supplies_evidence(self):
        source = HARNESS.read_text()
        helpers = "\n".join(shell_function(source, f) for f in ("ax_poll_begin", "ax_poll_active", "ax_snapshot"))
        with tempfile.TemporaryDirectory() as work:
            idb = Path(work) / "idb"
            calls = Path(work) / "calls"
            output = Path(work) / "snapshot.json"
            idb.write_text(f"#!{sys.executable}\n"
                           "import sys, pathlib, os\n"
                           "p=pathlib.Path(os.environ['CALLS']); args=sys.argv[1:]\n"
                           "with p.open('a') as f: f.write(' '.join(args)+'\\n')\n"
                           "if args[0]=='ui':\n"
                           "  if 'connect isolated-simulator' not in p.read_text(): sys.exit(1)\n"
                           f"  sys.stdout.write({GENUINE!r})\n"
                           "else: assert args in [['disconnect','isolated-simulator'],['connect','isolated-simulator']]\n")
            idb.chmod(0o700)
            script = """
set -euo pipefail
ax_poll_begin 30
for _ in 1 2 3; do
  if ax_snapshot "$OUTPUT"; then exit 90; fi
  [[ ! -s "$OUTPUT" ]]
done
ax_snapshot "$OUTPUT"
ax_snapshot "$OUTPUT"
"""
            result = subprocess.run(["bash","-c",helpers+"\n"+script],env={**os.environ,
                "ROOT":str(ROOT),"OUTPUT":str(output),"IDB":str(idb),"UDID":"isolated-simulator",
                "CALLS":str(calls)},capture_output=True,text=True,timeout=10)
            self.assertEqual(result.returncode,0,result.stderr)
            self.assertEqual(output.read_text(),GENUINE)
            commands=calls.read_text().splitlines()
            self.assertEqual(commands.count("disconnect isolated-simulator"),1)
            self.assertEqual(commands.count("connect isolated-simulator"),1)

    def run_offline_count_scenario(self, mode: str):
        source = HARNESS.read_text(encoding="utf-8")
        helpers = "\n".join(shell_function(source, f) for f in (
            "json_has_ax_label", "assert_offline_mutation_restart",
        ))
        script = r"""
set -euo pipefail
UDID=simulated
SESSION_COOKIE=synthetic
OFFLINE_IDEMPOTENCY_KEY=synthetic-key
OFFLINE_HOLD_ID=synthetic-hold
LAUNCHES=0
POLLS=0
SERVER_READS=0
trap 'echo "LAUNCHES=$LAUNCHES SERVER_READS=$SERVER_READS"' EXIT
xcrun() { return 0; }
launch_registered_app() { LAUNCHES=$((LAUNCHES+1)); }
sleep() { :; }
fail() { echo "$*" >&2; exit 92; }
ax_poll_begin() { POLLS=0; }
ax_poll_active() { POLLS=$((POLLS+1)); (( POLLS <= 1 )); }
ax_snapshot() {
  local output="$1" state attempts
  if [[ "$LAUNCHES" == 1 ]]; then
    state=LOCAL_PENDING
    attempts=1
    [[ "$MODE" != pending-count ]] || attempts=9
  else
    state=SERVER_CONFIRMED
    attempts=2
    [[ "$MODE" != confirmed-count ]] || attempts=9
  fi
  printf '[{"AXLabel":"offline-mutation-e2e:%s"},{"AXLabel":"offline-mutation-attempts:%s"},{"AXLabel":"offline-mutation-side-effect:checkout/synthetic"}]' "$state" "$attempts" >"$output"
}
curl() {
  SERVER_READS=$((SERVER_READS+1))
  while (($#)); do
    if [[ "$1" == -o ]]; then
      printf '%s' '{"outcome":"DUPLICATE_APPLIED","side_effect_ref":"checkout/synthetic","checkout":{"id":"synthetic"}}' >"$2"
      return 0
    fi
    shift
  done
  return 90
}
"""
        with tempfile.TemporaryDirectory() as work:
            return subprocess.run(
                ["bash", "-c", script + "\n" + helpers + "\nassert_offline_mutation_restart"],
                env={**os.environ, "MODE": mode, "EVIDENCE_DIR": work},
                capture_output=True, text=True, timeout=5, check=False,
            )

    def test_offline_checkout_requires_both_exact_attempt_counts(self):
        healthy = self.run_offline_count_scenario("healthy")
        self.assertEqual(healthy.returncode, 0, healthy.stderr)
        self.assertIn("LAUNCHES=2 SERVER_READS=1", healthy.stdout)
        for mode, launches in (("pending-count", 1), ("confirmed-count", 2)):
            with self.subTest(mode=mode):
                rejected = self.run_offline_count_scenario(mode)
                self.assertEqual(rejected.returncode, 92, rejected.stdout + rejected.stderr)
                self.assertIn(f"LAUNCHES={launches} SERVER_READS=0", rejected.stdout)
                self.assertNotIn("restart/retry: PASS", rejected.stdout)

    def test_every_native_ax_window_uses_one_collector_and_a_wall_deadline(self):
        source = HARNESS.read_text(encoding="utf-8")
        tests = source[source.index("assert_state() {"):]
        self.assertNotIn('"$IDB" ui describe-all', tests)
        self.assertEqual(tests.count('ax_poll_begin '), 18)
        self.assertEqual(tests.count('ax_poll_active || break'), 18)
        self.assertEqual(tests.count('ax_snapshot "'), 17)
        self.assertIn('if [[ "$pending_verified" != true ]]; then', tests)
        self.assertIn('[[ "$confirmed_verified" == true ]] ||', tests)
