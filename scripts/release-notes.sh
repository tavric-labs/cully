#!/usr/bin/env bash
# Print the CHANGELOG.md section for a release tag (v1.2.3 -> "## 1.2.3").
# Exits non-zero when the section is missing or empty.
set -euo pipefail
tag="${1:?usage: release-notes.sh vX.Y.Z [CHANGELOG.md]}"
file="${2:-CHANGELOG.md}"
version="${tag#v}"
body="$(awk -v v="$version" '
  $0 ~ "^## " { if (on) exit; on = ($2 == v); next }
  on { print }
' "$file")"
if [ -z "$(printf '%s' "$body" | tr -d '[:space:]')" ]; then
  echo "CHANGELOG.md has no non-empty '## $version' section" >&2
  exit 1
fi
printf '%s\n' "$body"
