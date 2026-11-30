package ummem

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"strings"
	"time"
)

// unitText is the text of a unit built from traces: their texts joined by newlines.
func unitText(traces []Trace) string {
	texts := make([]string, 0, len(traces))
	for _, t := range traces {
		texts = append(texts, t.Text)
	}
	return strings.Join(texts, "\n")
}

// insertUnit stores a context unit over traces (in order) and its provenance rows.
// A window stores no text of its own (its traces hold it), so each trace's text
// is kept once in traces and once per turn unit; see storedText.
func insertUnit(ctx context.Context, q dbtx, kind string, traces []Trace) error {
	first := traces[0]
	tStart, tEnd := first.TS, first.TS
	for _, t := range traces {
		if t.TS.Before(tStart) {
			tStart = t.TS
		}
		if t.TS.After(tEnd) {
			tEnd = t.TS
		}
	}
	text := unitText(traces)
	sum := sha256.Sum256([]byte(text))
	stored := text
	if kind == "window" {
		stored = ""
	}
	res, err := q.ExecContext(ctx, `INSERT INTO context_units
		(project_id, workspace_id, kind, session_id, t_start, t_end, text, search_text, hash)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		first.ProjectID, first.WorkspaceID, kind, first.SessionID,
		tStart.UnixNano(), tEnd.UnixNano(), stored, splitForSearch(text), hex.EncodeToString(sum[:]))
	if err != nil {
		return err
	}
	unitID, err := res.LastInsertId()
	if err != nil {
		return err
	}
	for i, t := range traces {
		if _, err := q.ExecContext(ctx, `INSERT INTO context_unit_traces (unit_id, trace_id, ord) VALUES (?, ?, ?)`,
			unitID, t.ID, i); err != nil {
			return err
		}
	}
	return nil
}

// addWindowEndingAt creates the window of up to n live traces that ends at t,
// if it holds at least two turns. Order is capture (id) order.
func addWindowEndingAt(ctx context.Context, q dbtx, t Trace, n int) error {
	recent, err := queryTraces(ctx, q, `SELECT `+traceCols+` FROM traces
		WHERE project_id = ? AND session_id = ? AND tombstoned_at IS NULL AND id <= ?
		ORDER BY id DESC LIMIT ?`, t.ProjectID, t.SessionID, t.ID, n)
	if err != nil {
		return err
	}
	if len(recent) < 2 {
		return nil
	}
	for i, j := 0, len(recent)-1; i < j; i, j = i+1, j-1 {
		recent[i], recent[j] = recent[j], recent[i]
	}
	return insertUnit(ctx, q, "window", recent)
}

// regenWindows rebuilds every window unit of one session from its live traces.
// Incremental capture and this full pass produce identical windows.
func regenWindows(ctx context.Context, q dbtx, project, session string, n int) error {
	if _, err := q.ExecContext(ctx, `DELETE FROM context_units
		WHERE kind = 'window' AND project_id = ? AND session_id = ?`, project, session); err != nil {
		return err
	}
	live, err := queryTraces(ctx, q, `SELECT `+traceCols+` FROM traces
		WHERE project_id = ? AND session_id = ? AND tombstoned_at IS NULL ORDER BY id`, project, session)
	if err != nil {
		return err
	}
	for i := range live {
		lo := max(0, i-n+1)
		if i+1-lo < 2 {
			continue
		}
		if err := insertUnit(ctx, q, "window", live[lo:i+1]); err != nil {
			return err
		}
	}
	return nil
}

// Unit is a context unit with its evidence traces.
type Unit struct {
	ID          int64
	Kind        string
	ProjectID   string
	WorkspaceID string
	SessionID   string
	TStart      time.Time
	TEnd        time.Time
	Text        string
	Traces      []Trace
}

// Get returns a unit and the live traces it cites, in order. A window's text
// is assembled from its live traces, since windows store none.
func (s *Store) Get(ctx context.Context, unitID int64) (Unit, error) {
	var u Unit
	var tStart, tEnd int64
	err := s.db.QueryRowContext(ctx, `SELECT id, project_id, workspace_id, kind, session_id, t_start, t_end, text
		FROM context_units WHERE id = ?`, unitID).Scan(&u.ID, &u.ProjectID, &u.WorkspaceID, &u.Kind,
		&u.SessionID, &tStart, &tEnd, &u.Text)
	if err != nil {
		if err == sql.ErrNoRows {
			return Unit{}, ErrNotFound
		}
		return Unit{}, err
	}
	u.TStart, u.TEnd = time.Unix(0, tStart), time.Unix(0, tEnd)
	u.Traces, err = queryTraces(ctx, s.db, `SELECT t.id, t.project_id, t.workspace_id, t.source, t.external_id,
		t.session_id, t.role, t.ts, t.text, t.hash, t.redacted
		FROM context_unit_traces ct JOIN traces t ON t.id = ct.trace_id
		WHERE ct.unit_id = ? AND t.tombstoned_at IS NULL ORDER BY ct.ord`, unitID)
	if err != nil {
		return Unit{}, err
	}
	if u.Kind == "window" {
		u.Text = unitText(u.Traces)
	}
	return u, nil
}
