from __future__ import annotations

import json
import tempfile
import unittest
import xml.etree.ElementTree as ET
from datetime import datetime, timedelta, timezone
from pathlib import Path

from tools.mobile_deep_link_evidence import fresh_issued_deep_link, has_complete_deep_link_proof

TARGET = "/specialists/e2e-specialist"
STATE = "deep-link-state:OPEN"
PATH = "deep-link-target:" + TARGET


class NativeDeepLinkEvidenceTest(unittest.TestCase):
    def assert_group(self, parent: str, children: list[str], siblings: list[str], expected: bool) -> None:
        with tempfile.TemporaryDirectory() as directory:
            root = ET.Element("hierarchy")
            group = ET.SubElement(root, "node", {"content-desc": parent})
            for label in children:
                ET.SubElement(group, "node", {"content-desc": label})
            for label in siblings:
                ET.SubElement(root, "node", {"content-desc": label})
            path = Path(directory) / "android.xml"
            ET.ElementTree(root).write(path)
            self.assertEqual(has_complete_deep_link_proof(path, "android", TARGET), expected)

            path = Path(directory) / "ios.json"
            path.write_text(json.dumps({"children": [
                {"AXLabel": parent, "children": [{"AXLabel": label} for label in children]},
                *[{"AXLabel": label} for label in siblings],
            ]}))
            self.assertEqual(has_complete_deep_link_proof(path, "ios", TARGET), expected)

    def test_exact_native_failure_snapshot_is_not_success(self) -> None:
        # Observed in Android main CI 51522499285: a stale resolving Text
        # and a resolved target sibling, despite the mutually exclusive JS state.
        self.assert_group("", ["deep-link-state:RESOLVING", PATH], ["!, Open debugger to view warnings."], False)
        self.assert_group("", [STATE, PATH], ["deep-link-state:RESOLVING"], False)
        self.assert_group("", [STATE, PATH], ["deep-link-target:/specialists/other"], False)
        self.assert_group("", [STATE], [], False)
        self.assert_group("", [PATH], [], False)
        self.assert_group("", [STATE, PATH], [], True)
        self.assert_group("", [PATH, STATE], ["capability-state:GRANTED"], True)

    def test_nested_summary_cannot_manufacture_link_success(self) -> None:
        aggregate = f"{STATE}, {PATH}"
        self.assert_group(aggregate, [STATE, PATH], [], True)
        self.assert_group(aggregate, [], [], False)
        self.assert_group(aggregate, [], [STATE, PATH], False)
        self.assert_group(aggregate, [STATE, PATH], ["deep-link-state:FAIL"], False)
        self.assert_group(aggregate, [STATE, PATH], ["deep-link-fallback:https://apgic.ru/old"], False)

    def test_issued_fixture_requires_bound_canonical_url_and_useful_lifetime(self) -> None:
        now = datetime(2026, 12, 24, 8, 0, tzinfo=timezone.utc)
        token = "v1.fixture.signature"
        url = "https://apgic.ru/l/" + token
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / "issued.json"
            for seconds, expected in ((-1, None), (0, None), (60, None), (61, url), (900, url), (906, None)):
                with self.subTest(seconds=seconds):
                    path.write_text(json.dumps({
                        "token": token, "universal_url": url,
                        "expires_at": (now + timedelta(seconds=seconds)).isoformat(),
                    }))
                    self.assertEqual(fresh_issued_deep_link(path, now), expected)
            for payload in (
                {"token": token, "universal_url": "https://other.invalid/l/" + token,
                 "expires_at": (now + timedelta(minutes=15)).isoformat()},
                {"token": token + "other", "universal_url": url,
                 "expires_at": (now + timedelta(minutes=15)).isoformat()},
                {"token": token, "universal_url": url},
                {"token": token, "universal_url": url, "expires_at": "2026-12-24T08:15:00"},
                {"token": token, "universal_url": url, "expires_at": "broken"},
            ):
                path.write_text(json.dumps(payload))
                self.assertIsNone(fresh_issued_deep_link(path, now))
        self.assertIsNone(fresh_issued_deep_link(Path("/nonexistent/issued.json"), now))

    def test_native_app_remounts_entire_deep_link_generation(self) -> None:
        app = (Path(__file__).resolve().parents[2] / "apps/mobile/src/App.tsx").read_text()
        block = app.split("{deepLinkSummary !== null ? (", 1)[1].split("{notificationE2E.status", 1)[0]
        self.assertIn("key={deepLinkSummary.key}", block)
        self.assertIn("collapsable={false}", block)
        self.assertIn("accessibilityLabel={deepLinkSummary.label}", block)
        self.assertIn("accessibilityLabel={deepLinkSummary.detail.label}", block)
        for surface in ("android", "ios"):
            script = (Path(__file__).resolve().parents[2] / f"tools/mobile_{surface}_capability_e2e.sh").read_text()
            block = script.split("assert_deep_link_runtime() {", 1)[1].split("\n}\n", 1)[0]
            issuer = script.split("issue_deep_link() {", 1)[1].split("\n}\n", 1)[0]
            self.assertIn('mobile_deep_link_evidence.py" issued "$output"', issuer)
            self.assertIn('|| fail "deep-link issue did not return a fresh canonical signed lifetime"', issuer)
            self.assertIn(f'mobile_deep_link_evidence.py" {surface}', block)
            self.assertIn("deep-link-state:OPEN", block)
            self.assertIn("deep-link-target:", block)
