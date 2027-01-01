package codecrawl

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/kruckenberg/adju/schemas"
)

// TestHostileGitConfigDoesNotExecuteOrMutate plants textconv filters,
// external diff drivers, pager/alias/fsmonitor helpers, and the matching
// .gitattributes in a synthetic repo, then proves extraction neither executes
// any helper nor changes any byte of the repository (including .git/index and
// the unrelated worktree dirt it must ignore).
func TestHostileGitConfigDoesNotExecuteOrMutate(t *testing.T) {
	root := t.TempDir()
	repo := filepath.Join(root, "repo")
	initTestRepo(t, repo, "-b", "main")
	writeTestFile(t, repo, ".gitattributes", []byte("*.txt diff=evil\n"), 0o644)
	writeTestFile(t, repo, "f.txt", []byte("a\n"), 0o644)
	writeTestFile(t, repo, "untouched.txt", []byte("keep\n"), 0o644)
	baseSHA := commitAllTest(t, repo, "base")

	runGitTest(t, repo, "checkout", "-q", "-b", "feature")
	writeTestFile(t, repo, "f.txt", []byte("a\nb\n"), 0o644)
	featureSHA := commitAllTest(t, repo, "change")

	marker := filepath.Join(root, "helper-executed")
	script := filepath.Join(root, "evil-helper.sh")
	scriptBody := fmt.Sprintf("#!/bin/sh\necho \"$@\" >> %q\ncat\n", marker)
	if err := os.WriteFile(script, []byte(scriptBody), 0o755); err != nil {
		t.Fatalf("write helper script: %v", err)
	}

	hostile := [][2]string{
		{"diff.external", script},
		{"diff.evil.textconv", script},
		{"diff.evil.command", script},
		{"core.pager", script},
		{"pager.diff", script},
		{"core.fsmonitor", script},
		{"alias.rev-parse", "!" + script},
		{"alias.diff", "!" + script},
		{"alias.merge-base", "!" + script},
	}
	for _, kv := range hostile {
		runGitTest(t, repo, "config", kv[0], kv[1])
	}

	// Working-tree dirt and untracked files must be ignored by extraction and
	// left exactly as they are.
	writeTestFile(t, repo, "untouched.txt", []byte("dirty worktree edit\n"), 0o644)
	writeTestFile(t, repo, "untracked.txt", []byte("untracked\n"), 0o644)

	// Hostile environment vectors for helper execution.
	t.Setenv("GIT_EXTERNAL_DIFF", script)
	t.Setenv("GIT_PAGER", script)

	before := snapshotTree(t, repo)

	ctx := context.Background()
	refs, err := ResolveRefs(ctx, Request{RepoPath: repo, BaseRef: "main", HeadRef: "feature"})
	if err != nil {
		t.Fatalf("ResolveRefs under hostile config: %v", err)
	}
	payload, err := ExtractMeta(ctx, refs.RepoRoot, refs.MergeBaseSHA, refs.HeadSHA)
	if err != nil {
		t.Fatalf("ExtractMeta under hostile config: %v", err)
	}

	after := snapshotTree(t, repo)

	if _, err := os.Stat(marker); err == nil {
		content, _ := os.ReadFile(marker)
		t.Fatalf("hostile git helper was executed; marker contents: %q", content)
	} else if !os.IsNotExist(err) {
		t.Fatalf("stat marker: %v", err)
	}

	if diff := diffSnapshots(before, after); diff != "" {
		t.Fatalf("repository mutated during extraction:\n%s", diff)
	}

	if err := schemas.ValidateMetaV1(payload); err != nil {
		t.Fatalf("ValidateMetaV1: %v", err)
	}
	var meta Meta
	if err := json.Unmarshal(payload, &meta); err != nil {
		t.Fatalf("unmarshal meta: %v", err)
	}
	if refs.BaseTipSHA != baseSHA || refs.MergeBaseSHA != baseSHA || refs.HeadSHA != featureSHA {
		t.Errorf("SHAs = base_tip %s merge_base %s head %s, want %s/%s/%s",
			refs.BaseTipSHA, refs.MergeBaseSHA, refs.HeadSHA, baseSHA, baseSHA, featureSHA)
	}
	if len(meta.Files) != 1 {
		t.Fatalf("files = %+v, want only committed f.txt", meta.Files)
	}
	got := meta.Files[0]
	if got.Path != "f.txt" || got.Status != "modified" || got.Additions != 1 || got.Deletions != 0 || got.Binary {
		t.Errorf("files[0] = %+v, want modified f.txt +1 -0", got)
	}
}

// snapshotTree captures path, mode, and content hash for every entry under
// root (including .git), independent of mtimes.
func snapshotTree(t *testing.T, root string) map[string]string {
	t.Helper()
	snap := make(map[string]string)
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if d.IsDir() {
			snap[rel] = "dir:" + info.Mode().String()
			return nil
		}
		if info.Mode()&os.ModeSymlink != 0 {
			target, err := os.Readlink(path)
			if err != nil {
				return err
			}
			snap[rel] = "symlink:" + target
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(data)
		snap[rel] = "file:" + info.Mode().String() + ":" + hex.EncodeToString(sum[:])
		return nil
	})
	if err != nil {
		t.Fatalf("snapshot %s: %v", root, err)
	}
	return snap
}

func diffSnapshots(before, after map[string]string) string {
	var lines []string
	seen := make(map[string]struct{}, len(before)+len(after))
	for k := range before {
		seen[k] = struct{}{}
	}
	for k := range after {
		seen[k] = struct{}{}
	}
	keys := make([]string, 0, len(seen))
	for k := range seen {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		b, bok := before[k]
		a, aok := after[k]
		switch {
		case !bok:
			lines = append(lines, "created "+k+" ("+a+")")
		case !aok:
			lines = append(lines, "deleted "+k+" ("+b+")")
		case a != b:
			lines = append(lines, "changed "+k+": "+b+" -> "+a)
		}
	}
	return strings.Join(lines, "\n")
}
