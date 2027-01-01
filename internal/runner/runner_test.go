package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kruckenberg/adju/internal/codecrawl"
	"github.com/kruckenberg/adju/internal/store"
	"github.com/kruckenberg/adju/schemas"
)

func TestRunSuccessPersistsStepsAndArtifact(t *testing.T) {
	s := openTestStore(t)
	repo, baseSHA, featureSHA := createFeatureRepo(t)

	res, err := Run(context.Background(), s, Options{RepoPath: repo, BaseRef: "main", HeadRef: "feature"})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.Status != store.StatusOK {
		t.Fatalf("status = %q, want ok", res.Status)
	}
	if res.CacheHit {
		t.Error("first run should not be a cache hit")
	}
	if res.RunID <= 0 || res.ArtifactID <= 0 {
		t.Fatalf("run id %d, artifact id %d", res.RunID, res.ArtifactID)
	}
	if err := schemas.ValidateMetaV1(res.Payload); err != nil {
		t.Fatalf("payload invalid: %v", err)
	}
	if bytes.Contains(res.Payload, []byte(repo)) {
		t.Errorf("payload leaked machine-local repo path:\n%s", res.Payload)
	}

	var meta codecrawl.Meta
	if err := json.Unmarshal(res.Payload, &meta); err != nil {
		t.Fatalf("unmarshal payload: %v", err)
	}
	if meta.SchemaVersion != schemas.MetaV1Version {
		t.Errorf("schema_version = %q", meta.SchemaVersion)
	}
	if meta.MergeBaseSHA != baseSHA || meta.HeadSHA != featureSHA {
		t.Errorf("meta SHAs = %s..%s, want %s..%s", meta.MergeBaseSHA, meta.HeadSHA, baseSHA, featureSHA)
	}
	if len(meta.Files) != 2 || meta.Files[0].Path != "a.txt" || meta.Files[1].Path != "b.txt" {
		t.Fatalf("files = %+v", meta.Files)
	}
	if meta.Summary.FilesChanged != 2 || meta.Summary.Additions != 3 || meta.Summary.Deletions != 0 {
		t.Errorf("summary = %+v, want 2 files +3 -0", meta.Summary)
	}

	run := res.Run
	if run == nil {
		t.Fatal("Result.Run is nil")
	}
	if run.ID != res.RunID || run.Status != store.StatusOK || run.CacheHit {
		t.Errorf("run = %+v", run)
	}
	if run.RepoRoot != evalSymlinks(t, repo) {
		t.Errorf("repo_root = %q, want %q", run.RepoRoot, evalSymlinks(t, repo))
	}
	if run.BaseRef != "main" || run.HeadRef != "feature" {
		t.Errorf("requested refs = %q/%q", run.BaseRef, run.HeadRef)
	}
	if run.BaseTipSHA.String != baseSHA || run.MergeBaseSHA.String != baseSHA || run.HeadSHA.String != featureSHA {
		t.Errorf("run SHAs = %q/%q/%q, want %s/%s/%s",
			run.BaseTipSHA.String, run.MergeBaseSHA.String, run.HeadSHA.String, baseSHA, baseSHA, featureSHA)
	}
	if !run.FinishedAt.Valid || run.ExtractorVersion.String != codecrawl.ExtractorVersion {
		t.Errorf("run finalization: finished=%v extractor=%q", run.FinishedAt.Valid, run.ExtractorVersion.String)
	}
	if run.ArtifactID.Int64 != res.ArtifactID {
		t.Errorf("run artifact id = %d, want %d", run.ArtifactID.Int64, res.ArtifactID)
	}

	if got, want := stepNames(res.Steps), []string{StepResolveRefs, StepExtractMeta, StepValidateMeta}; !slicesEqual(got, want) {
		t.Fatalf("step names = %v, want %v", got, want)
	}
	for _, st := range res.Steps {
		if st.Status != store.StatusOK {
			t.Errorf("step %q status = %q, want ok", st.Name, st.Status)
		}
		if st.Error != "" {
			t.Errorf("step %q error = %q, want empty", st.Name, st.Error)
		}
		if st.StartedAt == "" || st.FinishedAt == "" || st.DurationMS < 0 {
			t.Errorf("step %q timing incomplete: %+v", st.Name, st)
		}
	}

	artifact, found, err := s.LookupArtifact(baseSHA, featureSHA, codecrawl.ExtractorVersion, schemas.MetaV1Version)
	if err != nil || !found {
		t.Fatalf("LookupArtifact: found=%v err=%v", found, err)
	}
	if artifact.ID != res.ArtifactID || artifact.Payload != string(res.Payload) {
		t.Errorf("artifact row mismatch: id=%d payloadEqual=%v", artifact.ID, artifact.Payload == string(res.Payload))
	}
	if artifact.SchemaVersion != schemas.MetaV1Version {
		t.Errorf("artifact schema_version = %q", artifact.SchemaVersion)
	}
}

func TestRunCacheHitForceAndFailedForceDoesNotClobber(t *testing.T) {
	s := openTestStore(t)
	repo, baseSHA, featureSHA := createFeatureRepo(t)
	ctx := context.Background()
	opts := Options{RepoPath: repo, BaseRef: "main", HeadRef: "feature"}

	first, err := Run(ctx, s, opts)
	if err != nil {
		t.Fatalf("first Run: %v", err)
	}
	if first.CacheHit || len(first.Steps) != 3 {
		t.Fatalf("first run cacheHit=%v steps=%d", first.CacheHit, len(first.Steps))
	}

	// Second run with identical SHAs reuses the cached artifact.
	second, err := Run(ctx, s, opts)
	if err != nil {
		t.Fatalf("second Run: %v", err)
	}
	if !second.CacheHit || second.Status != store.StatusOK {
		t.Errorf("second run status=%q cacheHit=%v, want ok/true", second.Status, second.CacheHit)
	}
	if second.ArtifactID != first.ArtifactID || !bytes.Equal(second.Payload, first.Payload) {
		t.Errorf("cache hit artifact/payload mismatch: id %d vs %d", second.ArtifactID, first.ArtifactID)
	}
	if second.Run == nil || !second.Run.CacheHit {
		t.Errorf("second run row cache_hit = %v", second.Run)
	}
	if len(second.Steps) != 1 || second.Steps[0].Name != StepResolveRefs || second.Steps[0].Status != store.StatusOK {
		t.Errorf("cache-hit steps = %+v, want only resolve_refs ok", second.Steps)
	}

	// A different clone at the same SHAs hits the same cache key (repo_root is
	// not part of the key or artifact).
	root := filepath.Dir(repo)
	clone := filepath.Join(root, "clone")
	runGitTest(t, root, "clone", "-q", repo, clone)
	cloneRes, err := Run(ctx, s, Options{RepoPath: clone, BaseRef: "main", HeadRef: "origin/feature"})
	if err != nil {
		t.Fatalf("clone Run: %v", err)
	}
	if !cloneRes.CacheHit || cloneRes.ArtifactID != first.ArtifactID {
		t.Errorf("clone cache hit = %v, artifact = %d (want %d)", cloneRes.CacheHit, cloneRes.ArtifactID, first.ArtifactID)
	}
	if cloneRes.Run.RepoRoot != evalSymlinks(t, clone) {
		t.Errorf("clone run repo_root = %q, want %q", cloneRes.Run.RepoRoot, evalSymlinks(t, clone))
	}

	// --force bypasses the cache lookup, re-extracts, and upserts the same row.
	forced, err := Run(ctx, s, Options{RepoPath: repo, BaseRef: "main", HeadRef: "feature", Force: true})
	if err != nil {
		t.Fatalf("forced Run: %v", err)
	}
	if forced.CacheHit || forced.Status != store.StatusOK {
		t.Errorf("forced run status=%q cacheHit=%v, want ok/false", forced.Status, forced.CacheHit)
	}
	if forced.ArtifactID != first.ArtifactID || !bytes.Equal(forced.Payload, first.Payload) {
		t.Errorf("forced run should upsert same artifact: id %d vs %d", forced.ArtifactID, first.ArtifactID)
	}
	if len(forced.Steps) != 3 {
		t.Errorf("forced run steps = %d, want 3", len(forced.Steps))
	}
	if forced.Run.CacheHit {
		t.Error("forced run row cache_hit should be false")
	}
	if n := artifactCount(t, s); n != 1 {
		t.Errorf("artifact count = %d, want 1", n)
	}

	// A forced run that fails validation must not overwrite the cached artifact.
	badHooks := defaultHooks
	badHooks.extractMeta = func(context.Context, string, string, string) ([]byte, error) {
		return []byte(`{"schema_version":"meta.v1"}`), nil
	}
	failedRes, failedErr := runWithHooks(ctx, s, Options{
		RepoPath: repo, BaseRef: "main", HeadRef: "feature", Force: true,
	}, badHooks)
	if failedErr == nil {
		t.Fatal("forced validation failure succeeded")
	}
	if failedRes == nil || failedRes.Status != store.StatusFailed {
		t.Fatalf("failed forced run result = %+v", failedRes)
	}
	if n := artifactCount(t, s); n != 1 {
		t.Errorf("artifact count after failed force = %d, want 1", n)
	}
	artifact, found, err := s.LookupArtifact(baseSHA, featureSHA, codecrawl.ExtractorVersion, schemas.MetaV1Version)
	if err != nil || !found {
		t.Fatalf("LookupArtifact after failed force: found=%v err=%v", found, err)
	}
	if artifact.Payload != string(first.Payload) {
		t.Error("failed forced run modified the cached artifact payload")
	}
	// Failed runs are never cached: the failed run points at no artifact.
	if failedRes.Run.Status != store.StatusFailed || failedRes.Run.ArtifactID.Valid {
		t.Errorf("failed run record = %+v", failedRes.Run)
	}
}

func TestRunEmptyDiff(t *testing.T) {
	s := openTestStore(t)
	repo := filepath.Join(t.TempDir(), "repo")
	initTestRepo(t, repo, "-b", "main")
	writeTestFile(t, repo, "a.txt", []byte("base\n"), 0o644)
	baseSHA := commitAllTest(t, repo, "base")

	res, err := Run(context.Background(), s, Options{RepoPath: repo, BaseRef: "main", HeadRef: "main"})
	if err != nil {
		t.Fatalf("Run empty diff: %v", err)
	}
	if res.Status != store.StatusOK || res.CacheHit {
		t.Errorf("status=%q cacheHit=%v, want ok/false", res.Status, res.CacheHit)
	}
	if err := schemas.ValidateMetaV1(res.Payload); err != nil {
		t.Fatalf("ValidateMetaV1: %v", err)
	}
	var meta codecrawl.Meta
	if err := json.Unmarshal(res.Payload, &meta); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(meta.Files) != 0 || meta.Summary != (codecrawl.Summary{}) {
		t.Errorf("empty diff meta = %+v", meta)
	}
	if meta.MergeBaseSHA != baseSHA || meta.HeadSHA != baseSHA {
		t.Errorf("empty diff SHAs = %s..%s, want %s", meta.MergeBaseSHA, meta.HeadSHA, baseSHA)
	}
	artifact, found, err := s.LookupArtifact(baseSHA, baseSHA, codecrawl.ExtractorVersion, schemas.MetaV1Version)
	if err != nil || !found {
		t.Errorf("empty diff artifact cached: found=%v err=%v", found, err)
	} else if artifact.ID != res.ArtifactID {
		t.Errorf("artifact id = %d, want %d", artifact.ID, res.ArtifactID)
	}
}

func TestRunFromSubdirectoryNormalizesRepoRoot(t *testing.T) {
	s := openTestStore(t)
	repo, baseSHA, featureSHA := createFeatureRepo(t)
	sub := filepath.Join(repo, "nested", "deep")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatalf("mkdir subdir: %v", err)
	}

	res, err := Run(context.Background(), s, Options{RepoPath: sub, BaseRef: "main", HeadRef: "feature"})
	if err != nil {
		t.Fatalf("Run from subdir: %v", err)
	}
	if res.Status != store.StatusOK {
		t.Errorf("status = %q", res.Status)
	}
	if res.Run.RepoRoot != evalSymlinks(t, repo) {
		t.Errorf("repo_root = %q, want git root %q", res.Run.RepoRoot, evalSymlinks(t, repo))
	}
	if res.Run.BaseTipSHA.String != baseSHA || res.Run.HeadSHA.String != featureSHA {
		t.Errorf("run SHAs = %q/%q, want %s/%s", res.Run.BaseTipSHA.String, res.Run.HeadSHA.String, baseSHA, featureSHA)
	}
	if err := schemas.ValidateMetaV1(res.Payload); err != nil {
		t.Fatalf("payload invalid: %v", err)
	}
}

func TestRunDefaultBaseResolution(t *testing.T) {
	s := openTestStore(t)
	repo, baseSHA, featureSHA := createFeatureRepo(t)

	res, err := Run(context.Background(), s, Options{RepoPath: repo, BaseRef: "", HeadRef: "feature"})
	if err != nil {
		t.Fatalf("Run with default base: %v", err)
	}
	if res.Refs == nil || res.Refs.BaseRef != "main" {
		t.Fatalf("resolved refs = %+v, want default base main", res.Refs)
	}
	if res.Run.BaseRef != "" {
		t.Errorf("stored requested base_ref = %q, want empty (auto)", res.Run.BaseRef)
	}
	if res.Run.BaseTipSHA.String != baseSHA || res.Run.MergeBaseSHA.String != baseSHA || res.Run.HeadSHA.String != featureSHA {
		t.Errorf("run SHAs = %q/%q/%q", res.Run.BaseTipSHA.String, res.Run.MergeBaseSHA.String, res.Run.HeadSHA.String)
	}
	if res.Status != store.StatusOK {
		t.Errorf("status = %q", res.Status)
	}
}

func TestRunFailureCasesPersistFailedRuns(t *testing.T) {
	ctx := context.Background()

	t.Run("unrelated histories", func(t *testing.T) {
		s := openTestStore(t)
		repo := filepath.Join(t.TempDir(), "repo")
		initTestRepo(t, repo, "-b", "main")
		writeTestFile(t, repo, "main.txt", []byte("main\n"), 0o644)
		commitAllTest(t, repo, "main root")
		runGitTest(t, repo, "checkout", "-q", "--orphan", "other")
		runGitTest(t, repo, "rm", "-rfq", ".")
		writeTestFile(t, repo, "other.txt", []byte("other\n"), 0o644)
		commitAllTest(t, repo, "other root")

		res, err := Run(ctx, s, Options{RepoPath: repo, BaseRef: "main", HeadRef: "other"})
		assertFailedRun(t, s, res, err, codecrawl.ErrUnrelatedHistories, "unrelated")
		if res.Run.MergeBaseSHA.Valid {
			t.Errorf("failed resolve_refs should leave merge_base_sha NULL, got %q", res.Run.MergeBaseSHA.String)
		}
	})

	t.Run("shallow clone missing merge-base", func(t *testing.T) {
		s := openTestStore(t)
		root := t.TempDir()
		upstream := filepath.Join(root, "upstream")
		initTestRepo(t, upstream, "-b", "main")
		writeTestFile(t, upstream, "base.txt", []byte("base\n"), 0o644)
		commitAllTest(t, upstream, "base")
		runGitTest(t, upstream, "checkout", "-q", "-b", "feature")
		writeTestFile(t, upstream, "f1.txt", []byte("f1\n"), 0o644)
		commitAllTest(t, upstream, "feature one")
		writeTestFile(t, upstream, "f2.txt", []byte("f2\n"), 0o644)
		commitAllTest(t, upstream, "feature two")

		shallow := filepath.Join(root, "shallow")
		runGitTest(t, root, "clone", "-q", "--depth", "1", "--no-single-branch",
			"file://"+filepath.ToSlash(upstream), shallow)

		res, err := Run(ctx, s, Options{RepoPath: shallow, BaseRef: "main", HeadRef: "origin/feature"})
		assertFailedRun(t, s, res, err, codecrawl.ErrShallowMissingMergeBase, "shallow")
		if res.Run.RepoRoot != evalSymlinks(t, shallow) {
			t.Errorf("repo_root = %q, want %q", res.Run.RepoRoot, evalSymlinks(t, shallow))
		}
	})

	t.Run("bare repository", func(t *testing.T) {
		s := openTestStore(t)
		upstream, _, _ := createFeatureRepo(t)
		bare := filepath.Join(t.TempDir(), "repo.git")
		runGitTest(t, filepath.Dir(bare), "clone", "-q", "--bare", upstream, bare)

		res, err := Run(ctx, s, Options{RepoPath: bare, BaseRef: "main", HeadRef: "feature"})
		assertFailedRun(t, s, res, err, codecrawl.ErrBareRepository, "bare")
		if res.Run.RepoRoot != evalSymlinks(t, bare) {
			t.Errorf("bare repo_root = %q, want %q", res.Run.RepoRoot, evalSymlinks(t, bare))
		}
	})

	t.Run("not a repository", func(t *testing.T) {
		s := openTestStore(t)
		dir := t.TempDir()
		res, err := Run(ctx, s, Options{RepoPath: dir, BaseRef: "main", HeadRef: "HEAD"})
		assertFailedRun(t, s, res, err, codecrawl.ErrNotRepository, "not a git repository")
		if res.Run.RepoRoot != evalSymlinks(t, dir) {
			t.Errorf("non-repo repo_root = %q, want %q", res.Run.RepoRoot, evalSymlinks(t, dir))
		}
	})

	t.Run("invalid ref", func(t *testing.T) {
		s := openTestStore(t)
		repo, _, _ := createFeatureRepo(t)
		res, err := Run(ctx, s, Options{RepoPath: repo, BaseRef: "no-such-base", HeadRef: "feature"})
		assertFailedRun(t, s, res, err, codecrawl.ErrRefNotFound, "no-such-base")
	})
}

func TestRunSchemaValidationFailurePersistsFailedRunOnly(t *testing.T) {
	ctx := context.Background()
	repo, baseSHA, featureSHA := createFeatureRepo(t)

	t.Run("invalid schema payload", func(t *testing.T) {
		s := openTestStore(t)
		h := defaultHooks
		h.extractMeta = func(context.Context, string, string, string) ([]byte, error) {
			return []byte(`{"schema_version":"meta.v1"}`), nil
		}
		res, err := runWithHooks(ctx, s, Options{RepoPath: repo, BaseRef: "main", HeadRef: "feature"}, h)
		if err == nil {
			t.Fatal("expected validation failure")
		}
		if !strings.Contains(err.Error(), "meta.v1 validation failed") {
			t.Errorf("err = %v, want meta.v1 validation failed", err)
		}
		if res == nil || res.Status != store.StatusFailed || res.Payload != nil {
			t.Fatalf("result = %+v, want failed without payload", res)
		}
		assertSteps(t, res.Steps, []string{StepResolveRefs, StepExtractMeta, StepValidateMeta},
			[]store.RunStatus{store.StatusOK, store.StatusOK, store.StatusFailed})
		if res.Steps[2].Error == "" || !strings.Contains(res.Steps[2].Error, "validation") {
			t.Errorf("validate_meta error = %q", res.Steps[2].Error)
		}
		run, gerr := s.GetRun(res.RunID)
		if gerr != nil {
			t.Fatalf("GetRun: %v", gerr)
		}
		if run.Status != store.StatusFailed || !run.FinishedAt.Valid || run.ArtifactID.Valid {
			t.Errorf("persisted run = %+v, want failed without artifact", run)
		}
		if run.BaseTipSHA.String != baseSHA || run.HeadSHA.String != featureSHA {
			t.Errorf("resolved SHAs should persist on failed validation run: %+v", run)
		}
		if n := artifactCount(t, s); n != 0 {
			t.Errorf("artifact count = %d, want 0 (validation must fail before persistence)", n)
		}
		if _, found, lerr := s.LookupArtifact(baseSHA, featureSHA, codecrawl.ExtractorVersion, schemas.MetaV1Version); lerr != nil || found {
			t.Errorf("artifact lookup after validation failure: found=%v err=%v", found, lerr)
		}
	})

	t.Run("payload SHA coherence mismatch", func(t *testing.T) {
		s := openTestStore(t)
		h := defaultHooks
		h.extractMeta = func(_ context.Context, _ string, mergeBaseSHA, headSHA string) ([]byte, error) {
			// Schema-valid payload whose SHAs are swapped relative to the run.
			meta := codecrawl.Meta{
				SchemaVersion: schemas.MetaV1Version,
				MergeBaseSHA:  headSHA,
				HeadSHA:       mergeBaseSHA,
				Files:         []codecrawl.File{},
			}
			return json.Marshal(meta)
		}
		res, err := runWithHooks(ctx, s, Options{RepoPath: repo, BaseRef: "main", HeadRef: "feature"}, h)
		if err == nil {
			t.Fatal("expected coherence failure")
		}
		if !strings.Contains(err.Error(), "coherence") {
			t.Errorf("err = %v, want coherence error", err)
		}
		assertFailedRunState(t, s, res)
		assertSteps(t, res.Steps, []string{StepResolveRefs, StepExtractMeta, StepValidateMeta},
			[]store.RunStatus{store.StatusOK, store.StatusOK, store.StatusFailed})
		if n := artifactCount(t, s); n != 0 {
			t.Errorf("artifact count = %d, want 0", n)
		}
	})

	t.Run("extraction error", func(t *testing.T) {
		s := openTestStore(t)
		h := defaultHooks
		h.extractMeta = func(context.Context, string, string, string) ([]byte, error) {
			return nil, errors.New("synthetic extraction boom")
		}
		res, err := runWithHooks(ctx, s, Options{RepoPath: repo, BaseRef: "main", HeadRef: "feature"}, h)
		if err == nil || !strings.Contains(err.Error(), "synthetic extraction boom") {
			t.Fatalf("err = %v, want extraction boom", err)
		}
		assertFailedRunState(t, s, res)
		assertSteps(t, res.Steps, []string{StepResolveRefs, StepExtractMeta},
			[]store.RunStatus{store.StatusOK, store.StatusFailed})
		if !strings.Contains(res.Steps[1].Error, "synthetic extraction boom") {
			t.Errorf("extract_meta error = %q", res.Steps[1].Error)
		}
		if n := artifactCount(t, s); n != 0 {
			t.Errorf("artifact count = %d, want 0", n)
		}
	})
}

func assertFailedRun(t *testing.T, s *store.Store, res *Result, err error, wantErr error, wantSubstr string) {
	t.Helper()
	if err == nil {
		t.Fatal("expected Run to fail")
	}
	if !errors.Is(err, wantErr) {
		t.Fatalf("err = %v, want %v", err, wantErr)
	}
	if !strings.Contains(strings.ToLower(err.Error()), strings.ToLower(wantSubstr)) {
		t.Errorf("err = %q, want diagnostic containing %q", err, wantSubstr)
	}
	assertFailedRunState(t, s, res)
	if len(res.Steps) != 1 || res.Steps[0].Name != StepResolveRefs || res.Steps[0].Status != store.StatusFailed {
		t.Errorf("steps = %+v, want single failed resolve_refs", res.Steps)
	}
	if res.Steps[0].Error == "" || !strings.Contains(strings.ToLower(res.Steps[0].Error), strings.ToLower(wantSubstr)) {
		t.Errorf("resolve_refs step error = %q, want diagnostic containing %q", res.Steps[0].Error, wantSubstr)
	}
	if n := artifactCount(t, s); n != 0 {
		t.Errorf("artifact count = %d, want 0", n)
	}
}

func assertFailedRunState(t *testing.T, s *store.Store, res *Result) {
	t.Helper()
	if res == nil {
		t.Fatal("Result is nil for failed run")
	}
	if res.RunID <= 0 || res.Status != store.StatusFailed {
		t.Fatalf("failed result: id=%d status=%q", res.RunID, res.Status)
	}
	if res.Run == nil {
		t.Fatal("failed Result.Run is nil")
	}
	if res.Run.ID != res.RunID || res.Run.Status != store.StatusFailed {
		t.Errorf("Result.Run = %+v", res.Run)
	}
	if !res.Run.FinishedAt.Valid {
		t.Error("failed run has no finished_at")
	}
	run, err := s.GetRun(res.RunID)
	if err != nil {
		t.Fatalf("GetRun: %v", err)
	}
	if run.Status != store.StatusFailed || !run.FinishedAt.Valid {
		t.Errorf("persisted failed run = %+v", run)
	}
}

func assertSteps(t *testing.T, steps []store.Step, wantNames []string, wantStatuses []store.RunStatus) {
	t.Helper()
	if got := stepNames(steps); !slicesEqual(got, wantNames) {
		t.Fatalf("step names = %v, want %v", got, wantNames)
	}
	for i, st := range steps {
		if st.Status != wantStatuses[i] {
			t.Errorf("step %q status = %q, want %q", st.Name, st.Status, wantStatuses[i])
		}
		if st.StartedAt == "" {
			t.Errorf("step %q missing started_at", st.Name)
		}
		if wantStatuses[i] == store.StatusFailed && st.Error == "" {
			t.Errorf("step %q failed without error text", st.Name)
		}
	}
}

func stepNames(steps []store.Step) []string {
	names := make([]string, len(steps))
	for i, st := range steps {
		names[i] = st.Name
	}
	return names
}

func slicesEqual(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func artifactCount(t *testing.T, s *store.Store) int {
	t.Helper()
	var n int
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM artifacts`).Scan(&n); err != nil {
		t.Fatalf("count artifacts: %v", err)
	}
	return n
}
