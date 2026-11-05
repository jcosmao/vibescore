package api

import (
	_ "embed"
	"net/http"

	"github.com/labstack/echo/v5"
)

// redocJS is the Redoc standalone bundle, vendored and served from our own origin
// so it satisfies the app's CSP (script-src 'self') without an external CDN.
//
//go:embed redoc.standalone.js
var redocJS []byte

// docsHTML renders the (auto-generated) spec with the self-hosted Redoc bundle.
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
  <script src="redoc.js"></script>
</body>
</html>`

// getOpenAPISpec serves the OpenAPI document generated from the live route table
// (see buildOpenAPISpec, set in Register).
func (s *Server) getOpenAPISpec(c *echo.Context) error {
	return c.Blob(http.StatusOK, "application/json; charset=utf-8", s.openapi)
}

// getDocs serves the Redoc documentation viewer for the API.
func (s *Server) getDocs(c *echo.Context) error {
	return c.HTML(http.StatusOK, docsHTML)
}

// getRedocJS serves the vendored Redoc bundle (referenced by the docs page).
func (s *Server) getRedocJS(c *echo.Context) error {
	c.Response().Header().Set("Cache-Control", "public, max-age=86400")
	return c.Blob(http.StatusOK, "application/javascript; charset=utf-8", redocJS)
}
