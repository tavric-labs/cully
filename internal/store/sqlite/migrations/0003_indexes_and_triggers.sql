-- Indexes for the queries that scanned the table (browse, unembedded, forget by project or agent session, recent
-- by project or session), and a full-text trigger that fires only when searchable text changes, so toggling a lock
-- or status no longer deletes and re-inserts the record's index row.
CREATE INDEX IF NOT EXISTS entries_owner_updated ON entries(owner, updated_at DESC);
CREATE INDEX IF NOT EXISTS entries_owner_project ON entries(owner, project);
CREATE INDEX IF NOT EXISTS entries_owner_agent_session ON entries(owner, agent_session_id);
DROP TRIGGER IF EXISTS entries_au;
CREATE TRIGGER entries_au AFTER UPDATE OF summary, approach, outcome, issue, learning, next_steps ON entries BEGIN
  INSERT INTO entries_fts(entries_fts, rowid, summary, approach, outcome, issue, learning, next_steps) VALUES ('delete', old.rowid, old.summary, old.approach, old.outcome, old.issue, old.learning, old.next_steps);
  INSERT INTO entries_fts(rowid, summary, approach, outcome, issue, learning, next_steps) VALUES (new.rowid, new.summary, new.approach, new.outcome, new.issue, new.learning, new.next_steps);
END;
