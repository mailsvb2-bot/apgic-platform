#!/usr/bin/env python3
"""Read one actual iOS AXBridge snapshot without an unbounded transport call."""
from __future__ import annotations

import json
import os
import signal
import subprocess
import sys
import time


def collect(timeout: float, command: list[str]) -> int:
    start = time.monotonic()
    try:
        # Keep the CLI and its foreground subprocesses in a dedicated group.
        # Killing only the parent could leave a blocked RPC child holding pipes.
        process = subprocess.Popen(
            command, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL,
            start_new_session=True,
        )
    except OSError:
        print("iOS AXBridge probe could not start", file=sys.stderr)
        return 1
    try:
        output, _ = process.communicate(timeout=timeout)
    except subprocess.TimeoutExpired:
        try:
            os.killpg(process.pid, signal.SIGKILL)
        except ProcessLookupError:
            pass
        # The pipe can also be held by a detached helper, so do not block
        # waiting for EOF. Reap only the CLI process we spawned.
        if process.stdout is not None:
            process.stdout.close()
        process.wait(timeout=2)
        print(f"iOS AXBridge probe timed out after {time.monotonic() - start:.1f}s", file=sys.stderr)
        return 124
    if process.returncode:
        print(f"iOS AXBridge probe exited with status {process.returncode}", file=sys.stderr)
        return 1
    try:
        payload = json.loads(output)
    except (UnicodeDecodeError, json.JSONDecodeError):
        print("iOS AXBridge probe returned invalid or partial JSON", file=sys.stderr)
        return 1
    if not isinstance(payload, (dict, list)) or not payload:
        print("iOS AXBridge probe returned an empty accessibility tree", file=sys.stderr)
        return 1
    # Preserve the real snapshot bytes. No label synthesis, no stale fallback.
    sys.stdout.buffer.write(output)
    return 0



def reconnect(timeout: float, idb: str, udid: str) -> int:
    """Refresh only this simulator's idb client association, never the app."""
    deadline = time.monotonic() + timeout
    for action in ("disconnect", "connect"):
        remaining = deadline - time.monotonic()
        if remaining <= 0:
            return 124
        try:
            process = subprocess.Popen(
                [idb, action, udid], stdout=subprocess.DEVNULL,
                stderr=subprocess.DEVNULL, start_new_session=True,
            )
        except OSError:
            return 1
        try:
            # Give the reconnect a chance even if the stale disconnect hangs.
            status = process.wait(timeout=remaining / 2 if action == "disconnect" else remaining)
        except subprocess.TimeoutExpired:
            try:
                os.killpg(process.pid, signal.SIGKILL)
            except ProcessLookupError:
                pass
            process.wait(timeout=2)
            status = 124
        if action == "connect":
            print(f"iOS AXBridge scoped reconnect status {status}", file=sys.stderr)
            return 0 if status == 0 else 1
    return 1


def main() -> int:
    if len(sys.argv) == 5 and sys.argv[1] == "--reconnect":
        timeout = float(sys.argv[2])
        if not 0 < timeout <= 15:
            raise ValueError("expected bounded AXBridge reconnect timeout")
        return reconnect(timeout, sys.argv[3], sys.argv[4])
    timeout = float(sys.argv[1])
    if not 0 < timeout <= 15:
        raise ValueError("expected bounded AXBridge timeout (0 < timeout <= 15 seconds)")
    return collect(timeout, [
        sys.argv[2], "ui", "describe-all", "--udid", sys.argv[3],
        "--api", "axbridge", "--json", "--nested",
    ])


if __name__ == "__main__":
    raise SystemExit(main())
