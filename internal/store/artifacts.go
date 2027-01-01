package store

import (
	"database/sql"
	"errors"
	"fmt"
)

// Artifact is a cached, schema-validated JSON payload for one extracted
// diff, keyed by (merge_base_sha, head_sha, extractor_version,
// schema_version). The payload is opaque TEXT here: it self-identifies its
// contract version via the required schema_version field (meta.v1 today),
// and the key repeats it so payloads from different contract versions can
// never serve as cache hits for each other.
//
// repo_root is deliberately not part of the key: identical SHAs hold
// identical diff facts regardless of which clone produced them.
type Artifact struct {
	ID               int64
	MergeBaseSHA     string
	HeadSHA          string
	ExtractorVersion string
	SchemaVersion    string
	Payload          string
	CreatedAt        string
	UpdatedAt        sql.NullString
}

// LookupArtifact returns the cached payload for a key. found is false when no
// artifact exists; failed runs are never cached, so a miss simply means
// "extract".
func (s *Store) LookupArtifact(mergeBaseSHA, headSHA, extractorVersion, schemaVersion string) (*Artifact, bool, error) {
	row := s.DB.QueryRow(`
		SELECT id, merge_base_sha, head_sha, extractor_version, schema_version,
		       payload, created_at, updated_at
		FROM artifacts
		WHERE merge_base_sha = ? AND head_sha = ? AND extractor_version = ? AND schema_version = ?`,
		mergeBaseSHA, headSHA, extractorVersion, schemaVersion,
	)

	var a Artifact
	err := row.Scan(&a.ID, &a.MergeBaseSHA, &a.HeadSHA, &a.ExtractorVersion, &a.SchemaVersion,
		&a.Payload, &a.CreatedAt, &a.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("store: lookup artifact: %w", err)
	}
	return &a, true, nil
}

// UpsertArtifact inserts or replaces the artifact for a key and returns its id.
// The UNIQUE constraint on the key makes concurrent identical runs converge to
// one row: the later write wins, but there is never a duplicate.
//
// Contract: the caller derives every key field from the schema-validated
// payload — in particular schemaVersion must equal payload.schema_version
// and the key SHAs must equal the payload's merge_base_sha/head_sha. The
// store does not parse the payload, so this coherence is runner-enforced.
func (s *Store) UpsertArtifact(mergeBaseSHA, headSHA, extractorVersion, schemaVersion, payload string) (int64, error) {
	return upsertArtifact(s.DB, mergeBaseSHA, headSHA, extractorVersion, schemaVersion, payload)
}

// FinalizeRunWithArtifact commits a successful run and its artifact as one
// transaction: the artifact is upserted and the run is marked ok, linked to
// it, cache_hit cleared, and finished. If either write fails, neither lands.
func (s *Store) FinalizeRunWithArtifact(runID int64, mergeBaseSHA, headSHA, extractorVersion, schemaVersion, payload string) (int64, error) {
	tx, err := s.DB.Begin()
	if err != nil {
		return 0, fmt.Errorf("store: finalize run %d: begin: %w", runID, err)
	}
	defer func() {
		_ = tx.Rollback() // no-op after Commit
	}()

	artifactID, err := upsertArtifact(tx, mergeBaseSHA, headSHA, extractorVersion, schemaVersion, payload)
	if err != nil {
		return 0, fmt.Errorf("store: finalize run %d: %w", runID, err)
	}

	res, err := tx.Exec(`
		UPDATE runs SET
			status = 'ok',
			finished_at = strftime('%Y-%m-%dT%H:%M:%fZ','now'),
			cache_hit = 0,
			extractor_version = ?,
			artifact_id = ?
		WHERE id = ? AND status = 'running'`,
		extractorVersion, artifactID, runID,
	)
	if err != nil {
		return 0, fmt.Errorf("store: finalize run %d: %w", runID, err)
	}
	if n, err := res.RowsAffected(); err != nil {
		return 0, fmt.Errorf("store: finalize run %d: %w", runID, err)
	} else if n == 0 {
		// Distinguish a missing run from a non-running one without leaving the
		// tx holding the write lock.
		var one int
		err := tx.QueryRow(`SELECT 1 FROM runs WHERE id = ?`, runID).Scan(&one)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			return 0, fmt.Errorf("store: finalize run %d: %w", runID, ErrNotFound)
		case err != nil:
			return 0, fmt.Errorf("store: finalize run %d: check exists: %w", runID, err)
		default:
			return 0, fmt.Errorf("store: finalize run %d: %w", runID, ErrInvalidTransition)
		}
	}

	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("store: finalize run %d: commit: %w", runID, err)
	}
	return artifactID, nil
}

// FinalizeRunFromCache completes a cache-hit run: mark ok and link to the
// existing artifact without extraction. Only a running run can finalize;
// one statement, so no explicit transaction is needed.
func (s *Store) FinalizeRunFromCache(runID, artifactID int64, extractorVersion string) error {
	res, err := s.DB.Exec(`
		UPDATE runs SET
			status = 'ok',
			finished_at = strftime('%Y-%m-%dT%H:%M:%fZ','now'),
			cache_hit = 1,
			extractor_version = ?,
			artifact_id = ?
		WHERE id = ? AND status = 'running'`,
		extractorVersion, artifactID, runID,
	)
	if err != nil {
		return fmt.Errorf("store: finalize run %d from cache: %w", runID, err)
	}
	return s.expectRunRunning(res, runID, fmt.Sprintf("update run %d", runID))
}

// upsertArtifact is the single upsert used by both the standalone
// UpsertArtifact and the transactional FinalizeRunWithArtifact. It accepts
// anything with Exec/QueryRow (both *sql.DB and *sql.Tx satisfy it).
func upsertArtifact(q interface {
	QueryRow(query string, args ...any) *sql.Row
}, mergeBaseSHA, headSHA, extractorVersion, schemaVersion, payload string) (int64, error) {
	var id int64
	err := q.QueryRow(`
		INSERT INTO artifacts (merge_base_sha, head_sha, extractor_version, schema_version, payload)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT (merge_base_sha, head_sha, extractor_version, schema_version)
		DO UPDATE SET payload = excluded.payload,
		              updated_at = strftime('%Y-%m-%dT%H:%M:%fZ','now')
		RETURNING id`,
		mergeBaseSHA, headSHA, extractorVersion, schemaVersion, payload,
	).Scan(&id)
	if err != nil {
		return 0, fmt.Errorf("store: upsert artifact: %w", err)
	}
	return id, nil
}
