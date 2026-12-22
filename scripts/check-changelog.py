#!/usr/bin/env python3
"""Require a new Unreleased entry, or a complete promotion into a new release.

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


def release_promotion(before, after):
    """Allow emptying Unreleased only when every note moves to a newer version.

    Existing release history must remain byte-for-byte unchanged. Additional
    notes in the new release are allowed, but pending notes cannot be dropped
    or rewritten by this exception.
    """
    old, new = unreleased_range(before), unreleased_range(after)
    if old is None or new is None:
        return False
    old_lines, new_lines = before.splitlines(), after.splitlines()
    pending = [line for line in old_lines[old[0]:old[1] - 1] if line.strip()]
    if not pending or any(line.strip() for line in new_lines[new[0]:new[1] - 1]):
        return False
    if new[1] > len(new_lines):
        return False
    heading = re.fullmatch(r"## (\d+)\.(\d+)\.(\d+)", new_lines[new[1] - 1])
    if heading is None:
        return False
    version = tuple(map(int, heading.groups()))
    previous = [tuple(map(int, match.groups())) for line in old_lines
                if (match := re.fullmatch(r"## (\d+)\.(\d+)\.(\d+)", line))]
    if previous and version <= max(previous):
        return False
    end = next((n for n in range(new[1], len(new_lines))
                if new_lines[n].startswith("## ")), len(new_lines))
    if new_lines[end:] != old_lines[old[1] - 1:]:
        return False
    promoted = iter(new_lines[new[1]:end])
    return all(any(line == note for line in promoted) for note in pending)


def main():
    base, head = sys.argv[1:3]
    after = git("show", f"{head}:CHANGELOG.md")
    rng = unreleased_range(after)
    if rng is None:
        print("::error::CHANGELOG.md has no '## Unreleased' section.")
        return 1
    start, end = rng
    hits = [n for n, text in added_lines(base, head) if start < n < end and text.strip()]
    if not hits:
        before = git("show", f"{base}:CHANGELOG.md")
        if release_promotion(before, after):
            print("CHANGELOG.md: all Unreleased notes promoted to a new release.")
            return 0
        print("::error::This PR must add an entry under 'Unreleased' in CHANGELOG.md.")
        return 1
    print(f"CHANGELOG.md: {len(hits)} line(s) added under Unreleased.")
    return 0


if __name__ == "__main__":
    sys.exit(main())
