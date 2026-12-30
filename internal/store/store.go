// Package store persists adju runs, pipeline step records, and cached
// meta.v1 artifacts in SQLite (modernc.org/sqlite: pure Go, no cgo, per
// docs/adr/0003-pure-go-sqlite.md).
package store

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"

	_ "modernc.org/sqlite" // registers the "sqlite" database/sql driver
)

// Store wraps a *sql.DB connected to the adju database.
type Store struct {
	DB *sql.DB
}

// Open opens (creating if necessary) the database at path and migrates it to
// the latest schema. The path must live outside the target repository's
// working tree.
func Open(path string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, fmt.Errorf("store: create db directory: %w", err)
	}

	// foreign_keys and busy_timeout are per-connection settings; database/sql
	// pools connections, so they must ride in the DSN rather than be Exec'd
	// once after Open. journal_mode(WAL) persists in the file but costs
	// nothing to set here and covers first open. _txlock=immediate makes every
	// transaction take the write lock at BEGIN: a deferred tx that reads and
	// then writes can hold a stale WAL snapshot, which surfaces as spurious
	// SQLITE_BUSY or "already exists" errors under concurrent openers.
	dsn := "file:" + filepath.ToSlash(path) +
		"?_pragma=busy_timeout(5000)" +
		"&_pragma=foreign_keys(1)" +
		"&_pragma=journal_mode(WAL)" +
		"&_txlock=immediate"

	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("store: open %s: %w", path, err)
	}

	if err := db.Ping(); err != nil {
		db.Close()
		return nil, fmt.Errorf("store: ping %s: %w", path, err)
	}

	if err := migrate(db); err != nil {
		db.Close()
		return nil, fmt.Errorf("store: migrate %s: %w", path, err)
	}

	return &Store{DB: db}, nil
}

// Close closes the underlying connection pool.
func (s *Store) Close() error {
	return s.DB.Close()
}
