package schemas_test

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/kruckenberg/adju/schemas"
)

const fixturePath = "../fixtures/simple-diff/meta.v1.json"

type metaV1Fixture struct {
	SchemaVersion string        `json:"schema_version"`
	MergeBaseSHA  string        `json:"merge_base_sha"`
	HeadSHA       string        `json:"head_sha"`
	Summary       metaV1Summary `json:"summary"`
	Files         []metaV1File  `json:"files"`
}

type metaV1Summary struct {
	FilesChanged int `json:"files_changed"`
	Additions    int `json:"additions"`
	Deletions    int `json:"deletions"`
	BinaryFiles  int `json:"binary_files"`
}

type metaV1File struct {
	Status    string `json:"status"`
	Path      string `json:"path"`
	OldPath   string `json:"old_path,omitempty"`
	Additions int    `json:"additions"`
	Deletions int    `json:"deletions"`
	Binary    bool   `json:"binary"`
}

func readFixture(t *testing.T) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.FromSlash(fixturePath))
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	return data
}

func decodeBase(t *testing.T) map[string]any {
	t.Helper()
	var obj map[string]any
	if err := json.Unmarshal(readFixture(t), &obj); err != nil {
		t.Fatalf("decode fixture: %v", err)
	}
	return obj
}

func filesOf(t *testing.T, obj map[string]any) []any {
	t.Helper()
	files, ok := obj["files"].([]any)
	if !ok {
		t.Fatalf("fixture files is not an array: %T", obj["files"])
	}
	return files
}

func fileAt(t *testing.T, obj map[string]any, i int) map[string]any {
	t.Helper()
	files := filesOf(t, obj)
	if i < 0 || i >= len(files) {
		t.Fatalf("file index %d out of range (len %d)", i, len(files))
	}
	file, ok := files[i].(map[string]any)
	if !ok {
		t.Fatalf("fixture file %d is not an object: %T", i, files[i])
	}
	return file
}

func TestMetaV1FixtureValid(t *testing.T) {
	data := readFixture(t)
	if !utf8.Valid(data) {
		t.Fatal("fixture is not valid UTF-8")
	}
	if err := schemas.ValidateMetaV1(data); err != nil {
		t.Fatalf("fixture did not validate against meta.v1: %v", err)
	}

	var fixture metaV1Fixture
	if err := json.Unmarshal(data, &fixture); err != nil {
		t.Fatalf("unmarshal fixture: %v", err)
	}
	if fixture.SchemaVersion != schemas.MetaV1Version {
		t.Errorf("schema_version = %q, want %q", fixture.SchemaVersion, schemas.MetaV1Version)
	}
	for name, sha := range map[string]string{
		"merge_base_sha": fixture.MergeBaseSHA,
		"head_sha":       fixture.HeadSHA,
	} {
		if sha == "" {
			t.Errorf("%s is empty", name)
		}
		for _, r := range sha {
			if (r < '0' || r > '9') && (r < 'a' || r > 'f') {
				t.Errorf("%s = %q is not lowercase hex", name, sha)
				break
			}
		}
	}

	var additions, deletions, binaryFiles int
	hasBinary, hasRename, hasNonASCII := false, false, false
	for i, file := range fixture.Files {
		if !utf8.ValidString(file.Path) || file.Path == "" {
			t.Errorf("files[%d].path is empty or invalid UTF-8", i)
		}
		if file.OldPath != "" && !utf8.ValidString(file.OldPath) {
			t.Errorf("files[%d].old_path is invalid UTF-8", i)
		}
		for _, r := range file.Path + file.OldPath {
			if r > 0x7f {
				hasNonASCII = true
				break
			}
		}
		if file.Status == "renamed" || file.Status == "copied" {
			hasRename = true
			if file.OldPath == "" {
				t.Errorf("files[%d] status %q requires old_path", i, file.Status)
			}
		} else if file.OldPath != "" {
			t.Errorf("files[%d] status %q must not have old_path", i, file.Status)
		}
		if file.Binary {
			hasBinary = true
			if file.Additions != 0 || file.Deletions != 0 {
				t.Errorf("files[%d] binary entry has non-zero line counts", i)
			}
			binaryFiles++
		}
		additions += file.Additions
		deletions += file.Deletions

		if i > 0 {
			prev := fixture.Files[i-1]
			if c := cmp.Compare(prev.Path, file.Path); c > 0 ||
				(c == 0 && cmp.Compare(prev.OldPath, file.OldPath) > 0) ||
				(c == 0 && prev.OldPath == file.OldPath && cmp.Compare(prev.Status, file.Status) > 0) {
				t.Errorf("files are not sorted at index %d: %q after %q", i, file.Path, prev.Path)
			}
		}
	}

	if fixture.Summary.FilesChanged != len(fixture.Files) {
		t.Errorf("summary.files_changed = %d, want %d", fixture.Summary.FilesChanged, len(fixture.Files))
	}
	if fixture.Summary.Additions != additions {
		t.Errorf("summary.additions = %d, want %d", fixture.Summary.Additions, additions)
	}
	if fixture.Summary.Deletions != deletions {
		t.Errorf("summary.deletions = %d, want %d", fixture.Summary.Deletions, deletions)
	}
	if fixture.Summary.BinaryFiles != binaryFiles {
		t.Errorf("summary.binary_files = %d, want %d", fixture.Summary.BinaryFiles, binaryFiles)
	}
	if !hasBinary {
		t.Error("fixture should include a binary file entry")
	}
	if !hasRename {
		t.Error("fixture should include a renamed/copied file entry with old_path")
	}
	if !hasNonASCII {
		t.Error("fixture should include a non-ASCII path")
	}
}

func TestMetaV1SHALengthAgnostic(t *testing.T) {
	tests := []struct {
		name string
		sha  string
	}{
		{name: "sha1-40", sha: strings.Repeat("a", 40)},
		{name: "sha256-64", sha: strings.Repeat("b", 64)},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			obj := decodeBase(t)
			obj["merge_base_sha"] = tc.sha
			obj["head_sha"] = strings.Repeat("c", len(tc.sha))
			data, err := json.Marshal(obj)
			if err != nil {
				t.Fatal(err)
			}
			if err := schemas.ValidateMetaV1(data); err != nil {
				t.Fatalf("SHA length %d should validate: %v", len(tc.sha), err)
			}
		})
	}
}

func TestMetaV1ValidVariations(t *testing.T) {
	t.Run("empty diff", func(t *testing.T) {
		data := []byte(`{
			"schema_version": "meta.v1",
			"merge_base_sha": "1111111111111111111111111111111111111111",
			"head_sha": "1111111111111111111111111111111111111111",
			"summary": {"files_changed": 0, "additions": 0, "deletions": 0, "binary_files": 0},
			"files": []
		}`)
		if err := schemas.ValidateMetaV1(data); err != nil {
			t.Fatalf("empty diff should validate: %v", err)
		}
	})

	t.Run("copied with old_path", func(t *testing.T) {
		obj := decodeBase(t)
		rename := fileAt(t, obj, 4)
		rename["status"] = "copied"
		data, err := json.Marshal(obj)
		if err != nil {
			t.Fatal(err)
		}
		if err := schemas.ValidateMetaV1(data); err != nil {
			t.Fatalf("copied entry with old_path should validate: %v", err)
		}
	})
}

func TestMetaV1RejectsInvalid(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(t *testing.T, obj map[string]any)
	}{
		{
			name: "missing schema_version",
			mutate: func(t *testing.T, obj map[string]any) {
				delete(obj, "schema_version")
			},
		},
		{
			name: "wrong schema_version",
			mutate: func(t *testing.T, obj map[string]any) {
				obj["schema_version"] = "meta.v2"
			},
		},
		{
			name: "missing merge_base_sha",
			mutate: func(t *testing.T, obj map[string]any) {
				delete(obj, "merge_base_sha")
			},
		},
		{
			name: "missing head_sha",
			mutate: func(t *testing.T, obj map[string]any) {
				delete(obj, "head_sha")
			},
		},
		{
			name: "missing summary",
			mutate: func(t *testing.T, obj map[string]any) {
				delete(obj, "summary")
			},
		},
		{
			name: "missing files",
			mutate: func(t *testing.T, obj map[string]any) {
				delete(obj, "files")
			},
		},
		{
			name: "extra top-level repo_root",
			mutate: func(t *testing.T, obj map[string]any) {
				obj["repo_root"] = "/home/example/adju"
			},
		},
		{
			name: "extra top-level timestamp",
			mutate: func(t *testing.T, obj map[string]any) {
				obj["timestamp"] = "2026-12-27T00:00:00Z"
			},
		},
		{
			name: "extra summary field",
			mutate: func(t *testing.T, obj map[string]any) {
				obj["summary"].(map[string]any)["extra"] = 1
			},
		},
		{
			name: "missing summary field",
			mutate: func(t *testing.T, obj map[string]any) {
				delete(obj["summary"].(map[string]any), "binary_files")
			},
		},
		{
			name: "negative summary count",
			mutate: func(t *testing.T, obj map[string]any) {
				obj["summary"].(map[string]any)["additions"] = -1
			},
		},
		{
			name: "summary files_changed mismatch",
			mutate: func(t *testing.T, obj map[string]any) {
				obj["summary"].(map[string]any)["files_changed"] = 999
			},
		},
		{
			name: "summary additions mismatch",
			mutate: func(t *testing.T, obj map[string]any) {
				obj["summary"].(map[string]any)["additions"] = 19
			},
		},
		{
			name: "summary deletions mismatch",
			mutate: func(t *testing.T, obj map[string]any) {
				obj["summary"].(map[string]any)["deletions"] = 11
			},
		},
		{
			name: "summary binary_files mismatch",
			mutate: func(t *testing.T, obj map[string]any) {
				obj["summary"].(map[string]any)["binary_files"] = 0
			},
		},
		{
			name: "unsorted files",
			mutate: func(t *testing.T, obj map[string]any) {
				files := filesOf(t, obj)
				files[0], files[1] = files[1], files[0]
			},
		},
		{
			name: "rename old_path equals path",
			mutate: func(t *testing.T, obj map[string]any) {
				file := fileAt(t, obj, 4)
				file["old_path"] = file["path"]
			},
		},
		{
			name: "copy old_path equals path",
			mutate: func(t *testing.T, obj map[string]any) {
				file := fileAt(t, obj, 4)
				file["status"] = "copied"
				file["old_path"] = file["path"]
			},
		},
		{
			name: "files wrong type",
			mutate: func(t *testing.T, obj map[string]any) {
				obj["files"] = "not-an-array"
			},
		},
		{
			name: "extra file field",
			mutate: func(t *testing.T, obj map[string]any) {
				fileAt(t, obj, 0)["mode"] = "100644"
			},
		},
		{
			name: "missing file required field",
			mutate: func(t *testing.T, obj map[string]any) {
				delete(fileAt(t, obj, 3), "binary")
			},
		},
		{
			name: "wrong binary type",
			mutate: func(t *testing.T, obj map[string]any) {
				fileAt(t, obj, 3)["binary"] = "false"
			},
		},
		{
			name: "negative file count",
			mutate: func(t *testing.T, obj map[string]any) {
				fileAt(t, obj, 3)["deletions"] = -1
			},
		},
		{
			name: "invalid status",
			mutate: func(t *testing.T, obj map[string]any) {
				fileAt(t, obj, 3)["status"] = "moved"
			},
		},
		{
			name: "empty path",
			mutate: func(t *testing.T, obj map[string]any) {
				fileAt(t, obj, 3)["path"] = ""
			},
		},
		{
			name: "renamed missing old_path",
			mutate: func(t *testing.T, obj map[string]any) {
				delete(fileAt(t, obj, 4), "old_path")
			},
		},
		{
			name: "copied missing old_path",
			mutate: func(t *testing.T, obj map[string]any) {
				file := fileAt(t, obj, 4)
				file["status"] = "copied"
				delete(file, "old_path")
			},
		},
		{
			name: "old_path empty",
			mutate: func(t *testing.T, obj map[string]any) {
				fileAt(t, obj, 4)["old_path"] = ""
			},
		},
		{
			name: "modified with old_path",
			mutate: func(t *testing.T, obj map[string]any) {
				fileAt(t, obj, 3)["old_path"] = "src/previous.go"
			},
		},
		{
			name: "added with old_path",
			mutate: func(t *testing.T, obj map[string]any) {
				fileAt(t, obj, 0)["old_path"] = "assets/previous.png"
			},
		},
		{
			name: "binary with additions",
			mutate: func(t *testing.T, obj map[string]any) {
				fileAt(t, obj, 0)["additions"] = 1
			},
		},
		{
			name: "binary with deletions",
			mutate: func(t *testing.T, obj map[string]any) {
				fileAt(t, obj, 0)["deletions"] = 1
			},
		},
		{
			name: "empty merge_base_sha",
			mutate: func(t *testing.T, obj map[string]any) {
				obj["merge_base_sha"] = ""
			},
		},
		{
			name: "empty head_sha",
			mutate: func(t *testing.T, obj map[string]any) {
				obj["head_sha"] = ""
			},
		},
		{
			name: "uppercase sha",
			mutate: func(t *testing.T, obj map[string]any) {
				obj["merge_base_sha"] = strings.Repeat("A", 40)
			},
		},
		{
			name: "non-hex sha",
			mutate: func(t *testing.T, obj map[string]any) {
				obj["head_sha"] = strings.Repeat("g", 40)
			},
		},
		{
			name: "duplicate file entry",
			mutate: func(t *testing.T, obj map[string]any) {
				files := filesOf(t, obj)
				duplicate, err := json.Marshal(fileAt(t, obj, 0))
				if err != nil {
					t.Fatal(err)
				}
				var decoded any
				if err := json.Unmarshal(duplicate, &decoded); err != nil {
					t.Fatal(err)
				}
				obj["files"] = append(files, decoded)
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			obj := decodeBase(t)
			tc.mutate(t, obj)
			data, err := json.Marshal(obj)
			if err != nil {
				t.Fatalf("marshal mutated fixture: %v", err)
			}
			if err := schemas.ValidateMetaV1(data); err == nil {
				t.Fatal("payload unexpectedly validated")
			}
		})
	}

	t.Run("invalid JSON", func(t *testing.T) {
		if err := schemas.ValidateMetaV1([]byte("{")); err == nil {
			t.Fatal("malformed JSON unexpectedly validated")
		}
	})

	t.Run("invalid UTF-8", func(t *testing.T) {
		data := bytes.Replace(
			readFixture(t),
			[]byte("src/app.go"),
			[]byte{'s', 'r', 'c', '/', 'b', 'a', 'd', 0xff, '.', 'g', 'o'},
			1,
		)
		if utf8.Valid(data) {
			t.Fatal("test input is unexpectedly valid UTF-8")
		}
		if err := schemas.ValidateMetaV1(data); err == nil {
			t.Fatal("invalid UTF-8 payload unexpectedly validated")
		}
	})

	for _, status := range []string{"unmerged", "unknown", "pairing_broken"} {
		t.Run("unreachable status "+status, func(t *testing.T) {
			obj := decodeBase(t)
			fileAt(t, obj, 3)["status"] = status
			data, err := json.Marshal(obj)
			if err != nil {
				t.Fatal(err)
			}
			if err := schemas.ValidateMetaV1(data); err == nil {
				t.Fatalf("status %q unexpectedly validated", status)
			}
		})
	}

	for _, length := range []int{1, 39, 41, 63, 65} {
		t.Run(fmt.Sprintf("sha length %d", length), func(t *testing.T) {
			obj := decodeBase(t)
			obj["merge_base_sha"] = strings.Repeat("a", length)
			data, err := json.Marshal(obj)
			if err != nil {
				t.Fatal(err)
			}
			if err := schemas.ValidateMetaV1(data); err == nil {
				t.Fatalf("SHA length %d unexpectedly validated", length)
			}
		})
	}

	for name, replacement := range map[string][2][]byte{
		"decimal count":     {[]byte(`"additions": 12`), []byte(`"additions": 12.0`)},
		"overflowing count": {[]byte(`"files_changed": 5`), []byte(`"files_changed": 1e999`)},
	} {
		t.Run(name, func(t *testing.T) {
			data := bytes.Replace(readFixture(t), replacement[0], replacement[1], 1)
			if bytes.Equal(data, readFixture(t)) {
				t.Fatal("fixture replacement did not match")
			}
			if err := schemas.ValidateMetaV1(data); err == nil {
				t.Fatal("payload unexpectedly validated")
			}
		})
	}
}

func TestMetaV1ValidationErrorIncludesLocation(t *testing.T) {
	obj := decodeBase(t)
	obj["repo_root"] = "/home/example/adju"
	data, err := json.Marshal(obj)
	if err != nil {
		t.Fatal(err)
	}
	err = schemas.ValidateMetaV1(data)
	if err == nil {
		t.Fatal("payload with repo_root unexpectedly validated")
	}
	if !strings.Contains(err.Error(), "repo_root") {
		t.Fatalf("validation error does not mention offending property: %v", err)
	}
}
