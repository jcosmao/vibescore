package api

import (
	"net/http"

	"github.com/labstack/echo/v4"
)

// docsHTML renders the (auto-generated) spec with Redoc, loaded from a CDN.
const docsHTML = `<!doctype html>
<html lang="en">
<head>
  <meta charset="utf-8" />
  <meta name="viewport" content="width=device-width, initial-scale=1" />
  <title>VibeScore API</title>
  <style>body { margin: 0; padding: 0; }</style>
</head>
<body>
  <redoc spec-url="openapi.json"></redoc>
  <script src="https://cdn.redocly.com/redoc/latest/bundles/redoc.standalone.js"></script>
</body>
</html>`

// getOpenAPISpec serves the OpenAPI document generated from the live route table
// (see buildOpenAPISpec, set in Register).
func (s *Server) getOpenAPISpec(c echo.Context) error {
	return c.Blob(http.StatusOK, "application/json; charset=utf-8", s.openapi)
}

// getDocs serves the Redoc documentation viewer for the API.
func (s *Server) getDocs(c echo.Context) error {
	return c.HTML(http.StatusOK, docsHTML)
}
