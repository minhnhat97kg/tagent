package ummem

import (
	"context"
	"fmt"
)

// migrations are applied in order; PRAGMA user_version records how many ran.
// Never edit a shipped entry: append a new one.
var migrations = []string{
	// 1: foundation.
	`
CREATE TABLE traces (
  id            INTEGER PRIMARY KEY,
  project_id    TEXT NOT NULL DEFAULT '',
  workspace_id  TEXT NOT NULL DEFAULT '',
  source        TEXT NOT NULL,
  external_id   TEXT NOT NULL,
  session_id    TEXT NOT NULL DEFAULT '',
  role          TEXT NOT NULL DEFAULT '',
  ts            INTEGER NOT NULL,           -- unix nanoseconds
  text          TEXT NOT NULL,              -- redacted at capture; '' once tombstoned
  hash          TEXT NOT NULL,              -- sha256 of redacted text; '' once tombstoned
  redacted      INTEGER NOT NULL DEFAULT 0,
  tombstoned_at INTEGER,                    -- unix nanoseconds, NULL while live
  UNIQUE (project_id, session_id, source, external_id) -- idempotent ingestion, scoped
);
CREATE INDEX traces_scope ON traces (project_id, session_id, id);

CREATE TABLE context_units (
  id           INTEGER PRIMARY KEY,
  project_id   TEXT NOT NULL DEFAULT '',
  workspace_id TEXT NOT NULL DEFAULT '',
  kind         TEXT NOT NULL CHECK (kind IN ('turn', 'window', 'episode')),
  session_id   TEXT NOT NULL DEFAULT '',
  t_start      INTEGER NOT NULL,
  t_end        INTEGER NOT NULL,
  text         TEXT NOT NULL,
  search_text  TEXT NOT NULL,               -- text + identifier-split tokens (fts_text)
  hash         TEXT NOT NULL
);
CREATE INDEX context_units_scope ON context_units (project_id, session_id);
CREATE INDEX context_units_time ON context_units (project_id, t_end);

-- Provenance: unit -> traces. Trace rows are never removed, only tombstoned.
CREATE TABLE context_unit_traces (
  unit_id  INTEGER NOT NULL REFERENCES context_units (id) ON DELETE CASCADE,
  trace_id INTEGER NOT NULL REFERENCES traces (id),
  ord      INTEGER NOT NULL,
  PRIMARY KEY (unit_id, trace_id)
);
CREATE INDEX context_unit_traces_trace ON context_unit_traces (trace_id);

-- External-content FTS5 over context_units. Units are never updated, only
-- inserted or deleted, so the insert/delete triggers keep the index exact.
CREATE VIRTUAL TABLE fts_text USING fts5(
  search_text, content = 'context_units', content_rowid = 'id',
  tokenize = 'unicode61 remove_diacritics 2');
CREATE VIRTUAL TABLE fts_code USING fts5(
  text, content = 'context_units', content_rowid = 'id',
  tokenize = 'trigram');

CREATE TRIGGER context_units_ai AFTER INSERT ON context_units BEGIN
  INSERT INTO fts_text (rowid, search_text) VALUES (new.id, new.search_text);
  INSERT INTO fts_code (rowid, text) VALUES (new.id, new.text);
END;
CREATE TRIGGER context_units_ad AFTER DELETE ON context_units BEGIN
  INSERT INTO fts_text (fts_text, rowid, search_text) VALUES ('delete', old.id, old.search_text);
  INSERT INTO fts_code (fts_code, rowid, text) VALUES ('delete', old.id, old.text);
END;
`,
	// 2: storage. Each trace used to be copied into up to three window units,
	// in fts_code and in context_units.text. Now windows store no text (it is
	// assembled from their live traces on read) and fts_code covers turn units
	// only. fts_text still indexes windows, so word ranking is unchanged. The
	// one loss: a substring that spans two turns is no longer found by fts_code.
	`
DROP TRIGGER context_units_ai;
DROP TRIGGER context_units_ad;
DROP TABLE fts_code;
CREATE VIRTUAL TABLE fts_code USING fts5(
  text, content = 'context_units', content_rowid = 'id',
  tokenize = 'trigram');
INSERT INTO fts_code (rowid, text) SELECT id, text FROM context_units WHERE kind = 'turn';
UPDATE context_units SET text = '' WHERE kind = 'window';

CREATE TRIGGER context_units_ai AFTER INSERT ON context_units BEGIN
  INSERT INTO fts_text (rowid, search_text) VALUES (new.id, new.search_text);
END;
CREATE TRIGGER context_units_ci AFTER INSERT ON context_units WHEN new.kind = 'turn' BEGIN
  INSERT INTO fts_code (rowid, text) VALUES (new.id, new.text);
END;
CREATE TRIGGER context_units_ad AFTER DELETE ON context_units BEGIN
  INSERT INTO fts_text (fts_text, rowid, search_text) VALUES ('delete', old.id, old.search_text);
END;
CREATE TRIGGER context_units_cd AFTER DELETE ON context_units WHEN old.kind = 'turn' BEGIN
  INSERT INTO fts_code (fts_code, rowid, text) VALUES ('delete', old.id, old.text);
END;
`,
}

// migrate applies every migration newer than the database's user_version,
// each in its own transaction. Re-running on a current database is a no-op.
func (s *Store) migrate(ctx context.Context) error {
	var version int
	if err := s.db.QueryRowContext(ctx, `PRAGMA user_version`).Scan(&version); err != nil {
		return fmt.Errorf("ummem: read schema version: %w", err)
	}
	if version > len(migrations) {
		return fmt.Errorf("ummem: database schema %d is newer than supported %d", version, len(migrations))
	}
	for i := version; i < len(migrations); i++ {
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, migrations[i]); err != nil {
			tx.Rollback()
			return fmt.Errorf("ummem: migration %d: %w", i+1, err)
		}
		if _, err := tx.ExecContext(ctx, fmt.Sprintf(`PRAGMA user_version = %d`, i+1)); err != nil {
			tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}
