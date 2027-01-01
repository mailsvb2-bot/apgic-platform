from __future__ import annotations

import importlib.util
import os
import stat
import subprocess
import tempfile
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
SPEC = importlib.util.spec_from_file_location(
    "staging_update_guard",
    ROOT / "tools/staging_update_guard.py",
)
guard = importlib.util.module_from_spec(SPEC)
assert SPEC.loader is not None
SPEC.loader.exec_module(guard)


class StagingUpdateGuardTest(unittest.TestCase):
    def run_guard_with(self, text: str) -> None:
        original = guard.SCRIPT
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / "update-staging.sh"
            path.write_text(text, encoding="utf-8")
            guard.SCRIPT = path
            try:
                guard.main()
            finally:
                guard.SCRIPT = original

    def test_current_updater_contract_passes(self) -> None:
        text = (ROOT / "deploy/staging/update-staging.sh").read_text(encoding="utf-8")
        self.run_guard_with(text)

    def test_rejects_missing_ledger_bootstrap_backup_condition(self) -> None:
        text = (ROOT / "deploy/staging/update-staging.sh").read_text(encoding="utf-8")
        broken = text.replace(
            'if [[ "$ledger_exists" != "t" ]] || (("${#new_migrations[@]}" > 0)); then',
            'if (("${#new_migrations[@]}" > 0)); then',
        )
        self.assertNotEqual(text, broken)
        with self.assertRaises(SystemExit):
            self.run_guard_with(broken)

    def test_rejects_missing_target_environment_preflight(self) -> None:
        text = (ROOT / "deploy/staging/update-staging.sh").read_text(encoding="utf-8")
        broken = text.replace(
            'echo "target deployment requires missing environment key: $target_key" >&2',
            'echo "missing key" >&2',
        )
        self.assertNotEqual(text, broken)
        with self.assertRaises(SystemExit):
            self.run_guard_with(broken)

    def test_rejects_missing_target_updater_reexec(self) -> None:
        text = (ROOT / "deploy/staging/update-staging.sh").read_text(encoding="utf-8")
        broken = text.replace(
            'APGIC_UPDATE_REEXEC=1 exec bash "$REPO_ROOT/deploy/staging/update-staging.sh" "$TARGET_SHA"',
            'echo "skip target updater"',
        )
        self.assertNotEqual(text, broken)
        with self.assertRaises(SystemExit):
            self.run_guard_with(broken)

    def test_rejects_backup_after_ledger_reconcile(self) -> None:
        text = (ROOT / "deploy/staging/update-staging.sh").read_text(encoding="utf-8")
        start = text.index('if [[ "$backup_required" == "true" ]]')
        end = text.index('echo "=== Reconcile migration ledger ==="')
        backup_block = text[start:end]
        broken = text[:start] + text[end:] + "\n" + backup_block
        with self.assertRaises(SystemExit):
            self.run_guard_with(broken)

    def test_build_permissions_are_independent_of_restrictive_operator_umask(self) -> None:
        text = (ROOT / "deploy/staging/update-staging.sh").read_text(encoding="utf-8")
        start = text.index("# Runtime artifacts are consumed by DynamicUser")
        end = text.index('echo "=== Reconcile staging maintenance units ==="')
        build_only = text[start:end]
        with tempfile.TemporaryDirectory() as work:
            repo, commands = Path(work) / "repo", Path(work) / "commands"
            (repo / "backend/bin").mkdir(parents=True)
            (repo / "backend/bin").chmod(0o700)
            (repo / "apps/web/.next/server").mkdir(parents=True)
            (repo / "apps/web/.next/server").chmod(0o700)
            stale = repo / "apps/web/.next/server/stale.js"
            stale.write_text("old", encoding="utf-8")
            stale.chmod(0o600)
            commands.mkdir()
            for name, program in {
                "go": '#!/bin/sh\nset -eu\n[ "$1" = build ] && [ "$2" = -o ]\nprintf binary > "$3"\nchmod u+x "$3"\n',
                "npm": '#!/bin/sh\nset -eu\nif [ "$1" = run ]; then mkdir -p .next/server; printf build > .next/BUILD_ID; printf js > .next/server/app.js; fi\n',
                "git": '#!/bin/sh\n[ "$1" = restore ]\n',
            }.items():
                path = commands / name
                path.write_text(program, encoding="utf-8")
                path.chmod(0o755)
            environment = {**os.environ, "REPO_ROOT": str(repo), "PATH": str(commands) + os.pathsep + os.environ["PATH"]}
            output = subprocess.run(["bash", "-c", "set -eu; umask 077;\n" + build_only + "\numask"],
                                    env=environment, check=True, capture_output=True, text=True).stdout
            self.assertEqual(output.splitlines()[-1], "0077")
            for name in ("apgic-api", "apgic-event-gateway", "apgic-outbox-worker", "apgic-finance-worker"):
                self.assertEqual(stat.S_IMODE((repo / "backend/bin" / name).stat().st_mode), 0o755)
            for name in ("apgic-finance-mfa-admin", "apgic-specialist-moderator-admin"):
                self.assertEqual(stat.S_IMODE((repo / "backend/bin" / name).stat().st_mode), 0o700)
            self.assertEqual(stat.S_IMODE((repo / "backend/bin").stat().st_mode), 0o755)
            self.assertEqual(stat.S_IMODE((repo / "apps/web/.next/server").stat().st_mode), 0o755)
            for path in (stale, repo / "apps/web/.next/BUILD_ID", repo / "apps/web/.next/server/app.js"):
                self.assertEqual(stat.S_IMODE(path.stat().st_mode), 0o644)

    def test_same_target_requires_clean_checkout_and_live_watchdog(self) -> None:
        text = (ROOT / "deploy/staging/update-staging.sh").read_text(encoding="utf-8")
        start = text.index('if [[ "$CURRENT_SHA" == "$TARGET_SHA" ]]')
        end = text.index("mapfile -t migration_changes", start)
        same_target = text[start:end]
        with tempfile.TemporaryDirectory() as work:
            repo = Path(work) / "repo"
            scripts = repo / "deploy/staging"
            scripts.mkdir(parents=True)
            subprocess.run(["git", "init", "-q", str(repo)], check=True)
            subprocess.run(["git", "-C", str(repo), "-c", "user.name=Test",
                            "-c", "user.email=test@example.invalid", "commit",
                            "--allow-empty", "-qm", "staging candidate"], check=True)
            watchdog = scripts / "check-staging-runtime.sh"
            watchdog.write_text('#!/bin/bash\nset -eu\necho WATCHDOG_CALLED\nexit "$WATCHDOG_RC"\n', encoding="utf-8")
            subprocess.run(["git", "-C", str(repo), "add", "deploy/staging/check-staging-runtime.sh"], check=True)
            subprocess.run(["git", "-C", str(repo), "-c", "user.name=Test",
                            "-c", "user.email=test@example.invalid", "commit", "-qm", "watchdog"], check=True)
            target = subprocess.check_output(["git", "-C", str(repo), "rev-parse", "HEAD"], text=True).strip()
            base_env = {**os.environ, "REPO_ROOT": str(repo), "SCRIPT_DIR": str(scripts),
                        "ENV_FILE": str(repo / "staging.env"), "CURRENT_SHA": target,
                        "TARGET_SHA": target, "WATCHDOG_RC": "0"}
            def run(**overrides):
                return subprocess.run(["bash", "-c", "set -euo pipefail;\n" + same_target],
                                      cwd=repo, env={**base_env, **overrides},
                                      capture_output=True, text=True)
            healthy = run()
            self.assertEqual(healthy.returncode, 0, healthy.stderr)
            self.assertIn("WATCHDOG_CALLED", healthy.stdout)
            unhealthy = run(WATCHDOG_RC="1")
            self.assertNotEqual(unhealthy.returncode, 0)
            self.assertIn("WATCHDOG_CALLED", unhealthy.stdout)
            self.assertNotIn("already runs target", unhealthy.stdout)
            foreign = run(CURRENT_SHA="a" * 40, TARGET_SHA="a" * 40)
            self.assertNotEqual(foreign.returncode, 0)
            self.assertNotIn("WATCHDOG_CALLED", foreign.stdout)
            watchdog.write_text("changed", encoding="utf-8")
            dirty = run()
            self.assertNotEqual(dirty.returncode, 0)
            self.assertNotIn("WATCHDOG_CALLED", dirty.stdout)

    def test_guard_rejects_build_without_dedicated_artifact_umask(self) -> None:
        text = (ROOT / "deploy/staging/update-staging.sh").read_text(encoding="utf-8")
        with self.assertRaises(SystemExit):
            self.run_guard_with(text.replace("umask 022", "umask 077"))


if __name__ == "__main__":
    unittest.main()
