CREATE TABLE IF NOT EXISTS meta (key TEXT PRIMARY KEY, value TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS entries (
  id TEXT PRIMARY KEY,
  owner TEXT NOT NULL,
  session_ref TEXT,
  agent_session_id TEXT,
  entry_type TEXT NOT NULL,
  summary TEXT NOT NULL,
  approach TEXT, outcome TEXT, issue TEXT, learning TEXT, next_steps TEXT,
  assistant TEXT NOT NULL,
  occurred_at TEXT NOT NULL,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS entries_owner_time ON entries(owner, occurred_at DESC);
CREATE INDEX IF NOT EXISTS entries_owner_session ON entries(owner, session_ref);
CREATE VIRTUAL TABLE IF NOT EXISTS entries_fts USING fts5(summary, approach, outcome, issue, learning, next_steps, content='entries', content_rowid='rowid');
CREATE TRIGGER IF NOT EXISTS entries_ai AFTER INSERT ON entries BEGIN
  INSERT INTO entries_fts(rowid, summary, approach, outcome, issue, learning, next_steps) VALUES (new.rowid, new.summary, new.approach, new.outcome, new.issue, new.learning, new.next_steps);
END;
CREATE TRIGGER IF NOT EXISTS entries_ad AFTER DELETE ON entries BEGIN
  INSERT INTO entries_fts(entries_fts, rowid, summary, approach, outcome, issue, learning, next_steps) VALUES ('delete', old.rowid, old.summary, old.approach, old.outcome, old.issue, old.learning, old.next_steps);
END;
CREATE TRIGGER IF NOT EXISTS entries_au AFTER UPDATE ON entries BEGIN
  INSERT INTO entries_fts(entries_fts, rowid, summary, approach, outcome, issue, learning, next_steps) VALUES ('delete', old.rowid, old.summary, old.approach, old.outcome, old.issue, old.learning, old.next_steps);
  INSERT INTO entries_fts(rowid, summary, approach, outcome, issue, learning, next_steps) VALUES (new.rowid, new.summary, new.approach, new.outcome, new.issue, new.learning, new.next_steps);
END;
CREATE TABLE IF NOT EXISTS sessions (
  owner TEXT NOT NULL,
  session_ref TEXT NOT NULL,
  agent_session_id TEXT,
  assistant TEXT NOT NULL,
  branch TEXT,
  task_id TEXT,
  started_at TEXT NOT NULL,
  last_seen_at TEXT NOT NULL,
  PRIMARY KEY (owner, session_ref)
);
CREATE TABLE IF NOT EXISTS agents (
  owner TEXT NOT NULL,
  agent_id TEXT NOT NULL,
  name TEXT NOT NULL,
  scope TEXT NOT NULL,
  approved INTEGER NOT NULL,
  definition TEXT NOT NULL,
  notes TEXT NOT NULL DEFAULT '',
  updated_at TEXT NOT NULL,
  PRIMARY KEY (owner, agent_id)
);
CREATE UNIQUE INDEX IF NOT EXISTS agents_owner_name ON agents(owner, lower(name));
