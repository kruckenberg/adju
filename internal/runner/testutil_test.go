package runner

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kruckenberg/adju/internal/store"
)

func testGitEnv() []string {
	overrides := map[string]string{
		"GIT_CONFIG_GLOBAL":   os.DevNull,
		"GIT_CONFIG_SYSTEM":   os.DevNull,
		"GIT_TERMINAL_PROMPT": "0",
		"GIT_AUTHOR_NAME":     "Adju Test",
		"GIT_AUTHOR_EMAIL":    "adju@example.test",
		"GIT_COMMITTER_NAME":  "Adju Test",
		"GIT_COMMITTER_EMAIL": "adju@example.test",
	}
	env := os.Environ()
	out := make([]string, 0, len(env)+len(overrides))
	for _, kv := range env {
		key := kv
		if i := strings.IndexByte(kv, '='); i >= 0 {
			key = kv[:i]
		}
		if _, skip := overrides[key]; skip {
			continue
		}
		out = append(out, kv)
	}
	for k, v := range overrides {
		out = append(out, k+"="+v)
	}
	return out
}

func runGitTest(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	if dir != "" {
		cmd.Dir = dir
	}
	cmd.Env = testGitEnv()
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s in %s: %v\n%s", strings.Join(args, " "), dir, err, out)
	}
	return strings.TrimSpace(string(out))
}

func initTestRepo(t *testing.T, dir string, initArgs ...string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", dir, err)
	}
	args := append([]string{"init", "-q"}, initArgs...)
	runGitTest(t, dir, args...)
	runGitTest(t, dir, "config", "user.name", "Adju Test")
	runGitTest(t, dir, "config", "user.email", "adju@example.test")
	runGitTest(t, dir, "config", "commit.gpgsign", "false")
}

func writeTestFile(t *testing.T, repo, rel string, data []byte, perm os.FileMode) {
	t.Helper()
	p := filepath.Join(repo, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatalf("mkdir for %s: %v", rel, err)
	}
	if err := os.WriteFile(p, data, perm); err != nil {
		t.Fatalf("write %s: %v", rel, err)
	}
}

func commitAllTest(t *testing.T, repo, msg string) string {
	t.Helper()
	runGitTest(t, repo, "add", "-A")
	runGitTest(t, repo, "commit", "-q", "-m", msg)
	return runGitTest(t, repo, "rev-parse", "HEAD")
}

func evalSymlinks(t *testing.T, path string) string {
	t.Helper()
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return filepath.Clean(path)
	}
	return resolved
}

func openTestStore(t *testing.T) *store.Store {
	t.Helper()
	s, err := store.Open(filepath.Join(t.TempDir(), "adju.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Errorf("close store: %v", err)
		}
	})
	return s
}

// createFeatureRepo builds a synthetic repo with main at the branch point and
// feature adding b.txt while modifying a.txt. It returns the repo root, the
// base commit SHA, and the feature commit SHA.
func createFeatureRepo(t *testing.T) (repo, baseSHA, featureSHA string) {
	t.Helper()
	repo = filepath.Join(t.TempDir(), "repo")
	initTestRepo(t, repo, "-b", "main")
	writeTestFile(t, repo, "a.txt", []byte("1\n2\n"), 0o644)
	baseSHA = commitAllTest(t, repo, "base")
	runGitTest(t, repo, "checkout", "-q", "-b", "feature")
	writeTestFile(t, repo, "a.txt", []byte("1\nTWO\n2\n3\n"), 0o644)
	writeTestFile(t, repo, "b.txt", []byte("hello\n"), 0o644)
	featureSHA = commitAllTest(t, repo, "feature")
	runGitTest(t, repo, "checkout", "-q", "main")
	return repo, baseSHA, featureSHA
}
