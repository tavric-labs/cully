# Local website HTTP load samples

Measured on 2026-12-22, Apple M4 Pro, macOS darwin/arm64, using source
[`97e8471e8465d54958cdd62fc63bee8c86d74828`](https://github.com/tavric-labs/cully/commit/97e8471e8465d54958cdd62fc63bee8c86d74828).
ApacheBench: **2.3, revision 1923142** (`ab -V`). See the [complete raw report](Audit169HTTP.txt).

The production `cmd/cully-web` binary served built `dist/site` with an empty temporary
data directory on loopback. Both routes returned HTTP 200 before measurement. Each
of three sequential samples per route completed 10,000 requests at concurrency 32,
with zero failed requests and no non-2xx responses.

| Route | Requests/sec, three samples | Failed requests |
| --- | --- | --- |
| / | 21404.16, 20410.04, 21351.37 | 0 |
| /install.sh | 23538.72, 23751.11, 23533.51 | 0 |

Reproduce with an unused loopback port and disposable data directory:

```sh
node site/build.mjs
go build -o /tmp/cully-web ./cmd/cully-web
ab -V
CULLY_WEB_SITE_DIR="$PWD/dist/site" CULLY_WEB_DATA_DIR=/tmp/cully-web-load-data \
  CULLY_WEB_LISTEN=127.0.0.1:18089 /tmp/cully-web
# In another terminal, verify both routes return 200, then repeat each three times:
ab -n 10000 -c 32 http://127.0.0.1:18089/
ab -n 10000 -c 32 http://127.0.0.1:18089/install.sh
```

These loopback laptop samples include HTTP transport, unlike the in-process handler
benchmarks. They do not model WAN latency, production hardware, simultaneous writes
or external services, and do not establish a portable capacity guarantee. Older
samples whose exact revision and tool version were not recorded are superseded.
