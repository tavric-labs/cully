-- Entry quality, the same logical columns as the self-hosted SQLite store (internal/store/sqlite/migrations/0002):
-- a stable key for capture, kind, area, project, status, provenance, a revision counter and a lock. Every column
-- is optional or defaulted, so existing records and callers are unchanged. Constraints are NOT VALID here and
-- validated by migration 013 once this one releases its table lock.
ALTER TABLE cully_entries
  ADD COLUMN dedupe_key text,
  ADD COLUMN kind text NOT NULL DEFAULT 'note',
  ADD COLUMN area text,
  ADD COLUMN project text,
  ADD COLUMN status text NOT NULL DEFAULT 'active',
  ADD COLUMN confidence real,
  ADD COLUMN source text,
  ADD COLUMN verified_at timestamptz,
  ADD COLUMN supersedes_id uuid,
  ADD COLUMN superseded_by uuid,
  ADD COLUMN rev integer NOT NULL DEFAULT 1,
  ADD COLUMN text_hash text,
  ADD COLUMN goal text,
  ADD COLUMN locked boolean NOT NULL DEFAULT false,
  ADD COLUMN synced_rev integer NOT NULL DEFAULT 0;

ALTER TABLE cully_entries DROP CONSTRAINT cully_entries_entry_type_check;
ALTER TABLE cully_entries ADD CONSTRAINT cully_entries_entry_type_check
  CHECK (entry_type IN ('work','issue','learning','decision','task','optimization','reference','preference','gotcha')) NOT VALID;
ALTER TABLE cully_entries ADD CONSTRAINT cully_entries_kind_check
  CHECK (kind IN ('note','reference','howto','gotcha','preference','decision','gap')) NOT VALID;
ALTER TABLE cully_entries ADD CONSTRAINT cully_entries_status_check
  CHECK (status IN ('active','superseded','open','closed')) NOT VALID;
ALTER TABLE cully_entries ADD CONSTRAINT cully_entries_source_check
  CHECK (source IS NULL OR source IN ('session','code','user','agent')) NOT VALID;
ALTER TABLE cully_entries ADD CONSTRAINT cully_entries_confidence_check
  CHECK (confidence IS NULL OR (confidence >= 0 AND confidence <= 1)) NOT VALID;

-- One active record per owner and key.
CREATE UNIQUE INDEX cully_entries_owner_key_idx ON cully_entries(owner_subject, dedupe_key)
  WHERE dedupe_key IS NOT NULL AND status = 'active';
CREATE INDEX cully_entries_owner_kind_idx ON cully_entries(owner_subject, kind, status);

-- Backfill: kind from entry_type, a text hash (sha256 of the six text fields joined by 0x1f, as the Go code
-- computes it) and revision 1 of every record.
UPDATE cully_entries SET kind = CASE entry_type WHEN 'decision' THEN 'decision' WHEN 'issue' THEN 'gap' WHEN 'learning' THEN 'reference' ELSE 'note' END,
  text_hash = encode(sha256(convert_to(concat_ws(chr(31), summary, coalesce(approach,''), coalesce(outcome,''), coalesce(issue,''), coalesce(learning,''), coalesce(next_steps,'')), 'UTF8')), 'hex');

CREATE TABLE cully_entry_revisions (
  entry_id uuid NOT NULL REFERENCES cully_entries(id) ON DELETE CASCADE,
  rev integer NOT NULL,
  summary text NOT NULL,
  approach text, outcome text, issue text, learning text, next_steps text,
  text_hash text NOT NULL,
  source text,
  created_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (entry_id, rev)
);
INSERT INTO cully_entry_revisions(entry_id, rev, summary, approach, outcome, issue, learning, next_steps, text_hash, created_at)
SELECT id, 1, summary, approach, outcome, issue, learning, next_steps, text_hash, created_at FROM cully_entries;

CREATE TABLE cully_entry_refs (
  entry_id uuid NOT NULL REFERENCES cully_entries(id) ON DELETE CASCADE,
  ref text NOT NULL CHECK (length(ref) BETWEEN 1 AND 500),
  PRIMARY KEY (entry_id, ref)
);

CREATE TABLE cully_entry_links (
  entry_id uuid NOT NULL REFERENCES cully_entries(id) ON DELETE CASCADE,
  to_id uuid NOT NULL,
  rel text NOT NULL DEFAULT 'related',
  PRIMARY KEY (entry_id, to_id, rel)
);

-- Provenance of each Mem0 vector: which model made it and for which text.
CREATE TABLE cully_embeddings (
  entry_id uuid NOT NULL REFERENCES cully_entries(id) ON DELETE CASCADE,
  model text NOT NULL,
  dims integer NOT NULL,
  text_hash text,
  created_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (entry_id, model)
);
