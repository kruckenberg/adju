package store

import (
	"fmt"
)

// RecordStepStart inserts a 'running' step row. The UNIQUE (run_id, name)
// constraint rejects a duplicate step name within one run.
func (s *Store) RecordStepStart(runID int64, name string) error {
	_, err := s.DB.Exec(
		`INSERT INTO steps (run_id, name) VALUES (?, ?)`,
		runID, name,
	)
	if err != nil {
		return fmt.Errorf("store: record step %q: %w", name, err)
	}
	return nil
}

// FinishStep marks a step terminal and computes its duration from the
// persisted started_at, so the runner never needs to track timing in memory.
// An empty errMsg is stored as NULL.
func (s *Store) FinishStep(runID int64, name string, status RunStatus, errMsg string) error {
	res, err := s.DB.Exec(
		`UPDATE steps SET
			status = ?,
			finished_at = strftime('%Y-%m-%dT%H:%M:%fZ','now'),
			duration_ms = CAST((julianday(strftime('%Y-%m-%dT%H:%M:%fZ','now')) - julianday(started_at)) * 86400000 AS INTEGER),
			error = NULLIF(?, '')
		WHERE run_id = ? AND name = ?`,
		status, errMsg, runID, name,
	)
	if err != nil {
		return fmt.Errorf("store: finish step %q: %w", name, err)
	}
	return expectUpdated(res, "step", runID)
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

// ListSteps returns the run's step records in id (insertion) order.
func (s *Store) ListSteps(runID int64) ([]Step, error) {
	rows, err := s.DB.Query(`
		SELECT id, run_id, name, status, started_at,
		       COALESCE(finished_at, ''), COALESCE(duration_ms, 0), COALESCE(error, '')
		FROM steps WHERE run_id = ? ORDER BY id`, runID)
	if err != nil {
		return nil, fmt.Errorf("store: list steps for run %d: %w", runID, err)
	}
	defer rows.Close()

	var steps []Step
	for rows.Next() {
		var st Step
		if err := rows.Scan(&st.ID, &st.RunID, &st.Name, &st.Status,
			&st.StartedAt, &st.FinishedAt, &st.DurationMS, &st.Error); err != nil {
			return nil, fmt.Errorf("store: scan step: %w", err)
		}
		steps = append(steps, st)
	}
	return steps, rows.Err()
}
