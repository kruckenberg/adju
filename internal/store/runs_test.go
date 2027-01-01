package store

import (
	"errors"
	"strings"
	"testing"
)

func TestRunLifecycleAndSteps(t *testing.T) {
	s := openTest(t)

	runID, err := s.CreateRun("/repos/adju", "origin/HEAD", "HEAD")
	if err != nil {
		t.Fatalf("CreateRun: %v", err)
	}

	// Created before ref resolution: SHAs absent, status running.
	r, err := s.GetRun(runID)
	if err != nil {
		t.Fatalf("GetRun: %v", err)
	}
	if r.Status != StatusRunning {
		t.Errorf("status = %q, want running", r.Status)
	}
	if r.MergeBaseSHA.Valid || r.FinishedAt.Valid {
		t.Errorf("new run should have no SHAs or finish time: %+v", r)
	}

	if err := s.ResolveRunRefs(runID, "a1", "b2", "c3"); err != nil {
		t.Fatalf("ResolveRunRefs: %v", err)
	}

	if err := s.RecordStepStart(runID, "resolve_refs"); err != nil {
		t.Fatalf("RecordStepStart: %v", err)
	}
	if err := s.FinishStep(runID, "resolve_refs", StatusOK, ""); err != nil {
		t.Fatalf("FinishStep: %v", err)
	}
	if err := s.RecordStepStart(runID, "validate_meta"); err != nil {
		t.Fatalf("RecordStepStart: %v", err)
	}
	if err := s.FinishStep(runID, "validate_meta", StatusFailed, "schema violation"); err != nil {
		t.Fatalf("FinishStep: %v", err)
	}

	if err := s.SetRunStatus(runID, StatusFailed); err != nil {
		t.Fatalf("SetRunStatus: %v", err)
	}

	r, err = s.GetRun(runID)
	if err != nil {
		t.Fatalf("GetRun after finish: %v", err)
	}
	if r.Status != StatusFailed || !r.FinishedAt.Valid {
		t.Errorf("terminal run: status=%q finished=%v", r.Status, r.FinishedAt.Valid)
	}
	if got, want := r.MergeBaseSHA.String, "b2"; got != want {
		t.Errorf("merge_base_sha = %q, want %q", got, want)
	}

	steps, err := s.ListSteps(runID)
	if err != nil {
		t.Fatalf("ListSteps: %v", err)
	}
	if len(steps) != 2 {
		t.Fatalf("got %d steps, want 2", len(steps))
	}
	if steps[0].Name != "resolve_refs" || steps[0].Status != StatusOK || steps[0].Error != "" {
		t.Errorf("step 0 = %+v", steps[0])
	}
	if steps[1].Name != "validate_meta" || steps[1].Status != StatusFailed || steps[1].Error != "schema violation" {
		t.Errorf("step 1 = %+v", steps[1])
	}

	// Unknown ids must not silently succeed.
	if err := s.SetRunStatus(9999, StatusOK); !errors.Is(err, ErrNotFound) {
		t.Errorf("SetRunStatus on missing run: err=%v, want ErrNotFound", err)
	}
	if err := s.FinishStep(runID, "nope", StatusOK, ""); !errors.Is(err, ErrNotFound) {
		t.Errorf("FinishStep on missing step: err=%v, want ErrNotFound", err)
	}

	// Duplicate step name within a run is rejected by the UNIQUE constraint.
	if err := s.RecordStepStart(runID, "resolve_refs"); err == nil {
		t.Errorf("duplicate step name accepted")
	}
}

// TestInvalidStatusRejected pins up-front status validation: every
// status-taking API returns the typed sentinel naming the bad value and
// performs no write.
func TestInvalidStatusRejected(t *testing.T) {
	s := openTest(t)
	runID, err := s.CreateRun("/repos/adju", "origin/HEAD", "HEAD")
	if err != nil {
		t.Fatalf("CreateRun: %v", err)
	}
	if err := s.RecordStepStart(runID, "extract_meta"); err != nil {
		t.Fatalf("RecordStepStart: %v", err)
	}

	for _, bad := range []RunStatus{"", "bogus"} {
		quoted := `"` + string(bad) + `"`
		err := s.SetRunStatus(runID, bad)
		if !errors.Is(err, ErrInvalidStatus) {
			t.Errorf("SetRunStatus(%q): err=%v, want ErrInvalidStatus", bad, err)
		}
		if !strings.Contains(err.Error(), quoted) {
			t.Errorf("SetRunStatus(%q): err=%v does not name offending value %s", bad, err, quoted)
		}

		err = s.FinishStep(runID, "extract_meta", bad, "boom")
		if !errors.Is(err, ErrInvalidStatus) {
			t.Errorf("FinishStep(%q): err=%v, want ErrInvalidStatus", bad, err)
		}
		if !strings.Contains(err.Error(), quoted) {
			t.Errorf("FinishStep(%q): err=%v does not name offending value %s", bad, err, quoted)
		}
	}

	r, err := s.GetRun(runID)
	if err != nil {
		t.Fatalf("GetRun: %v", err)
	}
	if r.Status != StatusRunning || r.FinishedAt.Valid {
		t.Errorf("run mutated by invalid status: status=%q finished=%v", r.Status, r.FinishedAt.Valid)
	}

	steps, err := s.ListSteps(runID)
	if err != nil {
		t.Fatalf("ListSteps: %v", err)
	}
	if len(steps) != 1 || steps[0].Status != StatusRunning ||
		steps[0].FinishedAt != "" || steps[0].DurationMS != 0 || steps[0].Error != "" {
		t.Errorf("step mutated by invalid status: %+v", steps)
	}
}
