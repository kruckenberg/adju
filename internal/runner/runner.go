// Package runner executes the sequential adju metadata pipeline
// (resolve_refs -> extract_meta -> validate_meta), persists run and step
// history in the store, and caches validated meta.v1 artifacts by
// (merge_base_sha, head_sha, extractor_version, schema_version).
package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/kruckenberg/adju/internal/codecrawl"
	"github.com/kruckenberg/adju/internal/store"
	"github.com/kruckenberg/adju/schemas"
)

// Pipeline step names recorded in the steps table.
const (
	StepResolveRefs  = "resolve_refs"
	StepExtractMeta  = "extract_meta"
	StepValidateMeta = "validate_meta"
)

const maxStepErrorLen = 500

// Options configures one pipeline invocation.
type Options struct {
	// RepoPath is any path inside the target repository (empty means ".").
	RepoPath string
	// BaseRef is the requested review base ref. Empty requests automatic
	// default base resolution (local origin/HEAD, then main, then master).
	// The requested value is what gets stored on the run record; the resolved
	// ref name is available in Result.Refs.BaseRef.
	BaseRef string
	// HeadRef is the requested head ref. Empty defaults to "HEAD".
	HeadRef string
	// Force bypasses the artifact cache lookup and re-extracts, upserting the
	// artifact for the cache key on success.
	Force bool
}

// Result describes a completed or failed run. A Result is returned for any
// failure after the run row was created, so callers can surface the run ID
// and persisted diagnostics alongside the error.
type Result struct {
	RunID      int64
	Status     store.RunStatus
	Run        *store.Run
	Steps      []store.Step
	Refs       *codecrawl.Refs
	ArtifactID int64
	CacheHit   bool
	Payload    []byte
}

// hooks holds the pipeline dependencies; tests substitute them to exercise
// validation and extraction failures deterministically.
type hooks struct {
	resolveRefs  func(context.Context, codecrawl.Request) (*codecrawl.Refs, error)
	extractMeta  func(context.Context, string, string, string) ([]byte, error)
	validateMeta func([]byte) error
}

var defaultHooks = hooks{
	resolveRefs:  codecrawl.ResolveRefs,
	extractMeta:  codecrawl.ExtractMeta,
	validateMeta: schemas.ValidateMetaV1,
}

// Run executes the pipeline for opts and returns the persisted run result. The
// run row is created before resolve_refs so every invariant failure leaves a
// failed run with step records. Failed runs are never cached.
func Run(ctx context.Context, s *store.Store, opts Options) (*Result, error) {
	return runWithHooks(ctx, s, opts, defaultHooks)
}

func runWithHooks(ctx context.Context, s *store.Store, opts Options, h hooks) (*Result, error) {
	if s == nil {
		return nil, errors.New("runner: nil store")
	}
	opts = normalizeOptions(opts)

	repoRoot := codecrawl.NormalizeRepoRoot(ctx, opts.RepoPath)
	runID, err := s.CreateRun(repoRoot, opts.BaseRef, opts.HeadRef)
	if err != nil {
		return nil, fmt.Errorf("runner: create run: %w", err)
	}
	p := &pipeline{store: s, hooks: h}

	var refs *codecrawl.Refs
	err = p.step(runID, StepResolveRefs, func() error {
		resolved, rerr := h.resolveRefs(ctx, codecrawl.Request{
			RepoPath: opts.RepoPath,
			BaseRef:  opts.BaseRef,
			HeadRef:  opts.HeadRef,
		})
		if rerr != nil {
			return rerr
		}
		if rerr := s.ResolveRunRefs(runID, resolved.BaseTipSHA, resolved.MergeBaseSHA, resolved.HeadSHA); rerr != nil {
			return rerr
		}
		refs = resolved
		return nil
	})
	if err != nil {
		return p.fail(runID, refs, err)
	}

	if !opts.Force {
		artifact, found, lerr := s.LookupArtifact(
			refs.MergeBaseSHA, refs.HeadSHA, codecrawl.ExtractorVersion, schemas.MetaV1Version,
		)
		if lerr != nil {
			return p.fail(runID, refs, fmt.Errorf("runner: cache lookup: %w", lerr))
		}
		if found {
			if ferr := s.FinalizeRunFromCache(runID, artifact.ID, codecrawl.ExtractorVersion); ferr != nil {
				return p.fail(runID, refs, fmt.Errorf("runner: finalize cached run: %w", ferr))
			}
			res := &Result{
				RunID:      runID,
				ArtifactID: artifact.ID,
				CacheHit:   true,
				Payload:    []byte(artifact.Payload),
			}
			return p.loadResult(runID, refs, res, nil)
		}
	}

	var payload []byte
	if err = p.step(runID, StepExtractMeta, func() error {
		data, eerr := h.extractMeta(ctx, refs.RepoRoot, refs.MergeBaseSHA, refs.HeadSHA)
		if eerr != nil {
			return eerr
		}
		payload = data
		return nil
	}); err != nil {
		return p.fail(runID, refs, err)
	}

	var schemaVersion string
	if err = p.step(runID, StepValidateMeta, func() error {
		if verr := h.validateMeta(payload); verr != nil {
			return verr
		}
		sv, cerr := checkMetaCoherence(payload, refs)
		if cerr != nil {
			return cerr
		}
		schemaVersion = sv
		return nil
	}); err != nil {
		// Schema validation fails the run before artifact persistence.
		return p.fail(runID, refs, err)
	}

	artifactID, err := s.FinalizeRunWithArtifact(
		runID, refs.MergeBaseSHA, refs.HeadSHA,
		codecrawl.ExtractorVersion, schemaVersion, string(payload),
	)
	if err != nil {
		return p.fail(runID, refs, fmt.Errorf("runner: finalize run: %w", err))
	}

	res := &Result{
		RunID:      runID,
		ArtifactID: artifactID,
		Payload:    payload,
	}
	return p.loadResult(runID, refs, res, nil)
}

func normalizeOptions(opts Options) Options {
	if opts.RepoPath == "" {
		opts.RepoPath = "."
	}
	if opts.HeadRef == "" {
		opts.HeadRef = codecrawl.DefaultHeadRef
	}
	return opts
}

type pipeline struct {
	store *store.Store
	hooks hooks
}

// step records a running step, executes fn, and finishes the step with the
// resulting status/error. Step records must be finished while the run is
// still running (the store rejects writes to terminal runs).
func (p *pipeline) step(runID int64, name string, fn func() error) error {
	if err := p.store.RecordStepStart(runID, name); err != nil {
		return err
	}
	if err := fn(); err != nil {
		if ferr := p.store.FinishStep(runID, name, store.StatusFailed, shortError(err)); ferr != nil {
			return errors.Join(err, ferr)
		}
		return err
	}
	if err := p.store.FinishStep(runID, name, store.StatusOK, ""); err != nil {
		return err
	}
	return nil
}

// fail marks the run failed and returns the error alongside the persisted
// result. Any still-running step has already been finished by step().
func (p *pipeline) fail(runID int64, refs *codecrawl.Refs, cause error) (*Result, error) {
	if err := p.store.SetRunStatus(runID, store.StatusFailed); err != nil && !errors.Is(err, store.ErrInvalidTransition) {
		cause = errors.Join(cause, fmt.Errorf("runner: mark run %d failed: %w", runID, err))
	}
	res := &Result{RunID: runID, Status: store.StatusFailed}
	return p.loadResult(runID, refs, res, cause)
}

// loadResult reloads the persisted run and steps for the Result. When cause is
// nil, reload failures become the returned error.
func (p *pipeline) loadResult(runID int64, refs *codecrawl.Refs, res *Result, cause error) (*Result, error) {
	res.RunID = runID
	res.Refs = refs
	if run, err := p.store.GetRun(runID); err != nil {
		if cause == nil {
			cause = fmt.Errorf("runner: load run %d: %w", runID, err)
		}
	} else {
		res.Run = run
		res.Status = run.Status
	}
	if steps, err := p.store.ListSteps(runID); err != nil {
		if cause == nil {
			cause = fmt.Errorf("runner: list steps for run %d: %w", runID, err)
		}
	} else {
		res.Steps = steps
	}
	return res, cause
}

// metaHeader is the subset of the artifact needed to derive cache key fields
// from the validated payload itself.
type metaHeader struct {
	SchemaVersion string `json:"schema_version"`
	MergeBaseSHA  string `json:"merge_base_sha"`
	HeadSHA       string `json:"head_sha"`
}

// checkMetaCoherence enforces the store's artifact key contract: every key
// field passed to FinalizeRunWithArtifact is derived from the validated
// payload and matches the resolved SHAs.
func checkMetaCoherence(payload []byte, refs *codecrawl.Refs) (string, error) {
	var h metaHeader
	if err := json.Unmarshal(payload, &h); err != nil {
		return "", fmt.Errorf("meta.v1 coherence check: %w", err)
	}
	if h.SchemaVersion != schemas.MetaV1Version {
		return "", fmt.Errorf("meta.v1 coherence check: schema_version = %q, want %q", h.SchemaVersion, schemas.MetaV1Version)
	}
	if h.MergeBaseSHA != refs.MergeBaseSHA {
		return "", fmt.Errorf("meta.v1 coherence check: payload merge_base_sha = %q, resolved %q", h.MergeBaseSHA, refs.MergeBaseSHA)
	}
	if h.HeadSHA != refs.HeadSHA {
		return "", fmt.Errorf("meta.v1 coherence check: payload head_sha = %q, resolved %q", h.HeadSHA, refs.HeadSHA)
	}
	return h.SchemaVersion, nil
}

// shortError flattens an error into a single short line for step records.
func shortError(err error) string {
	if err == nil {
		return ""
	}
	s := strings.Join(strings.Fields(err.Error()), " ")
	if len(s) > maxStepErrorLen {
		cut := maxStepErrorLen
		for cut > 0 && !utf8.RuneStart(s[cut]) {
			cut--
		}
		s = strings.TrimSpace(s[:cut]) + "..."
	}
	return s
}
