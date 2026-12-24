from __future__ import annotations

import json
import tempfile
import unittest
import xml.etree.ElementTree as ET
from pathlib import Path

from tools.mobile_remote_config_evidence import has_complete_proof


class NativeRemoteConfigEvidenceTest(unittest.TestCase):
    def assert_snapshot(self, labels: set[str], source: str, expected: bool) -> None:
        with tempfile.TemporaryDirectory() as directory:
            root = ET.Element("hierarchy")
            for label in labels:
                ET.SubElement(root, "node", {"content-desc": label})
            path = Path(directory) / "android.xml"
            ET.ElementTree(root).write(path)
            self.assertEqual(has_complete_proof(path, "android", source), expected)

            path = Path(directory) / "ios.json"
            path.write_text(json.dumps({"children": [{"AXLabel": label} for label in labels]}))
            self.assertEqual(has_complete_proof(path, "ios", source), expected)

    def test_exact_network_and_persisted_cache_proofs(self) -> None:
        for source, reason in (
            ("NETWORK", "REMOTE_CONFIG_APPLIED"),
            ("LAST_KNOWN_SAFE", "REMOTE_CONFIG_FETCH_FAILED"),
        ):
            required = {
                "remote-config-e2e:PASS",
                f"remote-config-source:{source}",
                f"remote-config-reason:{reason}",
                "remote-config-capability:REALTIME_CONSULTATION:DISABLED",
            }
            with self.subTest(source=source):
                self.assert_snapshot(required | {"capability-state:GRANTED"}, source, True)
                for missing in required:
                    self.assert_snapshot(required - {missing}, source, False)
                for invalid in (
                    "remote-config-e2e:RUNNING",
                    "remote-config-source:FAIL_SAFE",
                    "remote-config-reason:REMOTE_CONFIG_APPLIED_PERSISTENCE_FAILED",
                    "remote-config-capability:REALTIME_CONSULTATION:ENABLED",
                    "realtime-e2e:RUNNING",
                    "realtime-e2e:FAIL",
                    "realtime-e2e:PASS",
                ):
                    self.assert_snapshot(required | {invalid}, source, False)
                self.assert_snapshot(
                    required - {"remote-config-e2e:PASS"} | {"remote-config-e2e:RUNNING"},
                    source,
                    False,
                )

    def test_redundant_native_summary_requires_exact_independent_descendants(self) -> None:
        for source, reason in (
            ("NETWORK", "REMOTE_CONFIG_APPLIED"),
            ("LAST_KNOWN_SAFE", "REMOTE_CONFIG_FETCH_FAILED"),
        ):
            required = [
                "remote-config-e2e:PASS",
                f"remote-config-source:{source}",
                f"remote-config-reason:{reason}",
                "remote-config-capability:REALTIME_CONSULTATION:DISABLED",
            ]
            aggregate = ", ".join(required)
            # Match the actual Android summary-parent structure. The iOS
            # nested accessibility representation is checked equivalently.
            def assert_group(parent: str, children: list[str], siblings: list[str], expected: bool) -> None:
                with tempfile.TemporaryDirectory() as directory:
                    root = ET.Element("hierarchy")
                    group = ET.SubElement(root, "node", {"content-desc": parent})
                    for label in children:
                        ET.SubElement(group, "node", {"content-desc": label})
                    for label in siblings:
                        ET.SubElement(root, "node", {"content-desc": label})
                    path = Path(directory) / "android.xml"
                    ET.ElementTree(root).write(path)
                    self.assertEqual(has_complete_proof(path, "android", source), expected)

                    path = Path(directory) / "ios.json"
                    path.write_text(json.dumps({"children": [
                        {"AXLabel": parent, "children": [{"AXLabel": label} for label in children]},
                        *[{"AXLabel": label} for label in siblings],
                    ]}))
                    self.assertEqual(has_complete_proof(path, "ios", source), expected)

            with self.subTest(source=source):
                assert_group(aggregate, required, [], True)
                assert_group(aggregate, list(reversed(required)), [], True)
                assert_group(aggregate, [], [], False)
                assert_group(aggregate, [], required, False)
                assert_group(aggregate, required[1:], required[:1], False)
                assert_group(aggregate, required + ["remote-config-e2e:RUNNING"], [], False)
                assert_group(aggregate, required, ["remote-config-source:FAIL_SAFE"], False)
                assert_group(aggregate + ", realtime-e2e:PASS", required, [], False)
                assert_group(aggregate.replace("PASS", "RUNNING", 1), required, [], False)
                assert_group(aggregate + ", " + required[-1], required, [], False)
                assert_group(aggregate, required, ["Other summary, realtime-e2e:RUNNING"], False)
                # A second identical aggregate elsewhere without the verified
                # subtree cannot be hidden by deduplication into a flat set.
                assert_group(aggregate, required, [aggregate], False)

    def test_native_app_remounts_resolved_accessibility_subtree(self) -> None:
        app = (Path(__file__).resolve().parents[2] / "apps/mobile/src/App.tsx").read_text()
        block = app.split("{remoteConfigRequired ? (", 1)[1].split(") : null}", 2)[0]
        self.assertIn('key={remoteConfig.status === "PASS"', block)
        self.assertIn('collapsable={false}', block)
