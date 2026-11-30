package ummem

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A database written by schema 1 (full window text, trigram index over every
// unit) must upgrade in place and keep its contents searchable.
func TestUpgradeFromV1(t *testing.T) {
	path := filepath.Join(t.TempDir(), "v1.db")
	ctx := context.Background()
	raw, err := sql.Open("sqlite", "file:"+path+"?_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	raw.SetMaxOpenConns(1)
	if _, err := raw.Exec(migrations[0]); err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`PRAGMA user_version = 1`); err != nil {
		t.Fatal(err)
	}

	texts := []string{"alpha memGraph module", "beta fetch_user call", "gamma delta"}
	var traceIDs []int64
	for i, text := range texts {
		res, err := raw.Exec(`INSERT INTO traces (project_id, source, external_id, session_id, role, ts, text, hash)
			VALUES ('p', 'chat', ?, 's', 'user', ?, ?, ?)`,
			fmt.Sprintf("e%d", i), base.Add(time.Duration(i)*time.Second).UnixNano(), text, fmt.Sprintf("h%d", i))
		if err != nil {
			t.Fatal(err)
		}
		id, _ := res.LastInsertId()
		traceIDs = append(traceIDs, id)
	}
	// Units as schema 1 wrote them: every window carries its full text.
	unit := func(kind string, idx ...int) {
		parts := make([]string, len(idx))
		for i, k := range idx {
			parts[i] = texts[k]
		}
		text := strings.Join(parts, "\n")
		first, last := idx[0], idx[len(idx)-1]
		res, err := raw.Exec(`INSERT INTO context_units (project_id, kind, session_id, t_start, t_end, text, search_text, hash)
			VALUES ('p', ?, 's', ?, ?, ?, ?, 'x')`, kind,
			base.Add(time.Duration(first)*time.Second).UnixNano(), base.Add(time.Duration(last)*time.Second).UnixNano(),
			text, splitForSearch(text))
		if err != nil {
			t.Fatal(err)
		}
		unitID, _ := res.LastInsertId()
		for i, k := range idx {
			if _, err := raw.Exec(`INSERT INTO context_unit_traces (unit_id, trace_id, ord) VALUES (?, ?, ?)`,
				unitID, traceIDs[k], i); err != nil {
				t.Fatal(err)
			}
		}
	}
	unit("turn", 0)
	unit("turn", 1)
	unit("turn", 2)
	unit("window", 0, 1)
	unit("window", 0, 1, 2)
	unit("window", 1, 2)
	raw.Close()

	s, err := Open(ctx, path, Options{})
	if err != nil {
		t.Fatalf("upgrade: %v", err)
	}
	defer s.Close()
	var version, storedWindows int
	s.db.QueryRow(`PRAGMA user_version`).Scan(&version)
	s.db.QueryRow(`SELECT count(*) FROM context_units WHERE kind = 'window' AND text <> ''`).Scan(&storedWindows)
	if version != len(migrations) || storedWindows != 0 {
		t.Fatalf("user_version=%d (want %d), windows still storing text: %d", version, len(migrations), storedWindows)
	}

	var wid int64
	s.db.QueryRow(`SELECT id FROM context_units WHERE kind = 'window' ORDER BY id LIMIT 1`).Scan(&wid)
	u, err := s.Get(ctx, wid)
	if err != nil || u.Text != texts[0]+"\n"+texts[1] {
		t.Fatalf("window text after upgrade: %q err=%v", u.Text, err)
	}

	// The substring index now covers turns only.
	var nonTurn int
	s.db.QueryRow(`SELECT count(*) FROM fts_code JOIN context_units u ON u.id = fts_code.rowid
		WHERE fts_code MATCH '"gamma delta"' AND u.kind <> 'turn'`).Scan(&nonTurn)
	if nonTurn != 0 {
		t.Fatalf("fts_code still indexes %d window units", nonTurn)
	}
	for _, c := range []struct {
		q   string
		tid int64
	}{{"gamma", traceIDs[2]}, {"emGr", traceIDs[0]}, {"fetch_user", traceIDs[1]}} {
		hits, err := s.Search(ctx, Query{Text: c.q, Limit: 10})
		if err != nil || !hitsCite(hits, c.tid) {
			t.Fatalf("query %q after upgrade: hits=%+v err=%v", c.q, hits, err)
		}
	}

	// Writes after the upgrade use the new triggers, and tombstones still
	// regenerate windows.
	capture(t, s, "p", "s", "e9", "epsilon zeta", 9)
	if hits, _ := s.Search(ctx, Query{Text: "silon"}); len(hits) == 0 {
		t.Fatal("substring of a trace captured after upgrade not found")
	}
	if err := s.Tombstone(ctx, traceIDs[1]); err != nil {
		t.Fatal(err)
	}
	if hits, _ := s.Search(ctx, Query{Text: "beta"}); len(hits) != 0 {
		t.Fatalf("tombstoned text still searchable: %+v", hits)
	}
	var stale int
	s.db.QueryRow(`SELECT count(*) FROM context_unit_traces ct JOIN traces t ON t.id = ct.trace_id
		WHERE t.tombstoned_at IS NOT NULL`).Scan(&stale)
	if stale != 0 {
		t.Fatalf("units still cite %d tombstoned traces", stale)
	}
}

func hitsCite(hits []Hit, tid int64) bool {
	for _, h := range hits {
		for _, t := range h.TraceIDs {
			if t == tid {
				return true
			}
		}
	}
	return false
}
