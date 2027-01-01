package codecrawl

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/kruckenberg/adju/schemas"
)

// ExtractorVersion identifies this extraction implementation for artifact
// cache keying. Bump it whenever the payload for identical SHAs would change.
const ExtractorVersion = "v1"

// Meta is the meta.v1 artifact payload. Field order is the canonical JSON
// serialization order and must stay in sync with schemas/meta.v1.json.
type Meta struct {
	SchemaVersion string  `json:"schema_version"`
	MergeBaseSHA  string  `json:"merge_base_sha"`
	HeadSHA       string  `json:"head_sha"`
	Summary       Summary `json:"summary"`
	Files         []File  `json:"files"`
}

// Summary holds the aggregate counts for a meta.v1 artifact.
type Summary struct {
	FilesChanged int `json:"files_changed"`
	Additions    int `json:"additions"`
	Deletions    int `json:"deletions"`
	BinaryFiles  int `json:"binary_files"`
}

// File describes one changed path in merge_base_sha..head_sha.
type File struct {
	Status    string `json:"status"`
	Path      string `json:"path"`
	OldPath   string `json:"old_path,omitempty"`
	Additions int    `json:"additions"`
	Deletions int    `json:"deletions"`
	Binary    bool   `json:"binary"`
}

// ExtractMeta computes the canonical meta.v1 payload for the committed
// three-dot diff mergeBaseSHA..headSHA. The result contains no timestamps or
// machine-local paths and is byte-stable for identical repository object IDs.
func ExtractMeta(ctx context.Context, repoRoot, mergeBaseSHA, headSHA string) ([]byte, error) {
	if !isObjectID(mergeBaseSHA) {
		return nil, fmt.Errorf("codecrawl: invalid merge_base object id %q", mergeBaseSHA)
	}
	if !isObjectID(headSHA) {
		return nil, fmt.Errorf("codecrawl: invalid head object id %q", headSHA)
	}

	files, err := diffFiles(ctx, repoRoot, mergeBaseSHA, headSHA)
	if err != nil {
		return nil, err
	}
	if files == nil {
		files = []File{}
	}

	summary := Summary{FilesChanged: len(files)}
	for _, f := range files {
		summary.Additions += f.Additions
		summary.Deletions += f.Deletions
		if f.Binary {
			summary.BinaryFiles++
		}
	}

	meta := &Meta{
		SchemaVersion: schemas.MetaV1Version,
		MergeBaseSHA:  mergeBaseSHA,
		HeadSHA:       headSHA,
		Summary:       summary,
		Files:         files,
	}

	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(meta); err != nil {
		return nil, fmt.Errorf("codecrawl: encode meta.v1 artifact: %w", err)
	}
	return buf.Bytes(), nil
}

// diffTreeArgs builds the hardened two-tree diff command arguments comparing
// the merge-base tree with the head tree. All diff behavior that local config
// could influence is pinned explicitly.
func diffTreeArgs(mode, mergeBaseSHA, headSHA string) []string {
	return []string{
		"diff-tree", "-r", "-z", "--no-commit-id",
		"--find-renames",
		"--no-ext-diff", "--no-textconv", "--no-color", "--no-show-signature",
		"--diff-algorithm=myers", "--indent-heuristic",
		mode,
		mergeBaseSHA, headSHA,
	}
}

type rawEntry struct {
	status  byte
	oldPath []byte
	path    []byte
}

type numstatEntry struct {
	additions int
	deletions int
	binary    bool
}

func diffFiles(ctx context.Context, repoRoot, mergeBaseSHA, headSHA string) ([]File, error) {
	statusOut, err := runGit(ctx, repoRoot, diffTreeArgs("--name-status", mergeBaseSHA, headSHA)...)
	if err != nil {
		return nil, fmt.Errorf("codecrawl: diff name-status: %w", err)
	}
	numstatOut, err := runGit(ctx, repoRoot, diffTreeArgs("--numstat", mergeBaseSHA, headSHA)...)
	if err != nil {
		return nil, fmt.Errorf("codecrawl: diff numstat: %w", err)
	}

	entries, err := parseNameStatus(statusOut)
	if err != nil {
		return nil, err
	}
	stats, err := parseNumstat(numstatOut)
	if err != nil {
		return nil, err
	}

	files := make([]File, 0, len(entries))
	for _, e := range entries {
		key, normPath, normOld := entryKey(e)
		st, ok := stats[key]
		if !ok {
			return nil, fmt.Errorf("codecrawl: diff numstat missing entry for %q", normPath)
		}
		delete(stats, key)

		status, err := statusName(e.status)
		if err != nil {
			return nil, err
		}
		f := File{
			Status:    status,
			Path:      normPath,
			Additions: st.additions,
			Deletions: st.deletions,
			Binary:    st.binary,
		}
		if e.status == 'R' || e.status == 'C' {
			f.OldPath = normOld
		}
		files = append(files, f)
	}
	if len(stats) > 0 {
		return nil, fmt.Errorf("codecrawl: diff numstat has %d unmatched entries", len(stats))
	}

	slices.SortFunc(files, func(a, b File) int {
		if c := cmp.Compare(a.Path, b.Path); c != 0 {
			return c
		}
		if c := cmp.Compare(a.OldPath, b.OldPath); c != 0 {
			return c
		}
		return cmp.Compare(a.Status, b.Status)
	})
	return files, nil
}

func entryKey(e rawEntry) (key, normPath, normOld string) {
	if e.status == 'R' || e.status == 'C' {
		return string(e.oldPath) + "\x00" + string(e.path), normalizePath(e.path), normalizePath(e.oldPath)
	}
	return "\x00" + string(e.path), normalizePath(e.path), ""
}

func parseNameStatus(out []byte) ([]rawEntry, error) {
	tokens := splitNUL(out)
	entries := make([]rawEntry, 0, len(tokens)/2)
	for i := 0; i < len(tokens); {
		tok := tokens[i]
		i++
		st, err := parseStatusToken(tok)
		if err != nil {
			return nil, err
		}
		if st == 'R' || st == 'C' {
			if i+1 >= len(tokens) {
				return nil, errors.New("codecrawl: truncated rename/copy entry from git diff-tree")
			}
			oldPath, newPath := tokens[i], tokens[i+1]
			i += 2
			if len(oldPath) == 0 || len(newPath) == 0 {
				return nil, errors.New("codecrawl: empty path in rename/copy entry from git diff-tree")
			}
			entries = append(entries, rawEntry{status: st, oldPath: oldPath, path: newPath})
			continue
		}
		if i >= len(tokens) {
			return nil, errors.New("codecrawl: truncated path entry from git diff-tree")
		}
		p := tokens[i]
		i++
		if len(p) == 0 {
			return nil, errors.New("codecrawl: empty path entry from git diff-tree")
		}
		entries = append(entries, rawEntry{status: st, path: p})
	}
	return entries, nil
}

func parseStatusToken(tok []byte) (byte, error) {
	if len(tok) == 0 {
		return 0, errors.New("codecrawl: empty diff status token from git diff-tree")
	}
	st := tok[0]
	switch st {
	case 'A', 'C', 'D', 'M', 'R', 'T':
	default:
		return 0, fmt.Errorf("codecrawl: unsupported diff status %q from git diff-tree", string(tok))
	}
	for _, c := range tok[1:] {
		if c < '0' || c > '9' {
			return 0, fmt.Errorf("codecrawl: unsupported diff status %q from git diff-tree", string(tok))
		}
	}
	return st, nil
}

func statusName(st byte) (string, error) {
	switch st {
	case 'A':
		return "added", nil
	case 'C':
		return "copied", nil
	case 'D':
		return "deleted", nil
	case 'M':
		return "modified", nil
	case 'R':
		return "renamed", nil
	case 'T':
		return "type_changed", nil
	default:
		return "", fmt.Errorf("codecrawl: unsupported diff status %q", string([]byte{st}))
	}
}

func parseNumstat(out []byte) (map[string]numstatEntry, error) {
	tokens := splitNUL(out)
	stats := make(map[string]numstatEntry, len(tokens)/2)
	for i := 0; i < len(tokens); {
		tok := tokens[i]
		i++
		first := bytes.IndexByte(tok, '\t')
		if first < 0 {
			return nil, fmt.Errorf("codecrawl: malformed numstat token %q", string(tok))
		}
		secondRel := bytes.IndexByte(tok[first+1:], '\t')
		if secondRel < 0 {
			return nil, fmt.Errorf("codecrawl: malformed numstat token %q", string(tok))
		}
		second := first + 1 + secondRel
		addField := string(tok[:first])
		delField := string(tok[first+1 : second])
		rest := tok[second+1:]

		var key string
		if len(rest) == 0 {
			// Rename/copy entries encode their paths as two following NUL
			// tokens: "<add>\t<del>\t\0<old>\0<new>\0".
			if i+1 >= len(tokens) {
				return nil, errors.New("codecrawl: truncated rename/copy numstat entry")
			}
			oldPath, newPath := tokens[i], tokens[i+1]
			i += 2
			if len(oldPath) == 0 || len(newPath) == 0 {
				return nil, errors.New("codecrawl: empty path in rename/copy numstat entry")
			}
			key = string(oldPath) + "\x00" + string(newPath)
		} else {
			key = "\x00" + string(rest)
		}

		entry, err := parseNumstatCounts(addField, delField)
		if err != nil {
			return nil, err
		}
		if _, dup := stats[key]; dup {
			return nil, fmt.Errorf("codecrawl: duplicate numstat entry for %q", normalizePath([]byte(rest)))
		}
		stats[key] = entry
	}
	return stats, nil
}

func parseNumstatCounts(addField, delField string) (numstatEntry, error) {
	if addField == "-" || delField == "-" {
		if addField != "-" || delField != "-" {
			return numstatEntry{}, fmt.Errorf("codecrawl: inconsistent binary numstat counts %q/%q", addField, delField)
		}
		return numstatEntry{binary: true}, nil
	}
	adds, err := strconv.Atoi(addField)
	if err != nil || adds < 0 {
		return numstatEntry{}, fmt.Errorf("codecrawl: invalid numstat additions %q", addField)
	}
	dels, err := strconv.Atoi(delField)
	if err != nil || dels < 0 {
		return numstatEntry{}, fmt.Errorf("codecrawl: invalid numstat deletions %q", delField)
	}
	return numstatEntry{additions: adds, deletions: dels}, nil
}

func splitNUL(b []byte) [][]byte {
	if len(b) == 0 {
		return nil
	}
	parts := bytes.Split(b, []byte{0})
	if n := len(parts); n > 0 && len(parts[n-1]) == 0 {
		parts = parts[:n-1]
	}
	return parts
}

// normalizePath converts raw git path bytes to valid UTF-8, replacing invalid
// byte sequences deterministically with U+FFFD.
func normalizePath(raw []byte) string {
	s := string(raw)
	if utf8.ValidString(s) {
		return s
	}
	return strings.ToValidUTF8(s, string(utf8.RuneError))
}
