package schemas

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"unicode/utf8"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

var (
	metaV1Once        sync.Once
	compiledMetaV1Doc *jsonschema.Schema
	metaV1Err         error
)

func compiledMetaV1() (*jsonschema.Schema, error) {
	metaV1Once.Do(func() {
		doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(metaV1SchemaJSON))
		if err != nil {
			metaV1Err = fmt.Errorf("parse embedded meta.v1 schema: %w", err)
			return
		}
		obj, ok := doc.(map[string]any)
		if !ok {
			metaV1Err = errors.New("parse embedded meta.v1 schema: root is not an object")
			return
		}
		schemaID, ok := obj["$id"].(string)
		if !ok || schemaID == "" {
			metaV1Err = errors.New("parse embedded meta.v1 schema: missing $id")
			return
		}
		compiler := jsonschema.NewCompiler()
		if err := compiler.AddResource(schemaID, doc); err != nil {
			metaV1Err = fmt.Errorf("register embedded meta.v1 schema: %w", err)
			return
		}
		compiledMetaV1Doc, metaV1Err = compiler.Compile(schemaID)
		if metaV1Err != nil {
			metaV1Err = fmt.Errorf("compile embedded meta.v1 schema: %w", metaV1Err)
		}
	})
	return compiledMetaV1Doc, metaV1Err
}

type metaV1Artifact struct {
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

// ValidateMetaV1 validates a meta.v1 artifact payload against the embedded
// JSON Schema and the contract's cross-field invariants (sorted files,
// consistent summary totals, and distinct old_path on renames/copies).
// Validation errors include the failing instance location or field.
func ValidateMetaV1(data []byte) error {
	if !utf8.Valid(data) {
		return errors.New("parse meta.v1 artifact: input is not valid UTF-8")
	}
	schema, err := compiledMetaV1()
	if err != nil {
		return err
	}
	instance, err := jsonschema.UnmarshalJSON(bytes.NewReader(data))
	if err != nil {
		return fmt.Errorf("parse meta.v1 artifact: %w", err)
	}
	if err := schema.Validate(instance); err != nil {
		return fmt.Errorf("meta.v1 validation failed: %w", err)
	}

	var artifact metaV1Artifact
	if err := json.Unmarshal(data, &artifact); err != nil {
		return fmt.Errorf("meta.v1 validation failed: %w", err)
	}
	if err := validateMetaV1Invariants(artifact); err != nil {
		return fmt.Errorf("meta.v1 validation failed: %w", err)
	}
	return nil
}

func validateMetaV1Invariants(artifact metaV1Artifact) error {
	if artifact.SchemaVersion != MetaV1Version {
		return fmt.Errorf("schema_version = %q, want %q", artifact.SchemaVersion, MetaV1Version)
	}
	if artifact.Summary.FilesChanged != len(artifact.Files) {
		return fmt.Errorf("summary.files_changed = %d, want %d", artifact.Summary.FilesChanged, len(artifact.Files))
	}

	var additions, deletions, binaryFiles int
	for i, file := range artifact.Files {
		if (file.Status == "renamed" || file.Status == "copied") && file.OldPath == file.Path {
			return fmt.Errorf("files[%d].old_path must differ from path for %q", i, file.Status)
		}
		if i > 0 {
			prev := artifact.Files[i-1]
			if c := cmp.Compare(prev.Path, file.Path); c > 0 ||
				(c == 0 && cmp.Compare(prev.OldPath, file.OldPath) > 0) ||
				(c == 0 && prev.OldPath == file.OldPath && cmp.Compare(prev.Status, file.Status) > 0) {
				return fmt.Errorf("files[%d] is out of order: %q after %q", i, file.Path, prev.Path)
			}
		}
		additions += file.Additions
		deletions += file.Deletions
		if file.Binary {
			binaryFiles++
		}
	}

	if artifact.Summary.Additions != additions {
		return fmt.Errorf("summary.additions = %d, want %d", artifact.Summary.Additions, additions)
	}
	if artifact.Summary.Deletions != deletions {
		return fmt.Errorf("summary.deletions = %d, want %d", artifact.Summary.Deletions, deletions)
	}
	if artifact.Summary.BinaryFiles != binaryFiles {
		return fmt.Errorf("summary.binary_files = %d, want %d", artifact.Summary.BinaryFiles, binaryFiles)
	}
	return nil
}
