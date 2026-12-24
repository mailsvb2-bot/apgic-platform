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


def has_complete_proof(path: Path, platform: str, expected_source: str) -> bool:
    reasons = {
        "NETWORK": "REMOTE_CONFIG_APPLIED",
        "LAST_KNOWN_SAFE": "REMOTE_CONFIG_FETCH_FAILED",
    }
    if expected_source not in reasons:
        return False

    try:
        if platform == "android":
            labels = {
                node.attrib.get("content-desc", "")
                for node in ET.parse(path).getroot().iter("node")
            }
        elif platform == "ios":
            labels = set(ax_labels(json.loads(path.read_text(encoding="utf-8"))))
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
    observed = {
        label for label in labels if label.startswith("remote-config-")
    }
    return observed == required and not any(
        label.startswith("realtime-e2e:") for label in labels
    )


if __name__ == "__main__":
    if len(sys.argv) != 4:
        raise SystemExit(2)
    _, platform, expected_source, filename = sys.argv
    raise SystemExit(0 if has_complete_proof(Path(filename), platform, expected_source) else 1)
