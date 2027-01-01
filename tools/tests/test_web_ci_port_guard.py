import re
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]


class WebCiPortGuardTest(unittest.TestCase):
    def test_web_ci_port_stays_outside_linux_ephemeral_range(self):
        config = (ROOT / "apps/web/playwright.config.ts").read_text(encoding="utf-8")
        self.assertIn("const ciWebPortBase = 18000;", config)
        self.assertIn("ciWebPortBase + ciOffset", config)
        self.assertNotIn("43000 + ciOffset", config)

    def test_api_ephemeral_picker_excludes_web_port(self):
        script = (ROOT / "apps/web/scripts/start-with-api.sh").read_text(
            encoding="utf-8"
        )
        self.assertIn('APGIC_WEB_PORT="$APGIC_WEB_PORT" node', script)
        self.assertIn('const forbiddenPort = Number(process.env.APGIC_WEB_PORT || "0");', script)
        self.assertIn("if (port === forbiddenPort)", script)

    def test_postgres_browser_journeys_follow_the_owned_dependency_setup(self):
        workflow = (ROOT / ".github/workflows/ci.yml").read_text(encoding="utf-8")
        # Scope to the PostgreSQL job, not an independent web-build job.
        start = workflow.index("  postgres-invariants:\n")
        following_job = re.search(r"^  [a-z][a-z0-9-]*:\s*$", workflow[start + 1:], re.MULTILINE)
        job = workflow[start:start + 1 + following_job.start()] if following_job else workflow[start:]
        prep = job.index("      - name: Prepare AUTH-001 WEB browser proof\n")
        next_step = job.index("      - name: ", prep + 1)
        preflight = job[prep:next_step]
        self.assertIn("npm install", preflight)
        self.assertIn("playwright install chromium", preflight)
        self.assertIn("chromium.launch", preflight)
        self.assertIn("npm run build", preflight)
        enabled = list(re.finditer(r"^\s+APGIC_RUN_[A-Z0-9_]+_BROWSER:\s*['\"]?1['\"]?\s*$", job, re.MULTILINE))
        self.assertGreater(len(enabled), 0)
        for flag in enabled:
            self.assertGreater(flag.start(), next_step, flag.group().strip())


if __name__ == "__main__":
    unittest.main()
