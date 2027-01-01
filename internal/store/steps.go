package store

import (
	"database/sql"
	"errors"
	"fmt"
)

// RecordStepStart inserts a 'running' step row for a running run. Only a
// running run can record steps, so terminal runs cannot grow new steps. The
// UNIQUE (run_id, name) constraint rejects a duplicate step name within one
// run.
func (s *Store) RecordStepStart(runID int64, name string) error {
	res, err := s.DB.Exec(
		`INSERT INTO steps (run_id, name)
		 SELECT ?, ?
		 WHERE EXISTS (SELECT 1 FROM runs WHERE id = ? AND status = 'running')`,
		runID, name, runID,
	)
	if err != nil {
		return fmt.Errorf("store: record step %q: %w", name, err)
	}
	return s.expectRunRunning(res, runID, fmt.Sprintf("record step %q on run %d", name, runID))
}

// FinishStep marks a running step terminal and computes its duration from
// the persisted started_at, so the runner never needs to track timing in
// memory. An empty errMsg is stored as NULL. Only a running step of a
// running run can be finished; a second finish, a finish of a never-started
// step, or a finish after the run became terminal is rejected.
func (s *Store) FinishStep(runID int64, name string, status RunStatus, errMsg string) error {
	if err := validateRunStatus(status); err != nil {
		return fmt.Errorf("store: finish step %q on run %d: %w", name, runID, err)
	}
	if status == StatusRunning {
		return fmt.Errorf("store: finish step %q on run %d: %w: cannot finish a step as running", name, runID, ErrInvalidTransition)
	}
	res, err := s.DB.Exec(
		`UPDATE steps SET
			status = ?,
			finished_at = strftime('%Y-%m-%dT%H:%M:%fZ','now'),
			duration_ms = CAST((julianday(strftime('%Y-%m-%dT%H:%M:%fZ','now')) - julianday(started_at)) * 86400000 AS INTEGER),
			error = NULLIF(?, '')
		WHERE run_id = ? AND name = ? AND status = 'running'
		  AND EXISTS (SELECT 1 FROM runs WHERE id = ? AND status = 'running')`,
		status, errMsg, runID, name, runID,
	)
	if err != nil {
		return fmt.Errorf("store: finish step %q on run %d: %w", name, runID, err)
	}
	return s.expectStepTransition(res, runID, name)
}

// Step is a persisted pipeline step record.
type Step struct {
	ID         int64
	RunID      int64
	Name       string
	Status     RunStatus
	StartedAt  string
	FinishedAt string
	DurationMS int64
	Error      string // empty when the step has not failed
}

// expectStepTransition classifies a zero-row guarded step update as
// ErrNotFound (no such step) or ErrInvalidTransition (step exists but is not
// running).
func (s *Store) expectStepTransition(res sql.Result, runID int64, name string) error {
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("store: update step %q on run %d: %w", name, runID, err)
	}
	if n > 0 {
		return nil
	}
	var one int
	err = s.DB.QueryRow(`SELECT 1 FROM steps WHERE run_id = ? AND name = ?`, runID, name).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("store: update step %q on run %d: %w", name, runID, ErrNotFound)
	}
	if err != nil {
		return fmt.Errorf("store: update step %q on run %d: check exists: %w", name, runID, err)
	}
	return fmt.Errorf("store: update step %q on run %d: %w", name, runID, ErrInvalidTransition)
}

// ListSteps returns the run's step records in id (insertion) order. A missing
// run is ErrNotFound, consistent with GetRun; a run with no steps yet returns
// an empty slice.
func (s *Store) ListSteps(runID int64) ([]Step, error) {
	var one int
	err := s.DB.QueryRow(`SELECT 1 FROM runs WHERE id = ?`, runID).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("store: list steps for run %d: %w", runID, ErrNotFound)
	}
	if err != nil {
		return nil, fmt.Errorf("store: list steps for run %d: %w", runID, err)
	}

	rows, err := s.DB.Query(`
		SELECT id, run_id, name, status, started_at,
		       COALESCE(finished_at, ''), COALESCE(duration_ms, 0), COALESCE(error, '')
		FROM steps WHERE run_id = ? ORDER BY id`, runID)
	if err != nil {
		return nil, fmt.Errorf("store: list steps for run %d: %w", runID, err)
	}
	defer func() {
		_ = rows.Close()
	}()

	var steps []Step
	for rows.Next() {
		var st Step
		if err := rows.Scan(&st.ID, &st.RunID, &st.Name, &st.Status,
			&st.StartedAt, &st.FinishedAt, &st.DurationMS, &st.Error); err != nil {
			return nil, fmt.Errorf("store: scan step: %w", err)
		}
		steps = append(steps, st)
	}
	if len(steps) == 0 {
		steps = []Step{} // marshal as [], not null, when the web layer serves it
	}
	return steps, rows.Err()
}
