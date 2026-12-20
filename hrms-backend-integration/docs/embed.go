package docs

import _ "embed"

// OpenAPIYAML contains the API contract embedded into the server binary.
//
//go:embed openapi.yaml
var OpenAPIYAML []byte
