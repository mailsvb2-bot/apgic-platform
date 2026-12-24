"""Validate one complete native accessibility observation of a remote kill switch."""

from __future__ import annotations

import json
import sys
import xml.etree.ElementTree as ET
from pathlib import Path
from typing import Iterator


def ax_labels(value: object) -> Iterator[str]:
    if isinstance(value, dict):
        label = value.get("AXLabel")
        if isinstance(label, str):
            yield label
        for child in value.values():
            yield from ax_labels(child)
    elif isinstance(value, list):
        for child in value:
            yield from ax_labels(child)


def ax_observations(value: object) -> Iterator[tuple[str, set[str]]]:
    """Keep summary labels tied to their descendants, not a flat global set."""
    if isinstance(value, dict):
        label = value.get("AXLabel")
        if isinstance(label, str):
            descendants = {
                item for key, child in value.items() if key != "AXLabel"
                for item in ax_labels(child)
            }
            yield label, descendants
        for child in value.values():
            yield from ax_observations(child)
    elif isinstance(value, list):
        for child in value:
            yield from ax_observations(child)


def android_observations(root: ET.Element) -> Iterator[tuple[str, set[str]]]:
    for node in root.iter("node"):
        yield node.attrib.get("content-desc", ""), {
            child.attrib.get("content-desc", "")
            for child in node.iter("node") if child is not node
        }


def has_complete_proof(path: Path, platform: str, expected_source: str) -> bool:
    reasons = {
        "NETWORK": "REMOTE_CONFIG_APPLIED",
        "LAST_KNOWN_SAFE": "REMOTE_CONFIG_FETCH_FAILED",
    }
    if expected_source not in reasons:
        return False

    try:
        if platform == "android":
            observations = android_observations(ET.parse(path).getroot())
        elif platform == "ios":
            observations = ax_observations(json.loads(path.read_text(encoding="utf-8")))
        else:
            return False
    except (OSError, ValueError, ET.ParseError):
        return False

    # A stale RUNNING label alongside resolved detail labels is not proof.
    # Require the exact complete set and reject conflicting source/status/reason.
    # The kill switch must prevent the realtime path, including any running
    # or failed invocation, not merely prevent the eventual PASS label.
    required = {
        "remote-config-e2e:PASS",
        f"remote-config-source:{expected_source}",
        f"remote-config-reason:{reasons[expected_source]}",
        "remote-config-capability:REALTIME_CONSULTATION:DISABLED",
    }
    observed: set[str] = set()
    for label, descendants in observations:
        if label in required:
            observed.add(label)
            continue

        # Android exposes accessibilityRole="summary" as a comma-separated
        # content-desc in addition to the actual child TextViews. Accept it
        # only as redundant evidence: exactly four expected tokens and those
        # four distinct labels are independently present beneath this node.
        # An aggregate by itself, conflicting or duplicated tokens, and
        # unrelated summary labels containing a realtime invocation are not
        # evidence and must fail closed.
        parts = label.split(", ")
        if any(part.startswith(("remote-config-", "realtime-e2e:")) for part in parts):
            if len(parts) != len(required) or set(parts) != required or not required <= descendants:
                return False
    return observed == required


if __name__ == "__main__":
    if len(sys.argv) != 4:
        raise SystemExit(2)
    _, platform, expected_source, filename = sys.argv
    raise SystemExit(0 if has_complete_proof(Path(filename), platform, expected_source) else 1)
