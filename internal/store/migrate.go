package store

import (
	"database/sql"
	"embed"
	"fmt"
	"io/fs"
	"sort"
	"strconv"
	"strings"
)

// Migrations live as numbered SQL files in migrations/, named
// NNNN_description.sql (e.g. 0002_add_extractor_column.sql). Zero-padded
// numbers make lexical order equal migration order.
//
//go:embed migrations/*.sql
var migrationFS embed.FS

// migration is one versioned, forward-only schema change.
type migration struct {
	version int
	stmts   string
}

// migrations lists every schema version in order. Append new files; never
// edit or rename files that have shipped, since deployed databases have
// already recorded their version.
var migrations = loadMigrations()

func loadMigrations() []migration {
	entries, err := fs.ReadDir(migrationFS, "migrations")
	if err != nil {
		panic(fmt.Sprintf("store: read embedded migrations: %v", err))
	}

	var migs []migration
	for _, e := range entries {
		name := e.Name()
		underscore := strings.IndexByte(name, '_')
		if underscore < 0 || !strings.HasSuffix(name, ".sql") {
			panic(fmt.Sprintf("store: migration file %q must match NNNN_description.sql", name))
		}
		version, err := strconv.Atoi(name[:underscore])
		if err != nil {
			panic(fmt.Sprintf("store: migration file %q: leading number: %v", name, err))
		}
		stmts, err := fs.ReadFile(migrationFS, "migrations/"+name)
		if err != nil {
			panic(fmt.Sprintf("store: read migration %q: %v", name, err))
		}
		migs = append(migs, migration{version: version, stmts: string(stmts)})
	}

	sort.Slice(migs, func(i, j int) bool { return migs[i].version < migs[j].version })
	for i, m := range migs {
		if m.version != i+1 {
			panic(fmt.Sprintf("store: migration versions must be sequential from 1, got %d at index %d", m.version, i))
		}
	}
	return migs
}

// migrate brings db up to the latest schema version. It is idempotent and
// safe under concurrent openers: the whole check-then-apply runs in one
// BEGIN IMMEDIATE transaction (see store.go), so a connection that waited
// on the write lock re-reads the committed version and applies nothing.
// SQLite DDL is transactional, so a failed migration rolls back completely.
func migrate(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return fmt.Errorf("migrate: begin: %w", err)
	}
	defer func() {
		_ = tx.Rollback() // no-op after Commit
	}()

	if _, err := tx.Exec(`CREATE TABLE IF NOT EXISTS schema_migrations (
		version    INTEGER PRIMARY KEY,
		applied_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now'))
	)`); err != nil {
		return fmt.Errorf("ensure schema_migrations: %w", err)
	}

	var current int
	if err := tx.QueryRow(`SELECT COALESCE(MAX(version), 0) FROM schema_migrations`).Scan(&current); err != nil {
		return fmt.Errorf("read schema version: %w", err)
	}

	// A database written by a newer binary may contain tables and rows this
	// binary does not understand; refuse rather than silently corrupt it.
	if latest := migrations[len(migrations)-1].version; current > latest {
		return fmt.Errorf("database schema v%d is newer than this binary supports (v%d); upgrade adju", current, latest)
	}

	for _, m := range migrations {
		if m.version <= current {
			continue // already applied
		}

		if _, err := tx.Exec(m.stmts); err != nil {
			return fmt.Errorf("migration %d: %w", m.version, err)
		}
		if _, err := tx.Exec(`INSERT INTO schema_migrations (version) VALUES (?)`, m.version); err != nil {
			return fmt.Errorf("migration %d: record: %w", m.version, err)
		}
	}

	return tx.Commit()
}
