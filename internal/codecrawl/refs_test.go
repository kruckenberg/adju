package codecrawl

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestResolveRefsThreeDotRange(t *testing.T) {
	repo := filepath.Join(t.TempDir(), "repo")
	initTestRepo(t, repo, "-b", "main")
	writeTestFile(t, repo, "shared.txt", []byte("base\n"), 0o644)
	baseSHA := commitAllTest(t, repo, "base")

	runGitTest(t, repo, "checkout", "-q", "-b", "feature")
	writeTestFile(t, repo, "feature.txt", []byte("feature\n"), 0o644)
	featureSHA := commitAllTest(t, repo, "feature change")

	runGitTest(t, repo, "checkout", "-q", "main")
	writeTestFile(t, repo, "main-only.txt", []byte("main\n"), 0o644)
	mainSHA := commitAllTest(t, repo, "advance main")

	ctx := context.Background()
	refs, err := ResolveRefs(ctx, Request{RepoPath: repo, BaseRef: "main", HeadRef: "feature"})
	if err != nil {
		t.Fatalf("ResolveRefs: %v", err)
	}
	if refs.RepoRoot != evalSymlinks(t, repo) {
		t.Errorf("RepoRoot = %q, want %q", refs.RepoRoot, evalSymlinks(t, repo))
	}
	if refs.BaseRef != "main" || refs.HeadRef != "feature" {
		t.Errorf("refs = %q/%q, want main/feature", refs.BaseRef, refs.HeadRef)
	}
	if refs.BaseTipSHA != mainSHA {
		t.Errorf("BaseTipSHA = %s, want %s", refs.BaseTipSHA, mainSHA)
	}
	if refs.HeadSHA != featureSHA {
		t.Errorf("HeadSHA = %s, want %s", refs.HeadSHA, featureSHA)
	}
	if refs.MergeBaseSHA != baseSHA {
		t.Errorf("MergeBaseSHA = %s, want branch point %s", refs.MergeBaseSHA, baseSHA)
	}

	// Three-dot semantics: only the feature side of the branch point appears,
	// not the commits main gained after branching.
	payload, err := ExtractMeta(ctx, refs.RepoRoot, refs.MergeBaseSHA, refs.HeadSHA)
	if err != nil {
		t.Fatalf("ExtractMeta: %v", err)
	}
	var meta Meta
	if err := json.Unmarshal(payload, &meta); err != nil {
		t.Fatalf("unmarshal meta: %v", err)
	}
	if len(meta.Files) != 1 || meta.Files[0].Path != "feature.txt" || meta.Files[0].Status != "added" {
		t.Errorf("files = %+v, want only added feature.txt", meta.Files)
	}
	if meta.MergeBaseSHA != baseSHA || meta.HeadSHA != featureSHA {
		t.Errorf("meta SHAs = %s..%s, want %s..%s", meta.MergeBaseSHA, meta.HeadSHA, baseSHA, featureSHA)
	}

	// Empty HeadRef defaults to HEAD (currently main).
	headRefs, err := ResolveRefs(ctx, Request{RepoPath: repo, BaseRef: "feature"})
	if err != nil {
		t.Fatalf("ResolveRefs default head: %v", err)
	}
	if headRefs.HeadRef != "HEAD" || headRefs.HeadSHA != mainSHA {
		t.Errorf("default head = %q (%s), want HEAD (%s)", headRefs.HeadRef, headRefs.HeadSHA, mainSHA)
	}
}

func TestNormalizeRepoRootAndSubdirectoryInvocation(t *testing.T) {
	repo := filepath.Join(t.TempDir(), "repo")
	initTestRepo(t, repo, "-b", "main")
	writeTestFile(t, repo, "a.txt", []byte("base\n"), 0o644)
	baseSHA := commitAllTest(t, repo, "base")
	runGitTest(t, repo, "checkout", "-q", "-b", "feature")
	writeTestFile(t, repo, "b.txt", []byte("feature\n"), 0o644)
	featureSHA := commitAllTest(t, repo, "feature")

	sub := filepath.Join(repo, "nested", "deep")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatalf("mkdir subdir: %v", err)
	}
	wantRoot := evalSymlinks(t, repo)

	ctx := context.Background()
	if got := NormalizeRepoRoot(ctx, sub); got != wantRoot {
		t.Errorf("NormalizeRepoRoot(subdir) = %q, want %q", got, wantRoot)
	}
	refs, err := ResolveRefs(ctx, Request{RepoPath: sub, BaseRef: "main", HeadRef: "feature"})
	if err != nil {
		t.Fatalf("ResolveRefs from subdir: %v", err)
	}
	if refs.RepoRoot != wantRoot {
		t.Errorf("RepoRoot from subdir = %q, want %q", refs.RepoRoot, wantRoot)
	}
	if refs.MergeBaseSHA != baseSHA || refs.HeadSHA != featureSHA {
		t.Errorf("SHAs = %s..%s, want %s..%s", refs.MergeBaseSHA, refs.HeadSHA, baseSHA, featureSHA)
	}

	// Non-repository paths normalize to a cleaned absolute path.
	notRepo := filepath.Join(t.TempDir(), "plain", "dir")
	if err := os.MkdirAll(notRepo, 0o755); err != nil {
		t.Fatalf("mkdir plain: %v", err)
	}
	if got := NormalizeRepoRoot(ctx, notRepo); got != notRepo {
		t.Errorf("NormalizeRepoRoot(non-repo) = %q, want %q", got, notRepo)
	}
}

func TestDefaultBaseResolution(t *testing.T) {
	ctx := context.Background()

	t.Run("origin HEAD preferred", func(t *testing.T) {
		repo := filepath.Join(t.TempDir(), "repo")
		initTestRepo(t, repo, "-b", "main")
		writeTestFile(t, repo, "base.txt", []byte("base\n"), 0o644)
		baseSHA := commitAllTest(t, repo, "base")
		runGitTest(t, repo, "checkout", "-q", "-b", "feature")
		writeTestFile(t, repo, "feature.txt", []byte("feature\n"), 0o644)
		featureSHA := commitAllTest(t, repo, "feature")
		runGitTest(t, repo, "checkout", "-q", "main")
		writeTestFile(t, repo, "main-advance.txt", []byte("advance\n"), 0o644)
		commitAllTest(t, repo, "advance main")

		// Simulate existing local remote-tracking refs without any fetch.
		runGitTest(t, repo, "update-ref", "refs/remotes/origin/trunk", baseSHA)
		runGitTest(t, repo, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/trunk")

		refs, err := ResolveRefs(ctx, Request{RepoPath: repo, HeadRef: "feature"})
		if err != nil {
			t.Fatalf("ResolveRefs: %v", err)
		}
		if refs.BaseRef != "origin/HEAD" {
			t.Errorf("BaseRef = %q, want origin/HEAD", refs.BaseRef)
		}
		if refs.BaseTipSHA != baseSHA {
			t.Errorf("BaseTipSHA = %s, want origin/trunk %s", refs.BaseTipSHA, baseSHA)
		}
		if refs.MergeBaseSHA != baseSHA || refs.HeadSHA != featureSHA {
			t.Errorf("SHAs = %s..%s, want %s..%s", refs.MergeBaseSHA, refs.HeadSHA, baseSHA, featureSHA)
		}
	})

	t.Run("main fallback without fetching", func(t *testing.T) {
		repo := filepath.Join(t.TempDir(), "repo")
		initTestRepo(t, repo, "-b", "main")
		writeTestFile(t, repo, "base.txt", []byte("base\n"), 0o644)
		baseSHA := commitAllTest(t, repo, "base")
		runGitTest(t, repo, "checkout", "-q", "-b", "feature")
		writeTestFile(t, repo, "feature.txt", []byte("feature\n"), 0o644)
		featureSHA := commitAllTest(t, repo, "feature")

		// A broken remote URL must never be contacted by default base
		// resolution: only local refs are consulted.
		runGitTest(t, repo, "remote", "add", "origin", "file:///nonexistent/adju-remote")

		refs, err := ResolveRefs(ctx, Request{RepoPath: repo, HeadRef: "feature"})
		if err != nil {
			t.Fatalf("ResolveRefs: %v", err)
		}
		if refs.BaseRef != "main" || refs.BaseTipSHA != baseSHA {
			t.Errorf("base = %q (%s), want main (%s)", refs.BaseRef, refs.BaseTipSHA, baseSHA)
		}
		if refs.MergeBaseSHA != baseSHA || refs.HeadSHA != featureSHA {
			t.Errorf("SHAs = %s..%s, want %s..%s", refs.MergeBaseSHA, refs.HeadSHA, baseSHA, featureSHA)
		}
	})

	t.Run("master fallback", func(t *testing.T) {
		repo := filepath.Join(t.TempDir(), "repo")
		initTestRepo(t, repo, "-b", "master")
		writeTestFile(t, repo, "base.txt", []byte("base\n"), 0o644)
		masterSHA := commitAllTest(t, repo, "base")
		runGitTest(t, repo, "checkout", "-q", "-b", "feature")
		writeTestFile(t, repo, "feature.txt", []byte("feature\n"), 0o644)
		commitAllTest(t, repo, "feature")

		refs, err := ResolveRefs(ctx, Request{RepoPath: repo, HeadRef: "feature"})
		if err != nil {
			t.Fatalf("ResolveRefs: %v", err)
		}
		if refs.BaseRef != "master" || refs.BaseTipSHA != masterSHA {
			t.Errorf("base = %q (%s), want master (%s)", refs.BaseRef, refs.BaseTipSHA, masterSHA)
		}
	})

	t.Run("no default candidate", func(t *testing.T) {
		repo := filepath.Join(t.TempDir(), "repo")
		initTestRepo(t, repo, "-b", "trunk")
		writeTestFile(t, repo, "base.txt", []byte("base\n"), 0o644)
		commitAllTest(t, repo, "base")

		_, err := ResolveRefs(ctx, Request{RepoPath: repo})
		if !errors.Is(err, ErrRefNotFound) {
			t.Fatalf("err = %v, want ErrRefNotFound", err)
		}
		for _, want := range []string{"origin/HEAD", "main", "master"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("error %q does not mention %q", err, want)
			}
		}
	})
}

func TestResolveRefsNotARepository(t *testing.T) {
	dir := t.TempDir()
	_, err := ResolveRefs(context.Background(), Request{RepoPath: dir, BaseRef: "main"})
	if !errors.Is(err, ErrNotRepository) {
		t.Fatalf("err = %v, want ErrNotRepository", err)
	}
	if !strings.Contains(strings.ToLower(err.Error()), "not a git repository") {
		t.Errorf("error %q lacks clear diagnostic", err)
	}
}

func TestResolveRefsBareRepository(t *testing.T) {
	root := t.TempDir()
	upstream := filepath.Join(root, "upstream")
	initTestRepo(t, upstream, "-b", "main")
	writeTestFile(t, upstream, "a.txt", []byte("base\n"), 0o644)
	commitAllTest(t, upstream, "base")
	runGitTest(t, upstream, "checkout", "-q", "-b", "feature")
	writeTestFile(t, upstream, "b.txt", []byte("feature\n"), 0o644)
	commitAllTest(t, upstream, "feature")

	bare := filepath.Join(root, "repo.git")
	runGitTest(t, root, "clone", "-q", "--bare", upstream, bare)

	ctx := context.Background()
	_, err := ResolveRefs(ctx, Request{RepoPath: bare, BaseRef: "main", HeadRef: "feature"})
	if !errors.Is(err, ErrBareRepository) {
		t.Fatalf("err = %v, want ErrBareRepository", err)
	}
	if !strings.Contains(strings.ToLower(err.Error()), "bare") {
		t.Errorf("error %q does not mention bare repository", err)
	}
	if got := NormalizeRepoRoot(ctx, bare); got != evalSymlinks(t, bare) {
		t.Errorf("NormalizeRepoRoot(bare) = %q, want %q", got, evalSymlinks(t, bare))
	}
}

func TestResolveRefsUnrelatedHistories(t *testing.T) {
	repo := filepath.Join(t.TempDir(), "repo")
	initTestRepo(t, repo, "-b", "main")
	writeTestFile(t, repo, "main.txt", []byte("main\n"), 0o644)
	commitAllTest(t, repo, "main root")
	runGitTest(t, repo, "checkout", "-q", "--orphan", "other")
	runGitTest(t, repo, "rm", "-rfq", ".")
	writeTestFile(t, repo, "other.txt", []byte("other\n"), 0o644)
	commitAllTest(t, repo, "other root")

	ctx := context.Background()
	_, err := ResolveRefs(ctx, Request{RepoPath: repo, BaseRef: "main", HeadRef: "other"})
	if !errors.Is(err, ErrUnrelatedHistories) {
		t.Fatalf("err = %v, want ErrUnrelatedHistories", err)
	}
	if !strings.Contains(strings.ToLower(err.Error()), "unrelated") {
		t.Errorf("error %q lacks unrelated-histories diagnostic", err)
	}
}

func TestResolveRefsShallowCloneMissingHistory(t *testing.T) {
	root := t.TempDir()
	upstream := filepath.Join(root, "upstream")
	initTestRepo(t, upstream, "-b", "main")
	writeTestFile(t, upstream, "base.txt", []byte("base\n"), 0o644)
	commitAllTest(t, upstream, "base")
	runGitTest(t, upstream, "checkout", "-q", "-b", "feature")
	writeTestFile(t, upstream, "one.txt", []byte("one\n"), 0o644)
	commitAllTest(t, upstream, "feature one")
	writeTestFile(t, upstream, "two.txt", []byte("two\n"), 0o644)
	commitAllTest(t, upstream, "feature two")

	ctx := context.Background()

	t.Run("both refs present but merge-base truncated", func(t *testing.T) {
		shallow := filepath.Join(root, "shallow-both")
		runGitTest(t, root, "clone", "-q", "--depth", "1", "--no-single-branch",
			"file://"+filepath.ToSlash(upstream), shallow)

		_, err := ResolveRefs(ctx, Request{RepoPath: shallow, BaseRef: "main", HeadRef: "origin/feature"})
		if !errors.Is(err, ErrShallowMissingMergeBase) {
			t.Fatalf("err = %v, want ErrShallowMissingMergeBase", err)
		}
		if !strings.Contains(strings.ToLower(err.Error()), "shallow") ||
			!strings.Contains(strings.ToLower(err.Error()), "merge-base") {
			t.Errorf("error %q lacks shallow merge-base diagnostic", err)
		}
	})

	t.Run("base ref missing in shallow clone", func(t *testing.T) {
		shallow := filepath.Join(root, "shallow-single")
		runGitTest(t, root, "clone", "-q", "--depth", "1", "--branch", "feature",
			"file://"+filepath.ToSlash(upstream), shallow)

		_, err := ResolveRefs(ctx, Request{RepoPath: shallow, BaseRef: "main", HeadRef: "HEAD"})
		if !errors.Is(err, ErrShallowMissingMergeBase) {
			t.Fatalf("err = %v, want ErrShallowMissingMergeBase", err)
		}
		if !errors.Is(err, ErrRefNotFound) {
			t.Errorf("err = %v, want ErrRefNotFound in chain", err)
		}
		if !strings.Contains(strings.ToLower(err.Error()), "shallow") {
			t.Errorf("error %q lacks shallow diagnostic", err)
		}
	})
}

func TestResolveRefsInvalidRefs(t *testing.T) {
	repo := filepath.Join(t.TempDir(), "repo")
	initTestRepo(t, repo, "-b", "main")
	writeTestFile(t, repo, "a.txt", []byte("base\n"), 0o644)
	commitAllTest(t, repo, "base")

	ctx := context.Background()
	for _, req := range []Request{
		{RepoPath: repo, BaseRef: "does-not-exist", HeadRef: "HEAD"},
		{RepoPath: repo, BaseRef: "main", HeadRef: "no-such-head"},
	} {
		_, err := ResolveRefs(ctx, req)
		if !errors.Is(err, ErrRefNotFound) {
			t.Errorf("ResolveRefs(%+v) err = %v, want ErrRefNotFound", req, err)
		}
	}
}
