#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
node site/build.mjs
case "${1:-samples}" in
  smoke) go test ./internal/website/benchmarks -run '^$' -bench . -benchtime=1x -count=1 ;;
  samples)
    # Save stdout to a file, then use benchstat on two comparable runs.
    git rev-parse HEAD
    git diff --stat
    go version
    go test ./internal/website/benchmarks -run '^$' -bench . -benchmem -benchtime=100x -cpu=1,4,8 -count=10
    ;;
  *) echo 'usage: scripts/bench-web.sh [smoke|samples]' >&2; exit 2 ;;
esac
