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

// ErrInvalidStatus reports a status argument outside the values the schema
// CHECK constraint accepts (running, ok, failed). Callers can test for it
// with errors.Is instead of matching raw sqlite constraint errors.
var ErrInvalidStatus = errors.New("store: invalid status")

// validateRunStatus rejects a status that the schema CHECK constraint would
// refuse, naming the offending value so callers get a typed error before any
// write is attempted.
func validateRunStatus(status RunStatus) error {
	switch status {
	case StatusRunning, StatusOK, StatusFailed:
		return nil
	default:
		return fmt.Errorf("%w: %q", ErrInvalidStatus, status)
	}
}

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

// ResolveRunRefs records the resolved SHAs once resolve_refs succeeds. Only
// a running run can resolve refs, so terminal runs cannot have their SHAs
// rewritten after finalization.
func (s *Store) ResolveRunRefs(runID int64, baseTipSHA, mergeBaseSHA, headSHA string) error {
	res, err := s.DB.Exec(
		`UPDATE runs SET base_tip_sha = ?, merge_base_sha = ?, head_sha = ?
		 WHERE id = ? AND status = 'running'`,
		baseTipSHA, mergeBaseSHA, headSHA, runID,
	)
	if err != nil {
		return fmt.Errorf("store: resolve run refs: %w", err)
	}
	return s.expectRunRunning(res, runID, fmt.Sprintf("update run %d", runID))
}

// SetRunStatus sets the run status; terminal statuses stamp finished_at.
// Only a running run can transition, so terminal runs cannot be resurrected.
func (s *Store) SetRunStatus(runID int64, status RunStatus) error {
	if err := validateRunStatus(status); err != nil {
		return fmt.Errorf("store: set run status on run %d: %w", runID, err)
	}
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
	return s.expectRunRunning(res, runID, fmt.Sprintf("update run %d", runID))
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

// expectRunRunning classifies the result of a write whose SQL guard required
// the parent run to still be running. A write that affected a row returns
// nil; a zero-row write is ErrNotFound when the run is missing and
// ErrInvalidTransition when the run exists but is terminal. op labels the
// write in returned errors.
func (s *Store) expectRunRunning(res sql.Result, runID int64, op string) error {
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("store: %s: %w", op, err)
	}
	if n > 0 {
		return nil
	}
	var one int
	err = s.DB.QueryRow(`SELECT 1 FROM runs WHERE id = ?`, runID).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("store: %s: %w", op, ErrNotFound)
	}
	if err != nil {
		return fmt.Errorf("store: %s: check exists: %w", op, err)
	}
	return fmt.Errorf("store: %s: %w", op, ErrInvalidTransition)
}
