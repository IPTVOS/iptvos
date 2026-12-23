package apiv1

import (
	_ "embed"
	"net/http"
)

// openapiJSON is the contract of v1 (OpenAPI 3.1): billing modules code
// against it and the panel's /api-docs page shows it. Change it with the
// endpoints; TestOpenAPI checks that both list the same routes and codes.
//
//go:embed openapi.json
var openapiJSON []byte

// openAPI: GET /api/v1/openapi.json, without a key.
func (a *API) openAPI(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "public, max-age=300")
	_, _ = w.Write(openapiJSON)
}
