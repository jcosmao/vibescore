// Command server runs the VibeScore HTTP API (Echo) and serves the embedded Vue
// SPA.
//
//	server --db vibescore.db --root ~/nas.lan/guitare/GuitarPro --addr :8080
package main

import (
	"errors"
	"flag"
	"io/fs"
	"log"
	"net/http"
	"path/filepath"
	"strings"

	"github.com/labstack/echo/v4"
	"github.com/labstack/echo/v4/middleware"

	"vibescore/internal/api"
	"vibescore/internal/store"
	"vibescore/web"
)

func main() {
	dbPath := flag.String("db", "vibescore.db", "path to the SQLite index database")
	root := flag.String("root", "", "collection root (enables POST /api/reindex)")
	addr := flag.String("addr", ":8080", "listen address")
	backing := flag.String("backing", "", "directory for uploaded backing tracks (default: <db dir>/backing)")
	dev := flag.Bool("dev", false, "enable permissive CORS for the Vite dev server")
	flag.Parse()

	backingDir := *backing
	if backingDir == "" {
		backingDir = filepath.Join(filepath.Dir(*dbPath), "backing")
	}

	st, err := store.Open(*dbPath)
	if err != nil {
		log.Fatalf("open db: %v", err)
	}
	defer st.Close()

	e := echo.New()
	e.HideBanner = true
	e.Use(middleware.Recover())
	e.Use(middleware.Logger())
	if *dev {
		e.Use(middleware.CORS())
	}

	// Serve the embedded SPA (static assets + index.html fallback) for every
	// non-/api path. Registered before the API so the static middleware runs in
	// the chain, but it skips /api so API routes are reached.
	serveSPA(e, web.Dist())

	api.New(st, *root, backingDir).Register(e)

	log.Printf("vibescore listening on %s (db=%s)", *addr, *dbPath)
	if err := e.Start(*addr); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
}

// serveSPA serves the embedded SPA via static middleware. Using middleware
// (rather than a "/*" route) keeps the router tree free of a catch-all that
// would otherwise shadow the API's deeper parameter routes. HTML5:true falls
// back to index.html for client-side routes; the Skipper lets /api through.
func serveSPA(e *echo.Echo, fsys fs.FS) {
	e.Use(middleware.StaticWithConfig(middleware.StaticConfig{
		Root:       ".",
		Filesystem: http.FS(fsys),
		HTML5:      true,
		Skipper: func(c echo.Context) bool {
			return strings.HasPrefix(c.Request().URL.Path, "/api/")
		},
	}))
}
