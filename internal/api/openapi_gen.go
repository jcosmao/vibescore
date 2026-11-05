package api

import (
	"encoding/json"
	"sort"
	"strings"

	"github.com/labstack/echo/v5"
)

// buildOpenAPISpec generates an OpenAPI 3 document from Echo's live route table,
// so the API docs (/api/docs, rendered by Redoc) always reflect the routes that
// are actually registered — no hand-maintained spec to drift out of date.
//
// It documents every path + method with a tag (the first path segment) and its
// path parameters. Bodies/response schemas aren't introspectable from the router,
// so operations carry a generic 200 response; the goal is a complete, current
// reference of what exists, not exhaustive schemas.
func buildOpenAPISpec(e *echo.Echo) []byte {
	paths := map[string]map[string]any{}
	for _, r := range e.Router().Routes() {
		if !strings.HasPrefix(r.Path, "/api") {
			continue
		}
		m := strings.ToLower(r.Method)
		switch m {
		case "head", "options", "connect", "trace", "":
			continue
		}
		p := openapiPath(r.Path)
		if paths[p] == nil {
			paths[p] = map[string]any{}
		}
		op := map[string]any{
			"summary":   strings.ToUpper(r.Method) + " " + r.Path,
			"tags":      []string{openapiTag(r.Path)},
			"responses": map[string]any{"200": map[string]any{"description": "OK"}},
		}
		if params := openapiParams(r.Path); len(params) > 0 {
			op["parameters"] = params
		}
		paths[p][m] = op
	}
	doc := map[string]any{
		"openapi": "3.0.3",
		"info": map[string]any{
			"title":       "VibeScore API",
			"version":     "auto",
			"description": "Auto-generated from the live route table. Most endpoints are behind the SSO proxy; the /api/public/* routes are unauthenticated, token-scoped, read-only.",
		},
		"paths": paths,
	}
	b, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return []byte(`{"openapi":"3.0.3","info":{"title":"VibeScore API","version":"auto"},"paths":{}}`)
	}
	return b
}

// openapiPath converts Echo's ":id" params to OpenAPI's "{id}".
func openapiPath(p string) string {
	parts := strings.Split(p, "/")
	for i, seg := range parts {
		if strings.HasPrefix(seg, ":") {
			parts[i] = "{" + seg[1:] + "}"
		}
	}
	return strings.Join(parts, "/")
}

// openapiTag groups operations by the first segment after /api (songs, soundfont,
// public, reindex, …).
func openapiTag(p string) string {
	parts := strings.Split(strings.TrimPrefix(p, "/api/"), "/")
	if len(parts) > 0 && parts[0] != "" {
		return parts[0]
	}
	return "api"
}

// openapiParams describes each ":param" / "{param}" in the path as a required
// string path parameter.
func openapiParams(p string) []map[string]any {
	var out []map[string]any
	seen := map[string]bool{}
	for _, seg := range strings.Split(p, "/") {
		if !strings.HasPrefix(seg, ":") {
			continue
		}
		name := seg[1:]
		if seen[name] {
			continue
		}
		seen[name] = true
		out = append(out, map[string]any{
			"name": name, "in": "path", "required": true,
			"schema": map[string]any{"type": "string"},
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i]["name"].(string) < out[j]["name"].(string) })
	return out
}
