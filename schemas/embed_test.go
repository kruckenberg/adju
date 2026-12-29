package schemas

import (
	"encoding/json"
	"testing"
)

func TestEmbeddedMetaV1Schema(t *testing.T) {
	if len(metaV1SchemaJSON) == 0 {
		t.Fatal("embedded meta.v1 schema is empty")
	}
	if !json.Valid(metaV1SchemaJSON) {
		t.Fatal("embedded meta.v1 schema is not valid JSON")
	}

	var doc map[string]any
	if err := json.Unmarshal(metaV1SchemaJSON, &doc); err != nil {
		t.Fatalf("unmarshal embedded schema: %v", err)
	}
	if got := doc["$schema"]; got != "https://json-schema.org/draft/2020-12/schema" {
		t.Fatalf("$schema = %v, want draft 2020-12", got)
	}
	if got := doc["$id"]; got != "https://github.com/kruckenberg/adju/schemas/meta.v1.json" {
		t.Fatalf("$id = %v", got)
	}
	if MetaV1Version != "meta.v1" {
		t.Fatalf("MetaV1Version = %q, want meta.v1", MetaV1Version)
	}
}
