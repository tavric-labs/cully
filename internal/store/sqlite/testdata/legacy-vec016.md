# Legacy vector database fixture

`legacy-vec016.db` is synthetic test data, created from Cully commit
`0f460a2fe8fbdc7ab0ce6aee0461943891d60696`, using go-sqlite3 v0.19.0 and
asg017/sqlite-vec-go-bindings v0.1.6. It contains three work notes, inserted
through `memory.Service.Execute` with `Operation: "log"`:

| Owner | Summary | Embedding |
| --- | --- | --- |
| alice | legacy database migration | [1, 0, 0] |
| alice | legacy button colour | [0, 1, 0] |
| bob | private legacy migration | [1, 0, 0] |

The writer checkpointed the WAL and closed the store before copying the file.
The upgrade test copies it to a temporary directory and verifies existing
keyword and vector recall, owner isolation, new writes and reopening on the
new driver. It contains no user memory.
