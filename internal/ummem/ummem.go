// Package ummem implements Universal Memory v1: a local-first, evidence-based,
// rebuildable memory store on SQLite. Everything derived (context units, FTS
// indexes) can be recomputed from traces. The package does not import
// internal/memgraph.
//
// Phase 1 (this file set): traces with idempotent capture and redaction,
// turn/window context units with trace provenance, FTS5 lexical search,
// get, and tombstone deletion.
package ummem

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	_ "modernc.org/sqlite" // pure-Go driver; FTS5 is compiled in
)

var (
	// ErrNotFound is returned when a unit, trace or project does not exist.
	ErrNotFound = errors.New("ummem: not found")
	// ErrInvalid is returned for input that cannot be stored.
	ErrInvalid = errors.New("ummem: invalid input")
	// ErrConflict is returned when an existing external id is captured with different content.
	ErrConflict = errors.New("ummem: external id holds different content")
	// ErrTombstoned is returned when a tombstoned external id is captured again.
	ErrTombstoned = errors.New("ummem: trace is tombstoned")
)

// Options configures a Store. The zero value applies defaults.
type Options struct {
	// WindowTurns is the number of consecutive turns per window unit.
	// Values below 2 use the default of 3.
	WindowTurns int
}

const defaultWindowTurns = 3

// Store is a handle to one memory database file.
type Store struct {
	db   *sql.DB
	opts Options
}

// Open opens (creating if needed) the database at path and migrates it to the
// latest schema. A missing directory or unwritable path returns an error.
func Open(ctx context.Context, path string, opts Options) (*Store, error) {
	if opts.WindowTurns < 2 {
		opts.WindowTurns = defaultWindowTurns
	}
	dsn := "file:" + path + "?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("ummem: open %s: %w", path, err)
	}
	// One connection: SQLite has a single writer, and this keeps
	// transactions from contending with each other.
	db.SetMaxOpenConns(1)
	s := &Store{db: db, opts: opts}
	if err := db.PingContext(ctx); err != nil {
		db.Close()
		return nil, fmt.Errorf("ummem: open %s: %w", path, err)
	}
	if err := s.migrate(ctx); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

// Close releases the database handle.
func (s *Store) Close() error { return s.db.Close() }

// dbtx is the subset shared by *sql.DB and *sql.Tx.
type dbtx interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}
