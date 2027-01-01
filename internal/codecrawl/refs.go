package codecrawl

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
)

// Typed diagnostics for repository and ref-resolution failures.
var (
	ErrNotRepository           = errors.New("codecrawl: not a git repository")
	ErrBareRepository          = errors.New("codecrawl: bare repository is not supported")
	ErrRefNotFound             = errors.New("codecrawl: ref not found")
	ErrUnrelatedHistories      = errors.New("codecrawl: unrelated histories")
	ErrShallowMissingMergeBase = errors.New("codecrawl: shallow clone is missing merge-base history")
)

// DefaultBaseRefs lists local base ref candidates in priority order. They are
// only ever resolved locally; codecrawl never fetches.
var DefaultBaseRefs = []string{"origin/HEAD", "main", "master"}

// DefaultHeadRef is used when a request does not specify a head ref.
const DefaultHeadRef = "HEAD"

// Request identifies the repository and refs to inspect.
type Request struct {
	// RepoPath is any path inside a non-bare git working tree (or the repo
	// root itself). Empty defaults to ".".
	RepoPath string
	// BaseRef is the review base ref. Empty selects the first resolvable
	// local candidate from DefaultBaseRefs without fetching.
	BaseRef string
	// HeadRef is the head ref. Empty defaults to "HEAD".
	HeadRef string
}

// Refs is the fully resolved revision information for one request.
type Refs struct {
	RepoRoot     string
	BaseRef      string
	HeadRef      string
	BaseTipSHA   string
	MergeBaseSHA string
	HeadSHA      string
}

// ResolveRefs resolves base/head refs to object IDs and computes the merge-base
// between the base tip and head. It never fetches from a remote.
func ResolveRefs(ctx context.Context, req Request) (*Refs, error) {
	path := req.RepoPath
	if path == "" {
		path = "."
	}
	root, err := workTreeRoot(ctx, path)
	if err != nil {
		return nil, err
	}
	shallow := isShallow(ctx, root)

	refs := &Refs{RepoRoot: root}

	if req.BaseRef != "" {
		refs.BaseRef = req.BaseRef
		sha, err := resolveCommit(ctx, root, req.BaseRef)
		if err != nil {
			return nil, shallowHint(shallow, "base", req.BaseRef, err)
		}
		refs.BaseTipSHA = sha
	} else {
		found := false
		for _, candidate := range DefaultBaseRefs {
			sha, err := resolveCommit(ctx, root, candidate)
			if err == nil {
				refs.BaseRef = candidate
				refs.BaseTipSHA = sha
				found = true
				break
			}
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			if !errors.Is(err, ErrRefNotFound) {
				return nil, err
			}
		}
		if !found {
			if shallow {
				return nil, fmt.Errorf("%w: no local base ref among %s: %w",
					ErrShallowMissingMergeBase, strings.Join(DefaultBaseRefs, ", "), ErrRefNotFound)
			}
			return nil, fmt.Errorf("%w: default base ref not found: no local %s (fetching is never attempted)",
				ErrRefNotFound, strings.Join(DefaultBaseRefs, ", "))
		}
	}

	headRef := req.HeadRef
	if headRef == "" {
		headRef = DefaultHeadRef
	}
	refs.HeadRef = headRef
	headSHA, err := resolveCommit(ctx, root, headRef)
	if err != nil {
		return nil, shallowHint(shallow, "head", headRef, err)
	}
	refs.HeadSHA = headSHA

	mbOut, err := runGit(ctx, root, "merge-base", refs.BaseTipSHA, refs.HeadSHA)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if code, ok := gitExitCode(err); ok && code == 1 {
			if shallow {
				return nil, fmt.Errorf("%w: between base %q (%s) and head %q (%s)",
					ErrShallowMissingMergeBase, refs.BaseRef, refs.BaseTipSHA, refs.HeadRef, refs.HeadSHA)
			}
			return nil, fmt.Errorf("%w: no merge-base between base %q (%s) and head %q (%s)",
				ErrUnrelatedHistories, refs.BaseRef, refs.BaseTipSHA, refs.HeadRef, refs.HeadSHA)
		}
		return nil, fmt.Errorf("%w: computing merge-base: %w", ErrGitCommand, err)
	}
	mergeBase := trimOutput(mbOut)
	if !isObjectID(mergeBase) {
		return nil, fmt.Errorf("%w: merge-base returned unexpected object id %q", ErrGitCommand, mergeBase)
	}
	refs.MergeBaseSHA = mergeBase
	return refs, nil
}

// NormalizeRepoRoot best-effort normalizes path to the git repository root:
// the working tree top-level for a normal repo (even from a subdirectory), the
// bare directory for a bare repo, or the cleaned absolute path when path is
// not a git repository. It never fails so callers can persist a run record
// before ref resolution reports the diagnostic.
func NormalizeRepoRoot(ctx context.Context, path string) string {
	if path == "" {
		path = "."
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		abs = filepath.Clean(path)
	}
	abs = filepath.Clean(abs)

	bareOut, err := runGit(ctx, abs, "rev-parse", "--is-bare-repository")
	if err != nil {
		return abs
	}
	if strings.TrimSpace(string(bareOut)) == "true" {
		if out, err := runGit(ctx, abs, "rev-parse", "--absolute-git-dir"); err == nil {
			if dir := trimOutput(out); dir != "" {
				return filepath.Clean(dir)
			}
		}
		return abs
	}
	if out, err := runGit(ctx, abs, "rev-parse", "--show-toplevel"); err == nil {
		if dir := trimOutput(out); dir != "" {
			return filepath.Clean(dir)
		}
	}
	return abs
}

func workTreeRoot(ctx context.Context, path string) (string, error) {
	bareOut, err := runGit(ctx, path, "rev-parse", "--is-bare-repository")
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", fmt.Errorf("%w: %s: %w", ErrNotRepository, path, err)
	}
	if strings.TrimSpace(string(bareOut)) == "true" {
		abs, aerr := filepath.Abs(path)
		if aerr != nil {
			abs = path
		}
		return "", fmt.Errorf("%w: %s", ErrBareRepository, filepath.Clean(abs))
	}
	topOut, err := runGit(ctx, path, "rev-parse", "--show-toplevel")
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", fmt.Errorf("%w: %s is not inside a work tree: %w", ErrNotRepository, path, err)
	}
	root := trimOutput(topOut)
	if root == "" {
		return "", fmt.Errorf("%w: %s: empty work tree root", ErrNotRepository, path)
	}
	return filepath.Clean(root), nil
}

func resolveCommit(ctx context.Context, root, ref string) (string, error) {
	out, err := runGit(ctx, root, "rev-parse", "--verify", "--quiet", "--end-of-options", ref+"^{commit}")
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		if code, ok := gitExitCode(err); ok && code == 1 {
			return "", fmt.Errorf("%w: %q does not resolve to a commit", ErrRefNotFound, ref)
		}
		return "", fmt.Errorf("%w: resolving %q: %w", ErrGitCommand, ref, err)
	}
	sha := trimOutput(out)
	if !isObjectID(sha) {
		return "", fmt.Errorf("%w: resolving %q returned unexpected object id %q", ErrGitCommand, ref, sha)
	}
	return sha, nil
}

func isShallow(ctx context.Context, root string) bool {
	out, err := runGit(ctx, root, "rev-parse", "--is-shallow-repository")
	return err == nil && strings.TrimSpace(string(out)) == "true"
}

// shallowHint classifies a missing base/head ref in a shallow clone as missing
// merge-base history while keeping ErrRefNotFound in the chain.
func shallowHint(shallow bool, role, ref string, err error) error {
	if shallow && errors.Is(err, ErrRefNotFound) {
		return fmt.Errorf("%w: %s ref %q is unavailable locally: %w", ErrShallowMissingMergeBase, role, ref, err)
	}
	return err
}

// isObjectID reports whether s is a non-empty lowercase hexadecimal git object
// id. Length is deliberately not constrained so SHA-256 repositories work.
func isObjectID(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}
