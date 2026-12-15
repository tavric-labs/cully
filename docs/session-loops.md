# Session loop detection

The session scanners (Claude, Codex and Cursor) share one loop window, `uiLoopWindow` in
`internal/cully/ui_loopwindow.go`.

Each tool call becomes a fingerprint of `(tool, hash of whitespace-normalized arguments, outcome)`.
The outcome is `ok`, `fail` or `pending` (Cursor transcripts carry no results, so its calls stay pending).
The window keeps the last 32 fingerprints and finds two shapes of loop at its tail:

- **repeat**: the same fingerprint again and again. The count is the number of calls.
- **alternate**: two different fingerprints taking turns (A,B,A,B,A,B). The count is the number of full cycles.

Because the outcome is part of the fingerprint, a normal edit-test cycle (different edits, a test that
fails and then passes) is not a loop. Counts saturate at the window size.

The advisory names the loop by label, for example `Read#1a2b3c / Grep#4d5e6f`, and the count. Labels hold tool
names and a short argument hash, never the arguments themselves.

## Constants

| Constant | Value | Meaning |
| --- | --- | --- |
| `uiLoopWindowSize` | 32 | Calls kept in the window |
| `uiLoopWarn` | 3 | Loop count that lowers the health score a little |
| `uiLoopStuck` | 8 | Loop count that marks the session stuck and lowers the score more |
| `uiLoopFailStuck` | 3 | Times one identical call may fail before the session is stuck |
| `uiLoopAltMinCycles` | 3 | Full A,B cycles needed before an alternation counts |

## Stored data

`maxRepeat` keeps its meaning as the biggest loop count. `loopKind` and `loopLabel` are new, optional fields;
older entries without them still decode and read as a plain repeat. `uiFactsVersion` was raised to 7 so indexed
sessions are counted again.
