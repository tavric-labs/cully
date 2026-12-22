#!/usr/bin/env python3
"""Fail unless a PR adds at least one non-blank line to the Unreleased section of CHANGELOG.md.

Usage: check-changelog.py BASE_SHA HEAD_SHA
"""
import re
import subprocess
import sys


def git(*args):
    return subprocess.run(["git", *args], check=True, capture_output=True, text=True).stdout


def unreleased_range(text):
    start = end = None
    for n, line in enumerate(text.splitlines(), 1):
        if start is None:
            if re.match(r"##\s+Unreleased\s*$", line, re.I):
                start = n
        elif line.startswith("## "):
            end = n
            break
    if start is None:
        return None
    return start, end if end is not None else len(text.splitlines()) + 1


def added_lines(base, head):
    lines = []
    new = 0
    for line in git("diff", "-U0", f"{base}...{head}", "--", "CHANGELOG.md").splitlines():
        m = re.match(r"@@ -\d+(?:,\d+)? \+(\d+)(?:,\d+)? @@", line)
        if m:
            new = int(m.group(1))
        elif line.startswith("+") and not line.startswith("+++"):
            lines.append((new, line[1:]))
            new += 1
    return lines


def main():
    base, head = sys.argv[1:3]
    rng = unreleased_range(git("show", f"{head}:CHANGELOG.md"))
    if rng is None:
        print("::error::CHANGELOG.md has no '## Unreleased' section.")
        return 1
    start, end = rng
    hits = [n for n, text in added_lines(base, head) if start < n < end and text.strip()]
    if not hits:
        print("::error::This PR must add an entry under 'Unreleased' in CHANGELOG.md.")
        return 1
    print(f"CHANGELOG.md: {len(hits)} line(s) added under Unreleased.")
    return 0


if __name__ == "__main__":
    sys.exit(main())
