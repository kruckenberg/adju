package codecrawl

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

// ErrGitCommand reports a git invocation that failed for a reason other than
// one of the typed repository or ref conditions surfaced by ResolveRefs.
var ErrGitCommand = errors.New("codecrawl: git command failed")

// gitError records a failed git invocation. It unwraps to ErrGitCommand and
// to the underlying execution error (e.g. context.Canceled) so callers can
// classify failures without parsing diagnostic text.
type gitError struct {
	args     []string
	exitCode int
	stderr   string
	err      error
}

func (e *gitError) Error() string {
	msg := e.stderr
	if msg == "" && e.err != nil {
		msg = e.err.Error()
	}
	if msg != "" {
		return fmt.Sprintf("git %s: %s", strings.Join(e.args, " "), msg)
	}
	return fmt.Sprintf("git %s: exit status %d", strings.Join(e.args, " "), e.exitCode)
}

func (e *gitError) Unwrap() []error {
	if e.err == nil {
		return []error{ErrGitCommand}
	}
	return []error{ErrGitCommand, e.err}
}

// gitEnvOverrides are environment variables that either harden git against
// interactive/blocking behavior or keep the invocation read-only and
// network-free. Values are set explicitly so inherited process env can never
// weaken them (exec passes duplicate keys untouched, so the inherited entries
// must be removed first).
var gitEnvOverrides = map[string]string{
	"GIT_OPTIONAL_LOCKS":  "0",
	"GIT_TERMINAL_PROMPT": "0",
	"GIT_PAGER":           "cat",
	"GIT_NO_LAZY_FETCH":   "1",
	"GIT_ALLOW_PROTOCOL":  "",
}

// gitEnvDropped lists repo-locating and helper-launching variables that must
// not leak from the calling environment into codecrawl's git invocations.
// The target repository is selected exclusively by the explicit -C argument.
var gitEnvDropped = map[string]struct{}{
	"GIT_DIR":                          {},
	"GIT_WORK_TREE":                    {},
	"GIT_INDEX_FILE":                   {},
	"GIT_COMMON_DIR":                   {},
	"GIT_OBJECT_DIRECTORY":             {},
	"GIT_ALTERNATE_OBJECT_DIRECTORIES": {},
	"GIT_CONFIG_COUNT":                 {},
	"GIT_CONFIG_PARAMETERS":            {},
	"GIT_ASKPASS":                      {},
	"SSH_ASKPASS":                      {},
	"GIT_DIFF_OPTS":                    {},
	"GIT_EXTERNAL_DIFF":                {},
}

func gitEnv() []string {
	env := os.Environ()
	out := make([]string, 0, len(env)+len(gitEnvOverrides))
	for _, kv := range env {
		key := kv
		if i := strings.IndexByte(kv, '='); i >= 0 {
			key = kv[:i]
		}
		if _, drop := gitEnvDropped[key]; drop {
			continue
		}
		if _, override := gitEnvOverrides[key]; override {
			continue
		}
		out = append(out, kv)
	}
	for key, value := range gitEnvOverrides {
		out = append(out, key+"="+value)
	}
	return out
}

// runGit invokes git with an explicit argument slice (never through a shell),
// pinned global flags, hardened environment, and no pager. Global -c options
// override repository/global config so hostile local config cannot alter
// behavior: core.fsmonitor is disabled because diff-tree consults it.
func runGit(ctx context.Context, dir string, args ...string) ([]byte, error) {
	full := make([]string, 0, len(args)+5)
	full = append(full, "--no-pager", "-C", dir, "-c", "core.fsmonitor=false")
	full = append(full, args...)

	cmd := exec.CommandContext(ctx, "git", full...)
	cmd.Env = gitEnv()
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		ge := &gitError{
			args:     full,
			exitCode: -1,
			stderr:   collapseWhitespace(stderr.String()),
		}
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			ge.exitCode = exitErr.ExitCode()
		}
		if ctxErr := ctx.Err(); ctxErr != nil {
			ge.err = ctxErr
		} else {
			ge.err = err
		}
		return stdout.Bytes(), ge
	}
	return stdout.Bytes(), nil
}

func gitExitCode(err error) (int, bool) {
	var ge *gitError
	if errors.As(err, &ge) {
		return ge.exitCode, true
	}
	return 0, false
}

func collapseWhitespace(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// trimOutput removes the single trailing newline git terminates output with
// while preserving meaningful trailing characters (e.g. spaces in paths).
func trimOutput(b []byte) string {
	s := string(b)
	s = strings.TrimSuffix(s, "\n")
	s = strings.TrimSuffix(s, "\r")
	return s
}
