package schemas

import (
	"bytes"
	"errors"
	"fmt"
	"sync"
	"unicode/utf8"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

const metaV1SchemaID = "https://github.com/kruckenberg/adju/schemas/meta.v1.json"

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
		compiler := jsonschema.NewCompiler()
		if err := compiler.AddResource(metaV1SchemaID, doc); err != nil {
			metaV1Err = fmt.Errorf("register embedded meta.v1 schema: %w", err)
			return
		}
		compiledMetaV1Doc, metaV1Err = compiler.Compile(metaV1SchemaID)
		if metaV1Err != nil {
			metaV1Err = fmt.Errorf("compile embedded meta.v1 schema: %w", metaV1Err)
		}
	})
	return compiledMetaV1Doc, metaV1Err
}

// ValidateMetaV1 validates a meta.v1 artifact payload against the embedded
// JSON Schema. Validation errors include the failing instance location.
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
	return nil
}
