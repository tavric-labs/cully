# Local website benchmarks

Measured on 2026-12-22, Apple M4 Pro, macOS, Go 1.27.5, darwin/arm64, at source
[`97e8471e8465d54958cdd62fc63bee8c86d74828`](https://github.com/tavric-labs/cully/commit/97e8471e8465d54958cdd62fc63bee8c86d74828).
The only uncommitted changes at measurement were executable file modes on three scripts.

```sh
bash scripts/bench-web.sh samples > samples.txt
go run golang.org/x/perf/cmd/benchstat@v0.0.0-20261209194708-331cfee220ce samples.txt
```

The script builds `dist/site`, then runs all benchmarks with `-benchmem
-benchtime=100x -cpu=1,4,8 -count=10`. See [raw samples](Audit169.txt) and the
[benchstat summary](Audit169Benchstat.txt) for medians, allocation counts and
uncertainty. These are a reproducible baseline, not a before/after performance claim.
Several confidence intervals are wide; this shared laptop run does not establish a
speedup or a production capacity estimate.

Read benchmarks create a fresh request and recorder for every operation and check
every response status. Parallel read benchmarks use `RunParallel`, so CPU settings
control the available workers. Serial benchmarks remain serial at each CPU setting.

Write benchmarks measure the **complete isolated request lifecycle**, including
server/data-directory creation, request handling, response checks and cleanup. They
use `b.Loop` without per-operation timer toggling and report `request-bytes/op` as
metadata, not transfer throughput. Their values are not comparable with the old
handler-only write measurements. Each operation has fresh limiter and storage state.
Profile import uses a fixed local HTTP transport fixture; no external profile is fetched.

`bash scripts/bench-web.sh smoke` runs every benchmark once in CI and fails on an
unexpected response. Missing built assets fail instead of silently benchmarking the
unbuilt source page.
