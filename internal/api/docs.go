package api

import (
	_ "embed"
	"net/http"

	"github.com/labstack/echo/v4"
)

// openapiSpec is the OpenAPI 3 description of this API, served as-is and
// rendered by the /api/docs page.
//
//go:embed openapi.yaml
var openapiSpec []byte

// docsHTML renders the embedded spec with Redoc (loaded from a CDN).
const docsHTML = `<!doctype html>
<html lang="en">
<head>
  <meta charset="utf-8" />
  <meta name="viewport" content="width=device-width, initial-scale=1" />
  <title>VibeScore API</title>
  <style>body { margin: 0; padding: 0; }</style>
</head>
<body>
  <redoc spec-url="openapi.yaml"></redoc>
  <script src="https://cdn.redocly.com/redoc/latest/bundles/redoc.standalone.js"></script>
</body>
</html>`

// getOpenAPISpec serves the raw OpenAPI YAML document.
func (s *Server) getOpenAPISpec(c echo.Context) error {
	return c.Blob(http.StatusOK, "application/yaml; charset=utf-8", openapiSpec)
}

// getDocs serves the Redoc documentation viewer for the API.
func (s *Server) getDocs(c echo.Context) error {
	return c.HTML(http.StatusOK, docsHTML)
}
