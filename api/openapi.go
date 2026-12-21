// Package api holds the OpenAPI contract, embedded so that the binary can
// serve it and print it.
package api

import _ "embed"

// OpenAPI is the content of api/openapi.json.
//
//go:embed openapi.json
var OpenAPI []byte
