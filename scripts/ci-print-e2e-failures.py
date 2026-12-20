#!/usr/bin/env python3
"""Print go test -json Output for failed tests (CI log helper)."""

from __future__ import annotations

import json
import sys

PATH = "e2e-gotest.jsonl"


def main() -> int:
    failed: set[tuple[object, object]] = set()
    events: list[dict] = []
    try:
        fh = open(PATH, encoding="utf-8")
    except OSError as err:
        print(f"ci-print-e2e-failures: {err}", file=sys.stderr)
        return 1
    with fh:
        for raw in fh:
            line = raw.strip()
            if not line:
                continue
            try:
                ev = json.loads(line)
            except json.JSONDecodeError:
                continue
            events.append(ev)
            if ev.get("Action") == "fail" and ev.get("Test"):
                failed.add((ev.get("Package"), ev.get("Test")))

    for ev in events:
        if (ev.get("Package"), ev.get("Test")) not in failed:
            continue
        if ev.get("Action") == "output":
            sys.stdout.write(ev.get("Output") or "")
        elif ev.get("Action") == "fail":
            print(f"--- FAIL: {ev.get('Package')}/{ev.get('Test')} ---")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
