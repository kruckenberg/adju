package store

import (
	"fmt"
	"path/filepath"
	"sync"
	"testing"
)

// TestConcurrentRunsConvergeToOneArtifact simulates concurrent identical runs
// (separate connections, as from a CLI process and the serve process at the
// same time): every run must succeed and be linked to the same single
// artifact row. WAL plus busy_timeout serialize the writers; the UNIQUE key
// plus upsert converge the payload.
func TestConcurrentRunsConvergeToOneArtifact(t *testing.T) {
	path := filepath.Join(t.TempDir(), "concurrent.db")

	const n = 8
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()

			s, err := Open(path)
			if err != nil {
				t.Errorf("open %d: %v", i, err)
				return
			}
			defer func() {
				if err := s.Close(); err != nil {
					t.Errorf("close %d: %v", i, err)
				}
			}()

			runID, err := s.CreateRun("/repos/adju", "origin/HEAD", "HEAD")
			if err != nil {
				t.Errorf("create run %d: %v", i, err)
				return
			}
			if _, err := s.FinalizeRunWithArtifact(runID,
				"mb1", "hd1", "v1", "meta.v1",
				fmt.Sprintf(`{"schema_version":"meta.v1","n":%d}`, i)); err != nil {
				t.Errorf("finalize run %d: %v", i, err)
				return
			}
		}(i)
	}
	wg.Wait()

	s, err := Open(path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer func() {
		if err := s.Close(); err != nil {
			t.Errorf("close store: %v", err)
		}
	}()

	var artifactCount int
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM artifacts`).Scan(&artifactCount); err != nil {
		t.Fatalf("count artifacts: %v", err)
	}
	if artifactCount != 1 {
		t.Errorf("artifact rows = %d, want 1", artifactCount)
	}

	var runCount int
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM runs WHERE status = 'ok'`).Scan(&runCount); err != nil {
		t.Fatalf("count runs: %v", err)
	}
	if runCount != n {
		t.Errorf("ok runs = %d, want %d", runCount, n)
	}

	// Every run must link to the single artifact row.
	var unlinked int
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM runs WHERE artifact_id IS NULL`).Scan(&unlinked); err != nil {
		t.Fatalf("count unlinked: %v", err)
	}
	if unlinked != 0 {
		t.Errorf("%d runs have no artifact link", unlinked)
	}
}

// TestFailedRunsAreNotCached pins the pipeline contract from the other side:
// a failed run persists history and step records but never an artifact, so a
// later run for the same SHAs starts from a clean cache.
func TestFailedRunsAreNotCached(t *testing.T) {
	s := openTest(t)

	runID, err := s.CreateRun("/repos/adju", "origin/HEAD", "HEAD")
	if err != nil {
		t.Fatalf("CreateRun: %v", err)
	}
	if err := s.RecordStepStart(runID, "resolve_refs"); err != nil {
		t.Fatalf("RecordStepStart: %v", err)
	}
	if err := s.FinishStep(runID, "resolve_refs", StatusFailed, "unrelated histories"); err != nil {
		t.Fatalf("FinishStep: %v", err)
	}
	if err := s.SetRunStatus(runID, StatusFailed); err != nil {
		t.Fatalf("SetRunStatus: %v", err)
	}

	// No artifact was written, and lookup misses.
	var artifactCount int
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM artifacts`).Scan(&artifactCount); err != nil {
		t.Fatalf("count artifacts: %v", err)
	}
	if artifactCount != 0 {
		t.Errorf("failed run wrote %d artifact rows, want 0", artifactCount)
	}

	// The failed run itself is fully recorded.
	r, err := s.GetRun(runID)
	if err != nil {
		t.Fatalf("GetRun: %v", err)
	}
	if r.Status != StatusFailed || r.CacheHit || !r.FinishedAt.Valid {
		t.Errorf("failed run: status=%q cache_hit=%v finished=%v",
			r.Status, r.CacheHit, r.FinishedAt.Valid)
	}
	steps, err := s.ListSteps(runID)
	if err != nil || len(steps) != 1 || steps[0].Error != "unrelated histories" {
		t.Errorf("failed run steps: err=%v steps=%+v", err, steps)
	}
}
