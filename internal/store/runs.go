package store

import (
	"database/sql"
	"errors"
	"fmt"
)

// RunStatus is the lifecycle state of a run. Statuses match the schema CHECK
// constraint in migrations/0001_init.sql.
type RunStatus string

const (
	StatusRunning RunStatus = "running"
	StatusOK      RunStatus = "ok"
	StatusFailed  RunStatus = "failed"
)

// Run is a persisted record of one adju invocation. Nullable columns use
// sql.Null* types: SHAs and finish time are absent until the corresponding
// pipeline step completes.
type Run struct {
	ID       int64
	RepoRoot string
	BaseRef  string
	HeadRef  string

	BaseTipSHA   sql.NullString
	MergeBaseSHA sql.NullString
	HeadSHA      sql.NullString

	Status   RunStatus
	CacheHit bool

	ExtractorVersion sql.NullString
	ArtifactID       sql.NullInt64

	CreatedAt  string
	FinishedAt sql.NullString
}

// ErrNotFound reports a run or step id that does not exist.
var ErrNotFound = errors.New("store: not found")

// ErrInvalidTransition reports a lifecycle update rejected because the row
// exists but is not in the state the update requires (e.g. finishing a
// run that is already terminal).
var ErrInvalidTransition = errors.New("store: invalid lifecycle transition")

// CreateRun inserts a run row in 'running' state before ref resolution, so
// that failures still leave history. The SHAs start NULL and are filled in
// by ResolveRunRefs.
func (s *Store) CreateRun(repoRoot, baseRef, headRef string) (int64, error) {
	res, err := s.DB.Exec(
		`INSERT INTO runs (repo_root, base_ref, head_ref) VALUES (?, ?, ?)`,
		repoRoot, baseRef, headRef,
	)
	if err != nil {
		return 0, fmt.Errorf("store: create run: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf("store: create run: last insert id: %w", err)
	}
	return id, nil
}

// ResolveRunRefs records the resolved SHAs once resolve_refs succeeds.
func (s *Store) ResolveRunRefs(runID int64, baseTipSHA, mergeBaseSHA, headSHA string) error {
	res, err := s.DB.Exec(
		`UPDATE runs SET base_tip_sha = ?, merge_base_sha = ?, head_sha = ? WHERE id = ?`,
		baseTipSHA, mergeBaseSHA, headSHA, runID,
	)
	if err != nil {
		return fmt.Errorf("store: resolve run refs: %w", err)
	}
	return expectUpdated(res, "run", runID)
}

// SetRunStatus sets the run status; terminal statuses stamp finished_at.
// Only a running run can transition, so terminal runs cannot be resurrected.
func (s *Store) SetRunStatus(runID int64, status RunStatus) error {
	res, err := s.DB.Exec(
		`UPDATE runs
		 SET status = ?,
		     finished_at = CASE WHEN ? IN ('ok','failed') THEN strftime('%Y-%m-%dT%H:%M:%fZ','now') ELSE NULL END
		 WHERE id = ? AND status = 'running'`,
		status, status, runID,
	)
	if err != nil {
		return fmt.Errorf("store: set run status: %w", err)
	}
	return s.expectRunTransition(res, runID)
}

// GetRun loads one run by id.
func (s *Store) GetRun(runID int64) (*Run, error) {
	row := s.DB.QueryRow(`
		SELECT id, repo_root, base_ref, head_ref,
		       base_tip_sha, merge_base_sha, head_sha,
		       status, cache_hit, extractor_version, artifact_id,
		       created_at, finished_at
		FROM runs WHERE id = ?`, runID)

	var r Run
	err := row.Scan(
		&r.ID, &r.RepoRoot, &r.BaseRef, &r.HeadRef,
		&r.BaseTipSHA, &r.MergeBaseSHA, &r.HeadSHA,
		&r.Status, &r.CacheHit, &r.ExtractorVersion, &r.ArtifactID,
		&r.CreatedAt, &r.FinishedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("store: get run %d: %w", runID, ErrNotFound)
	}
	if err != nil {
		return nil, fmt.Errorf("store: get run %d: %w", runID, err)
	}
	return &r, nil
}

// expectUpdated turns a zero-row UPDATE into ErrNotFound; drivers do not do
// this themselves.
func expectUpdated(res sql.Result, what string, id int64) error {
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("store: update %s %d: %w", what, id, err)
	}
	if n == 0 {
		return fmt.Errorf("store: update %s %d: %w", what, id, ErrNotFound)
	}
	return nil
}

// expectRunTransition classifies a zero-row guarded run update as
// ErrNotFound (no such run) or ErrInvalidTransition (run exists but is not
// running).
func (s *Store) expectRunTransition(res sql.Result, runID int64) error {
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("store: update run %d: %w", runID, err)
	}
	if n > 0 {
		return nil
	}
	var one int
	err = s.DB.QueryRow(`SELECT 1 FROM runs WHERE id = ?`, runID).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("store: update run %d: %w", runID, ErrNotFound)
	}
	if err != nil {
		return fmt.Errorf("store: update run %d: check exists: %w", runID, err)
	}
	return fmt.Errorf("store: update run %d: %w", runID, ErrInvalidTransition)
}
