package ummem

import (
	"context"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var base = time.Unix(1_700_000_000, 0)

func openStore(t *testing.T, opts Options) *Store {
	t.Helper()
	s, err := Open(context.Background(), filepath.Join(t.TempDir(), "um.db"), opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func capture(t *testing.T, s *Store, project, session, ext, text string, sec int) int64 {
	t.Helper()
	id, err := s.Capture(context.Background(), CaptureInput{
		ProjectID: project, Source: "chat", ExternalID: ext, SessionID: session,
		Role: "user", Text: text, TS: base.Add(time.Duration(sec) * time.Second),
	})
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestOpenMigrateTwice(t *testing.T) {
	path := filepath.Join(t.TempDir(), "um.db")
	ctx := context.Background()
	s, err := Open(ctx, path, Options{})
	if err != nil {
		t.Fatal(err)
	}
	capture(t, s, "p", "s", "e1", "hello world", 1)
	s.Close()

	s, err = Open(ctx, path, Options{})
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer s.Close()
	var n, version int
	s.db.QueryRow(`SELECT count(*) FROM traces`).Scan(&n)
	s.db.QueryRow(`PRAGMA user_version`).Scan(&version)
	if n != 1 || version != len(migrations) {
		t.Fatalf("traces=%d user_version=%d, want 1 and %d", n, version, len(migrations))
	}
}

func TestOpenBadPath(t *testing.T) {
	_, err := Open(context.Background(), filepath.Join(t.TempDir(), "missing", "um.db"), Options{})
	if err == nil {
		t.Fatal("expected error for missing directory")
	}
}

func TestDefaultOptions(t *testing.T) {
	for _, o := range []Options{{}, {WindowTurns: -4}, {WindowTurns: 1}} {
		s := openStore(t, o)
		if s.opts.WindowTurns != defaultWindowTurns {
			t.Fatalf("opts %+v: WindowTurns=%d, want %d", o, s.opts.WindowTurns, defaultWindowTurns)
		}
	}
}

func TestFTSAvailable(t *testing.T) {
	s := openStore(t, Options{})
	var n int
	if err := s.db.QueryRow(`SELECT count(*) FROM sqlite_master
		WHERE name IN ('fts_text', 'fts_code') AND type = 'table'`).Scan(&n); err != nil || n != 2 {
		t.Fatalf("fts tables: n=%d err=%v", n, err)
	}
	capture(t, s, "p", "s", "e1", "the memGraph module", 1)
	// Only the trigram index can match a mid-identifier substring of 3+ chars.
	hits, err := s.Search(context.Background(), Query{Text: "emGr"})
	if err != nil || len(hits) != 1 {
		t.Fatalf("trigram substring: hits=%d err=%v", len(hits), err)
	}
}

// TestNoMemgraphImport checks the package stays independent of internal/memgraph.
func TestNoMemgraphImport(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", ".").CombinedOutput()
	if err != nil {
		t.Fatalf("go list: %v\n%s", err, out)
	}
	if strings.Contains(string(out), "tagent/internal/memgraph") {
		t.Fatal("ummem depends on internal/memgraph")
	}
}
