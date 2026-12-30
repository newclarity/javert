// Package apiv1 holds the description of version 1 of the service's requests,
// in OpenAPI. Package localapi answers them.
package apiv1

import (
	_ "embed"
)

// Document is openapi.yaml.
//
//go:embed openapi.yaml
var Document []byte
