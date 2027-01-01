package store

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestOpenRejectsInvalidPaths(t *testing.T) {
	for _, path := range []string{"", ":memory:"} {
		if _, err := Open(path); !errors.Is(err, ErrInvalidPath) {
			t.Errorf("Open(%q): err=%v, want ErrInvalidPath", path, err)
		}
	}
}

// TestOpenEscapesPathSpecials pins the DSN encoding: a path containing
// characters that are URL query separators (?, #) or escape markers (%) must
// round-trip to a file with exactly that name, not collide onto another.
func TestOpenEscapesPathSpecials(t *testing.T) {
	name := "with ?#%.db"
	path := filepath.Join(t.TempDir(), name)

	s, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("close store: %v", err)
	}

	if _, err := os.Stat(path); err != nil {
		t.Fatalf("stat %q: %v", name, err)
	}

	// Reopening the same literal path hits the same database (migrations
	// already applied), proving the encoding is stable and injective enough.
	s2, err := Open(path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	if err := s2.Close(); err != nil {
		t.Fatalf("close reopened store: %v", err)
	}
}

func TestNewerSchemaRejected(t *testing.T) {
	path := filepath.Join(t.TempDir(), "future.db")

	s, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if _, err := s.DB.Exec(`INSERT INTO schema_migrations (version) VALUES (99)`); err != nil {
		t.Fatalf("bump version: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("close store: %v", err)
	}

	_, err = Open(path)
	if err == nil || !strings.Contains(err.Error(), "v99") {
		t.Errorf("reopen newer-schema db: err=%v, want 'newer ... v99' error", err)
	}
}

// TestTerminalTransitionsRejected pins the lifecycle guards: terminal runs
// and finished steps cannot be re-finished or resurrected, and the error
// distinguishes a wrong state from a missing row.
func TestTerminalTransitionsRejected(t *testing.T) {
	s := openTest(t)

	runID, err := s.CreateRun("/repos/adju", "origin/HEAD", "HEAD")
	if err != nil {
		t.Fatalf("CreateRun: %v", err)
	}
	if _, err := s.FinalizeRunWithArtifact(runID, "mb", "hd", "v1", "meta.v1", `{}`); err != nil {
		t.Fatalf("FinalizeRunWithArtifact: %v", err)
	}

	for _, tc := range []struct {
		name string
		call func() error
	}{
		{"SetRunStatus on terminal run", func() error {
			return s.SetRunStatus(runID, StatusFailed)
		}},
		{"FinalizeRunWithArtifact on terminal run", func() error {
			_, err := s.FinalizeRunWithArtifact(runID, "mb", "hd", "v1", "meta.v1", `{}`)
			return err
		}},
		{"FinalizeRunFromCache on terminal run", func() error {
			return s.FinalizeRunFromCache(runID, 1, "v1")
		}},
	} {
		if err := tc.call(); !errors.Is(err, ErrInvalidTransition) {
			t.Errorf("%s: err=%v, want ErrInvalidTransition", tc.name, err)
		}
	}

	// The same guards distinguish a missing row from a wrong state.
	if err := s.SetRunStatus(9999, StatusOK); !errors.Is(err, ErrNotFound) {
		t.Errorf("SetRunStatus on missing run: err=%v, want ErrNotFound", err)
	}
	if _, err := s.ListSteps(9999); !errors.Is(err, ErrNotFound) {
		t.Errorf("ListSteps on missing run: err=%v, want ErrNotFound", err)
	}

	// Steps: only running steps finish, and never as running.
	runID2, _ := s.CreateRun("/repos/adju", "origin/HEAD", "HEAD")
	if err := s.RecordStepStart(runID2, "resolve_refs"); err != nil {
		t.Fatalf("RecordStepStart: %v", err)
	}
	if err := s.FinishStep(runID2, "resolve_refs", StatusOK, ""); err != nil {
		t.Fatalf("FinishStep: %v", err)
	}
	if err := s.FinishStep(runID2, "resolve_refs", StatusFailed, "again"); !errors.Is(err, ErrInvalidTransition) {
		t.Errorf("double finish: err=%v, want ErrInvalidTransition", err)
	}
	if err := s.RecordStepStart(runID2, "extract_meta"); err != nil {
		t.Fatalf("RecordStepStart: %v", err)
	}
	if err := s.FinishStep(runID2, "extract_meta", StatusRunning, ""); !errors.Is(err, ErrInvalidTransition) {
		t.Errorf("finish as running: err=%v, want ErrInvalidTransition", err)
	}
}

// TestTerminalRunRejectsRefAndStepWrites pins the lifecycle guard on every
// run-scoped write: once a run is terminal (ok or failed), its SHAs cannot be
// overwritten, new steps cannot be added, and a still-running step cannot be
// finished.
func TestTerminalRunRejectsRefAndStepWrites(t *testing.T) {
	for _, tc := range []struct {
		name   string
		finish func(*testing.T, *Store, int64)
	}{
		{
			name: "ok",
			finish: func(t *testing.T, s *Store, runID int64) {
				t.Helper()
				if _, err := s.FinalizeRunWithArtifact(runID, "mb", "hd", "v1", "meta.v1", `{}`); err != nil {
					t.Fatalf("FinalizeRunWithArtifact: %v", err)
				}
			},
		},
		{
			name: "failed",
			finish: func(t *testing.T, s *Store, runID int64) {
				t.Helper()
				if err := s.SetRunStatus(runID, StatusFailed); err != nil {
					t.Fatalf("SetRunStatus: %v", err)
				}
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := openTest(t)
			runID, err := s.CreateRun("/repos/adju", "origin/HEAD", "HEAD")
			if err != nil {
				t.Fatalf("CreateRun: %v", err)
			}
			if err := s.ResolveRunRefs(runID, "base-tip", "mb", "hd"); err != nil {
				t.Fatalf("ResolveRunRefs: %v", err)
			}
			// Leave one step running so we can prove step completion also
			// honors the parent run's state after finalization.
			if err := s.RecordStepStart(runID, "extract_meta"); err != nil {
				t.Fatalf("RecordStepStart: %v", err)
			}

			tc.finish(t, s, runID)

			if err := s.ResolveRunRefs(runID, "evil-base", "evil-mb", "evil-hd"); !errors.Is(err, ErrInvalidTransition) {
				t.Errorf("ResolveRunRefs on terminal run: err=%v, want ErrInvalidTransition", err)
			}
			r, err := s.GetRun(runID)
			if err != nil {
				t.Fatalf("GetRun: %v", err)
			}
			if r.BaseTipSHA.String != "base-tip" || r.MergeBaseSHA.String != "mb" || r.HeadSHA.String != "hd" {
				t.Errorf("terminal run SHAs changed: base_tip=%q merge_base=%q head=%q",
					r.BaseTipSHA.String, r.MergeBaseSHA.String, r.HeadSHA.String)
			}

			if err := s.RecordStepStart(runID, "late_step"); !errors.Is(err, ErrInvalidTransition) {
				t.Errorf("RecordStepStart on terminal run: err=%v, want ErrInvalidTransition", err)
			}
			if err := s.FinishStep(runID, "extract_meta", StatusOK, ""); !errors.Is(err, ErrInvalidTransition) {
				t.Errorf("FinishStep on terminal run: err=%v, want ErrInvalidTransition", err)
			}

			steps, err := s.ListSteps(runID)
			if err != nil {
				t.Fatalf("ListSteps: %v", err)
			}
			if len(steps) != 1 || steps[0].Name != "extract_meta" {
				t.Fatalf("terminal run steps = %+v, want only extract_meta", steps)
			}
			if steps[0].Status != StatusRunning || steps[0].FinishedAt != "" || steps[0].DurationMS != 0 || steps[0].Error != "" {
				t.Errorf("terminal run step mutated: %+v", steps[0])
			}
		})
	}

	// Missing runs are still ErrNotFound, not ErrInvalidTransition.
	s := openTest(t)
	if err := s.ResolveRunRefs(9999, "a", "b", "c"); !errors.Is(err, ErrNotFound) {
		t.Errorf("ResolveRunRefs on missing run: err=%v, want ErrNotFound", err)
	}
	if err := s.RecordStepStart(9999, "resolve_refs"); !errors.Is(err, ErrNotFound) {
		t.Errorf("RecordStepStart on missing run: err=%v, want ErrNotFound", err)
	}
}

func TestForeignKeyEnforcement(t *testing.T) {
	s := openTest(t)

	if _, err := s.DB.Exec(`INSERT INTO steps (run_id, name) VALUES (999, 'ghost')`); err == nil {
		t.Error("step insert with unknown run_id accepted")
	}

	runID, _ := s.CreateRun("/repos/adju", "origin/HEAD", "HEAD")
	if _, err := s.DB.Exec(`UPDATE runs SET artifact_id = 999 WHERE id = ?`, runID); err == nil {
		t.Error("run link to unknown artifact accepted")
	}
}
