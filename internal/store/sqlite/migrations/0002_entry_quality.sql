-- Entry quality: a stable key for capture, a kind, area and project, a status, provenance, a revision counter
-- and a lock. Every column is optional or defaulted, so records written before this step stay valid; the Go
-- backfill that follows sets kind, rev and text_hash and writes revision 1 of each record.
ALTER TABLE entries ADD COLUMN dedupe_key TEXT;
ALTER TABLE entries ADD COLUMN kind TEXT NOT NULL DEFAULT 'note' CHECK (kind IN ('note','reference','howto','gotcha','preference','decision','gap'));
ALTER TABLE entries ADD COLUMN area TEXT;
ALTER TABLE entries ADD COLUMN project TEXT;
ALTER TABLE entries ADD COLUMN status TEXT NOT NULL DEFAULT 'active' CHECK (status IN ('active','superseded','open','closed'));
ALTER TABLE entries ADD COLUMN confidence REAL CHECK (confidence IS NULL OR (confidence >= 0 AND confidence <= 1));
ALTER TABLE entries ADD COLUMN source TEXT CHECK (source IS NULL OR source IN ('session','code','user','agent'));
ALTER TABLE entries ADD COLUMN verified_at TEXT;
ALTER TABLE entries ADD COLUMN supersedes_id TEXT;
ALTER TABLE entries ADD COLUMN superseded_by TEXT;
ALTER TABLE entries ADD COLUMN rev INTEGER NOT NULL DEFAULT 1;
ALTER TABLE entries ADD COLUMN text_hash TEXT;
ALTER TABLE entries ADD COLUMN goal TEXT;
ALTER TABLE entries ADD COLUMN locked INTEGER NOT NULL DEFAULT 0 CHECK (locked IN (0,1));
ALTER TABLE entries ADD COLUMN synced_rev INTEGER NOT NULL DEFAULT 0;

-- One active record per owner and key.
CREATE UNIQUE INDEX IF NOT EXISTS entries_owner_key ON entries(owner, dedupe_key) WHERE dedupe_key IS NOT NULL AND status = 'active';
CREATE INDEX IF NOT EXISTS entries_owner_kind ON entries(owner, kind, status);

-- Every saved version of a record's text.
CREATE TABLE IF NOT EXISTS entry_revisions (
  entry_id TEXT NOT NULL REFERENCES entries(id) ON DELETE CASCADE,
  rev INTEGER NOT NULL,
  summary TEXT NOT NULL,
  approach TEXT, outcome TEXT, issue TEXT, learning TEXT, next_steps TEXT,
  text_hash TEXT NOT NULL,
  source TEXT,
  created_at TEXT NOT NULL,
  PRIMARY KEY (entry_id, rev)
);

-- Where a record came from: file paths, URLs, commits.
CREATE TABLE IF NOT EXISTS entry_refs (
  entry_id TEXT NOT NULL REFERENCES entries(id) ON DELETE CASCADE,
  ref TEXT NOT NULL,
  PRIMARY KEY (entry_id, ref)
);

-- Typed edges between records of one owner.
CREATE TABLE IF NOT EXISTS entry_links (
  entry_id TEXT NOT NULL REFERENCES entries(id) ON DELETE CASCADE,
  to_id TEXT NOT NULL,
  rel TEXT NOT NULL DEFAULT 'related',
  PRIMARY KEY (entry_id, to_id, rel)
);

-- Provenance of each stored vector: which model made it, how many dimensions, and for which text.
CREATE TABLE IF NOT EXISTS embeddings (
  entry_id TEXT NOT NULL REFERENCES entries(id) ON DELETE CASCADE,
  model TEXT NOT NULL,
  dims INTEGER NOT NULL,
  text_hash TEXT,
  created_at TEXT NOT NULL,
  PRIMARY KEY (entry_id, model)
);
