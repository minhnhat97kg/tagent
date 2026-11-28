package ummem

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"strings"
	"time"
)

// Trace is one captured utterance or event: the evidence base for everything else.
type Trace struct {
	ID          int64
	ProjectID   string
	WorkspaceID string
	Source      string
	ExternalID  string
	SessionID   string
	Role        string
	TS          time.Time
	Text        string
	Hash        string
	Redacted    bool
}

// CaptureInput describes one trace to store.
type CaptureInput struct {
	ProjectID   string
	WorkspaceID string
	Source      string // required, e.g. "chat" or "tool"
	ExternalID  string // idempotency key within Source; defaults to the content hash
	SessionID   string
	Role        string
	Text        string    // required
	TS          time.Time // zero means now
}

const traceCols = `id, project_id, workspace_id, source, external_id, session_id, role, ts, text, hash, redacted`

// Capture stores a trace and its turn and window units. Ingestion is keyed by
// (ProjectID, SessionID, Source, ExternalID). Capturing the same key with the
// same content returns the existing ID and changes nothing. The same key with
// different content returns ErrConflict. A tombstoned key returns
// ErrTombstoned and is never resurrected.
func (s *Store) Capture(ctx context.Context, in CaptureInput) (int64, error) {
	if in.Source == "" || strings.TrimSpace(in.Text) == "" {
		return 0, fmt.Errorf("%w: source and text are required", ErrInvalid)
	}
	text, redacted := redact(in.Text)
	sum := sha256.Sum256([]byte(text))
	hash := hex.EncodeToString(sum[:])
	ext := "sha256:" + hash
	if in.ExternalID != "" {
		ext, _ = redact(in.ExternalID)
	}
	ts := in.TS
	if ts.IsZero() {
		ts = time.Now()
	}
	red := 0
	if redacted {
		red = 1
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()

	var id int64
	var existingHash string
	var tomb sql.NullInt64
	err = tx.QueryRowContext(ctx, `SELECT id, hash, tombstoned_at FROM traces
		WHERE project_id = ? AND session_id = ? AND source = ? AND external_id = ?`,
		in.ProjectID, in.SessionID, in.Source, ext).Scan(&id, &existingHash, &tomb)
	if err == nil {
		switch {
		case tomb.Valid:
			return id, fmt.Errorf("%w: trace %d", ErrTombstoned, id)
		case existingHash != hash:
			return id, fmt.Errorf("%w: trace %d holds different content", ErrConflict, id)
		}
		return id, tx.Commit()
	}
	if err != sql.ErrNoRows {
		return 0, err
	}

	res, err := tx.ExecContext(ctx, `INSERT INTO traces
		(project_id, workspace_id, source, external_id, session_id, role, ts, text, hash, redacted)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		in.ProjectID, in.WorkspaceID, in.Source, ext, in.SessionID, in.Role, ts.UnixNano(), text, hash, red)
	if err != nil {
		return 0, err
	}
	if id, err = res.LastInsertId(); err != nil {
		return 0, err
	}
	t, err := loadTrace(ctx, tx, id)
	if err != nil {
		return 0, err
	}
	if err := insertUnit(ctx, tx, "turn", []Trace{t}); err != nil {
		return 0, err
	}
	if err := addWindowEndingAt(ctx, tx, t, s.opts.WindowTurns); err != nil {
		return 0, err
	}
	return id, tx.Commit()
}

// Tombstone deletes one trace's text and every unit that cites it. The trace
// row stays (with empty text) so provenance keeps resolving to "deleted".
// Tombstoning an unknown or already tombstoned trace is an error or a no-op.
func (s *Store) Tombstone(ctx context.Context, traceID int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	t, err := loadTrace(ctx, tx, traceID)
	if err != nil {
		return err
	}
	if err := tombstoneTx(ctx, tx, t, s.opts.WindowTurns); err != nil {
		return err
	}
	return tx.Commit()
}

// TombstoneProject deletes all live traces and units of one project. It
// returns the number of traces tombstoned.
func (s *Store) TombstoneProject(ctx context.Context, projectID string) (int, error) {
	if projectID == "" {
		return 0, fmt.Errorf("%w: project id is required", ErrInvalid)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	now := time.Now().UnixNano()
	res, err := tx.ExecContext(ctx, `UPDATE traces SET text = '', hash = '', tombstoned_at = ?
		WHERE project_id = ? AND tombstoned_at IS NULL`, now, projectID)
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM context_units WHERE project_id = ?`, projectID); err != nil {
		return 0, err
	}
	return int(n), tx.Commit()
}

func tombstoneTx(ctx context.Context, tx *sql.Tx, t Trace, windowTurns int) error {
	var done sql.NullInt64
	if err := tx.QueryRowContext(ctx, `SELECT tombstoned_at FROM traces WHERE id = ?`, t.ID).Scan(&done); err != nil {
		return err
	}
	if done.Valid {
		return nil
	}
	if _, err := tx.ExecContext(ctx, `UPDATE traces SET text = '', hash = '', tombstoned_at = ? WHERE id = ?`,
		time.Now().UnixNano(), t.ID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM context_units
		WHERE id IN (SELECT unit_id FROM context_unit_traces WHERE trace_id = ?)`, t.ID); err != nil {
		return err
	}
	// Window units that spanned the tombstoned trace are rebuilt without it,
	// so the state matches what a rebuild from traces would produce.
	return regenWindows(ctx, tx, t.ProjectID, t.SessionID, windowTurns)
}

func loadTrace(ctx context.Context, q dbtx, id int64) (Trace, error) {
	rows, err := queryTraces(ctx, q, `SELECT `+traceCols+` FROM traces WHERE id = ?`, id)
	if err != nil {
		return Trace{}, err
	}
	if len(rows) == 0 {
		return Trace{}, fmt.Errorf("%w: trace %d", ErrNotFound, id)
	}
	return rows[0], nil
}

func queryTraces(ctx context.Context, q dbtx, query string, args ...any) ([]Trace, error) {
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Trace
	for rows.Next() {
		var t Trace
		var ts int64
		var red int
		if err := rows.Scan(&t.ID, &t.ProjectID, &t.WorkspaceID, &t.Source, &t.ExternalID,
			&t.SessionID, &t.Role, &ts, &t.Text, &t.Hash, &red); err != nil {
			return nil, err
		}
		t.TS = time.Unix(0, ts)
		t.Redacted = red == 1
		out = append(out, t)
	}
	return out, rows.Err()
}
