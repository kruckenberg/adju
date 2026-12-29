// Package schemas embeds the versioned JSON artifact contracts and exposes
// shared validation helpers so every consumer uses one source of truth.
package schemas

import _ "embed"

// MetaV1Version is the schema_version value for meta.v1 artifacts.
const MetaV1Version = "meta.v1"

//go:embed meta.v1.json
var metaV1SchemaJSON []byte
