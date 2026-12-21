// Package assets holds the files that ship inside the binary: the OpenAPI spec
// snapshot, the catalog of WebSocket channels and flat-file datasets, and the
// agent guide. These files are the source; edit them here.
package assets

import _ "embed"

//go:embed openapi.json
var OpenAPI []byte

//go:embed catalog.json
var Catalog []byte

//go:embed AGENTS.md
var AgentGuide string
