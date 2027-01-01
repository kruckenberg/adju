package codecrawl

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/kruckenberg/adju/schemas"
)

func TestExtractMetaFileStatuses(t *testing.T) {
	repo := filepath.Join(t.TempDir(), "repo")
	initTestRepo(t, repo, "-b", "main")
	writeTestFile(t, repo, "modify.txt", []byte("one\ntwo\nthree\n"), 0o644)
	writeTestFile(t, repo, "delete.txt", []byte("del1\ndel2\n"), 0o644)
	writeTestFile(t, repo, "rename-old.txt", []byte("alpha\nbeta\ngamma\ndelta\nepsilon\n"), 0o644)
	writeTestFile(t, repo, "mode.sh", []byte("#!/bin/sh\necho hi\n"), 0o644)
	writeTestFile(t, repo, "typechange.txt", []byte("regular\n"), 0o644)
	baseSHA := commitAllTest(t, repo, "base")

	runGitTest(t, repo, "checkout", "-q", "-b", "feature")
	writeTestFile(t, repo, "modify.txt", []byte("one\nTWO\nthree\nfour\n"), 0o644)
	if err := os.Remove(filepath.Join(repo, "delete.txt")); err != nil {
		t.Fatalf("remove delete.txt: %v", err)
	}
	runGitTest(t, repo, "mv", "rename-old.txt", "rename-new.txt")
	writeTestFile(t, repo, "rename-new.txt", []byte("alpha\nbeta\ngamma\ndelta\nzeta\n"), 0o644)
	writeTestFile(t, repo, "assets/logo.png", []byte{0x89, 'P', 'N', 'G', 0x00, 0x01, 0x02}, 0o644)
	if err := os.Chmod(filepath.Join(repo, "mode.sh"), 0o755); err != nil {
		t.Fatalf("chmod mode.sh: %v", err)
	}
	writeTestFile(t, repo, "docs/café.md", []byte("café\n"), 0o644)
	if err := os.Remove(filepath.Join(repo, "typechange.txt")); err != nil {
		t.Fatalf("remove typechange.txt: %v", err)
	}
	if err := os.Symlink("modify.txt", filepath.Join(repo, "typechange.txt")); err != nil {
		t.Fatalf("symlink typechange.txt: %v", err)
	}
	featureSHA := commitAllTest(t, repo, "change")

	payload, err := ExtractMeta(context.Background(), repo, baseSHA, featureSHA)
	if err != nil {
		t.Fatalf("ExtractMeta: %v", err)
	}
	if err := schemas.ValidateMetaV1(payload); err != nil {
		t.Fatalf("ValidateMetaV1: %v", err)
	}

	var meta Meta
	if err := json.Unmarshal(payload, &meta); err != nil {
		t.Fatalf("unmarshal meta: %v", err)
	}
	if meta.SchemaVersion != schemas.MetaV1Version {
		t.Errorf("schema_version = %q", meta.SchemaVersion)
	}
	if meta.MergeBaseSHA != baseSHA || meta.HeadSHA != featureSHA {
		t.Errorf("meta SHAs = %s..%s, want %s..%s", meta.MergeBaseSHA, meta.HeadSHA, baseSHA, featureSHA)
	}

	type wantFile struct {
		status    string
		path      string
		oldPath   string
		additions int
		deletions int
		binary    bool
	}
	want := []wantFile{
		{status: "added", path: "assets/logo.png", binary: true},
		{status: "deleted", path: "delete.txt", deletions: 2},
		{status: "added", path: "docs/café.md", additions: 1},
		{status: "modified", path: "mode.sh"},
		{status: "modified", path: "modify.txt", additions: 2, deletions: 1},
		{status: "renamed", path: "rename-new.txt", oldPath: "rename-old.txt", additions: 1, deletions: 1},
		{status: "type_changed", path: "typechange.txt", additions: 1, deletions: 1},
	}
	if len(meta.Files) != len(want) {
		t.Fatalf("got %d files, want %d: %+v", len(meta.Files), len(want), meta.Files)
	}
	for i, w := range want {
		got := meta.Files[i]
		if got.Path != w.path || got.Status != w.status || got.OldPath != w.oldPath ||
			got.Additions != w.additions || got.Deletions != w.deletions || got.Binary != w.binary {
			t.Errorf("files[%d] = %+v, want %+v", i, got, w)
		}
	}

	wantAdds, wantDels := 0, 0
	for _, w := range want {
		wantAdds += w.additions
		wantDels += w.deletions
	}
	wantSummary := Summary{
		FilesChanged: len(want),
		Additions:    wantAdds,
		Deletions:    wantDels,
		BinaryFiles:  1,
	}
	if meta.Summary != wantSummary {
		t.Errorf("summary = %+v, want %+v", meta.Summary, wantSummary)
	}
}

func TestExtractMetaEmptyDiff(t *testing.T) {
	repo := filepath.Join(t.TempDir(), "repo")
	initTestRepo(t, repo, "-b", "main")
	writeTestFile(t, repo, "a.txt", []byte("base\n"), 0o644)
	baseSHA := commitAllTest(t, repo, "base")

	payload, err := ExtractMeta(context.Background(), repo, baseSHA, baseSHA)
	if err != nil {
		t.Fatalf("ExtractMeta: %v", err)
	}
	if err := schemas.ValidateMetaV1(payload); err != nil {
		t.Fatalf("ValidateMetaV1: %v", err)
	}
	var meta Meta
	if err := json.Unmarshal(payload, &meta); err != nil {
		t.Fatalf("unmarshal meta: %v", err)
	}
	if len(meta.Files) != 0 {
		t.Errorf("files = %+v, want empty", meta.Files)
	}
	if meta.Summary != (Summary{}) {
		t.Errorf("summary = %+v, want zero", meta.Summary)
	}
	if !bytes.Contains(payload, []byte(`"files": []`)) {
		t.Errorf("empty files should marshal as [], got:\n%s", payload)
	}
}

func TestExtractMetaByteIdenticalAcrossRepeatsAndClones(t *testing.T) {
	root := t.TempDir()
	repo := filepath.Join(root, "repo")
	initTestRepo(t, repo, "-b", "main")
	writeTestFile(t, repo, "src/a.txt", []byte("one\ntwo\n"), 0o644)
	writeTestFile(t, repo, "docs/café.md", []byte("café\n"), 0o644)
	baseSHA := commitAllTest(t, repo, "base")
	runGitTest(t, repo, "checkout", "-q", "-b", "feature")
	writeTestFile(t, repo, "src/a.txt", []byte("one\nTWO\n"), 0o644)
	writeTestFile(t, repo, "assets/logo.png", []byte{0x00, 0x01, 0x02}, 0o644)
	runGitTest(t, repo, "mv", "docs/café.md", "docs/cafe.md")
	featureSHA := commitAllTest(t, repo, "feature")

	ctx := context.Background()
	first, err := ExtractMeta(ctx, repo, baseSHA, featureSHA)
	if err != nil {
		t.Fatalf("ExtractMeta first: %v", err)
	}
	second, err := ExtractMeta(ctx, repo, baseSHA, featureSHA)
	if err != nil {
		t.Fatalf("ExtractMeta second: %v", err)
	}
	if !bytes.Equal(first, second) {
		t.Error("repeated extraction produced different bytes")
	}

	// A clone at a different machine-local path must produce identical bytes:
	// the artifact contains no repo_root or timestamps.
	clone := filepath.Join(root, "another-clone-location")
	runGitTest(t, root, "clone", "-q", repo, clone)
	fromClone, err := ExtractMeta(ctx, clone, baseSHA, featureSHA)
	if err != nil {
		t.Fatalf("ExtractMeta clone: %v", err)
	}
	if !bytes.Equal(first, fromClone) {
		t.Errorf("clone extraction differs from original:\n--- original ---\n%s\n--- clone ---\n%s", first, fromClone)
	}
	if bytes.Contains(first, []byte(repo)) || bytes.Contains(first, []byte(clone)) {
		t.Errorf("artifact contains machine-local repository path:\n%s", first)
	}
	if err := schemas.ValidateMetaV1(first); err != nil {
		t.Fatalf("ValidateMetaV1: %v", err)
	}
}

func TestExtractMetaInvalidUTF8PathReplacement(t *testing.T) {
	repo := filepath.Join(t.TempDir(), "repo")
	initTestRepo(t, repo, "-b", "main")
	writeTestFile(t, repo, "base.txt", []byte("base\n"), 0o644)
	baseSHA := commitAllTest(t, repo, "base")

	runGitTest(t, repo, "checkout", "-q", "-b", "feature")
	rawName := "bad-" + string([]byte{0xff, 0xfe}) + "-name.txt"
	if err := os.WriteFile(filepath.Join(repo, rawName), []byte("data\n"), 0o644); err != nil {
		t.Skipf("filesystem rejects non-UTF-8 filenames: %v", err)
	}
	featureSHA := commitAllTest(t, repo, "add invalid utf8 path")

	ctx := context.Background()
	first, err := ExtractMeta(ctx, repo, baseSHA, featureSHA)
	if err != nil {
		t.Fatalf("ExtractMeta: %v", err)
	}
	if !utf8.Valid(first) {
		t.Fatal("artifact JSON is not valid UTF-8")
	}
	if err := schemas.ValidateMetaV1(first); err != nil {
		t.Fatalf("ValidateMetaV1: %v", err)
	}
	second, err := ExtractMeta(ctx, repo, baseSHA, featureSHA)
	if err != nil {
		t.Fatalf("ExtractMeta repeat: %v", err)
	}
	if !bytes.Equal(first, second) {
		t.Error("repeated extraction of invalid-UTF-8 path is not byte-identical")
	}

	var meta Meta
	if err := json.Unmarshal(first, &meta); err != nil {
		t.Fatalf("unmarshal meta: %v", err)
	}
	if len(meta.Files) != 1 {
		t.Fatalf("got %d files, want 1", len(meta.Files))
	}
	p := meta.Files[0].Path
	if !utf8.ValidString(p) {
		t.Errorf("normalized path is not valid UTF-8: %q", p)
	}
	if !strings.HasPrefix(p, "bad-") || !strings.HasSuffix(p, "-name.txt") || !strings.Contains(p, "\uFFFD") {
		t.Errorf("normalized path = %q, want replacement runes for invalid bytes", p)
	}
}

func TestExtractMetaSHA256Repository(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "sha256-repo")
	if out, err := tryGitTest(t, "", "init", "-q", "--object-format=sha256", "-b", "main", dir); err != nil {
		t.Skipf("git does not support sha256 repositories: %v\n%s", err, out)
	}
	runGitTest(t, dir, "config", "user.name", "Adju Test")
	runGitTest(t, dir, "config", "user.email", "adju@example.test")
	runGitTest(t, dir, "config", "commit.gpgsign", "false")

	writeTestFile(t, dir, "a.txt", []byte("one\n"), 0o644)
	baseSHA := commitAllTest(t, dir, "base")
	runGitTest(t, dir, "checkout", "-q", "-b", "feature")
	writeTestFile(t, dir, "a.txt", []byte("one\ntwo\n"), 0o644)
	headSHA := commitAllTest(t, dir, "change")

	ctx := context.Background()
	refs, err := ResolveRefs(ctx, Request{RepoPath: dir, BaseRef: "main", HeadRef: "HEAD"})
	if err != nil {
		t.Fatalf("ResolveRefs sha256: %v", err)
	}
	if len(refs.BaseTipSHA) != 64 || len(refs.HeadSHA) != 64 || len(refs.MergeBaseSHA) != 64 {
		t.Fatalf("sha256 object ids: base_tip=%d head=%d merge_base=%d chars, want 64",
			len(refs.BaseTipSHA), len(refs.HeadSHA), len(refs.MergeBaseSHA))
	}
	if refs.BaseTipSHA != baseSHA || refs.HeadSHA != headSHA || refs.MergeBaseSHA != baseSHA {
		t.Errorf("SHAs = %s/%s/%s, want %s/%s/%s",
			refs.BaseTipSHA, refs.MergeBaseSHA, refs.HeadSHA, baseSHA, baseSHA, headSHA)
	}

	payload, err := ExtractMeta(ctx, refs.RepoRoot, refs.MergeBaseSHA, refs.HeadSHA)
	if err != nil {
		t.Fatalf("ExtractMeta sha256: %v", err)
	}
	if err := schemas.ValidateMetaV1(payload); err != nil {
		t.Fatalf("ValidateMetaV1 sha256: %v", err)
	}
	var meta Meta
	if err := json.Unmarshal(payload, &meta); err != nil {
		t.Fatalf("unmarshal meta: %v", err)
	}
	if meta.MergeBaseSHA != baseSHA || meta.HeadSHA != headSHA {
		t.Errorf("meta SHAs = %s..%s, want %s..%s", meta.MergeBaseSHA, meta.HeadSHA, baseSHA, headSHA)
	}
	if len(meta.Files) != 1 || meta.Files[0].Path != "a.txt" || meta.Files[0].Additions != 1 || meta.Files[0].Deletions != 0 {
		t.Errorf("files = %+v, want a.txt +1 -0", meta.Files)
	}
}
