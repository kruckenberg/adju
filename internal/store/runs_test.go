package store

import (
	"errors"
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
