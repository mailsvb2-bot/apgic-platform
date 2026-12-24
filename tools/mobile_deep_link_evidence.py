"""Require a consistent Android/iOS native deep-link success observation."""
from __future__ import annotations

import json
import sys
import xml.etree.ElementTree as ET
from datetime import datetime, timezone
from pathlib import Path

# Reuse the established structured native observation extractor. Do not treat
# substring matches, a screenshot, or an aggregate label alone as proof.
if __package__:
    from .mobile_remote_config_evidence import android_observations, ax_observations
else:
    from mobile_remote_config_evidence import android_observations, ax_observations



def fresh_issued_deep_link(path: Path, now: datetime | None = None) -> str | None:
    """Verify enough remaining lifetime to launch the native journey.

    Never accept a cached/expired issue response or replace the canonical
    server lifetime; the subsequent actual native resolution remains mandatory.
    """
    try:
        payload = json.loads(path.read_text(encoding="utf-8"))
        url = payload["universal_url"]
        token = payload["token"]
        expiry = datetime.fromisoformat(payload["expires_at"].replace("Z", "+00:00"))
        if expiry.tzinfo is None:
            return None
        remaining = (expiry - (now or datetime.now(timezone.utc))).total_seconds()
        if (not isinstance(token, str) or not token.startswith("v1.")
                or url != "https://apgic.ru/l/" + token
                or not 60 < remaining <= 905):
            return None
        return url
    except (OSError, ValueError, TypeError, KeyError, AttributeError):
        return None


def has_complete_deep_link_proof(path: Path, platform: str, expected_target: str) -> bool:
    if not expected_target.startswith("/"):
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

    required = {"deep-link-state:OPEN", f"deep-link-target:{expected_target}"}
    observed: set[str] = set()
    for label, descendants in observations:
        if label in required:
            observed.add(label)
            continue
        parts = label.split(", ")
        if any(part.startswith(("deep-link-state:", "deep-link-target:", "deep-link-fallback:")) for part in parts):
            # For grouped native summary labels both underlying Text labels
            # must independently exist below the group. Reject any conflicting
            # state/target, including OPEN beside stale RESOLVING.
            if len(parts) != len(required) or set(parts) != required or not required <= descendants:
                return False
    return observed == required


if __name__ == "__main__":
    if len(sys.argv) == 3 and sys.argv[1] == "issued":
        url = fresh_issued_deep_link(Path(sys.argv[2]))
        if url is None:
            raise SystemExit("fresh canonical deep-link fixture has insufficient or invalid remaining lifetime")
        print(url)
        raise SystemExit(0)
    if len(sys.argv) != 4:
        raise SystemExit(2)
    _, platform, expected_target, filename = sys.argv
    raise SystemExit(0 if has_complete_deep_link_proof(Path(filename), platform, expected_target) else 1)
