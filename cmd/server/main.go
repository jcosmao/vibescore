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
	"os"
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
	soundfontDir := flag.String("soundfont-dir", envOr("SOUNDFONT_DIR", ""), "directory of uploadable .sf2/.sf3 soundfonts (default: <db dir>/soundfonts)")
	mscore := flag.String("mscore", envOr("MSCORE", ""), "MuseScore binary for .gp/.mscz -> .mid generation (empty disables it)")
	gp2midi := flag.String("gp2midi", envOr("GP2MIDI", ""), "GuitarProToMidi binary for .gp/.gpx -> .mid generation (empty disables it)")
	dev := flag.Bool("dev", false, "enable permissive CORS for the Vite dev server")

	// Header-based auth (populated by an upstream SSO proxy). Each -auth-*-group
	// accepts a comma-separated list. Auth turns on once ro/rw groups are set.
	authUserHeader := flag.String("auth-user-header", envOr("AUTH_USER_HEADER", "Remote-User"), "header carrying the authenticated username")
	authNameHeader := flag.String("auth-name-header", envOr("AUTH_NAME_HEADER", "Remote-Name"), "header carrying the display name")
	authGroupsHeader := flag.String("auth-groups-header", envOr("AUTH_GROUPS_HEADER", "Remote-Groups"), "header carrying the user's groups")
	authROGroup := flag.String("auth-ro-group", os.Getenv("AUTH_RO_GROUP"), "comma-separated read-only groups")
	authRWGroup := flag.String("auth-rw-group", os.Getenv("AUTH_RW_GROUP"), "comma-separated read-write groups")
	authAdminGroup := flag.String("auth-admin-group", os.Getenv("AUTH_ADMIN_GROUP"), "comma-separated admin groups (reindex/clearcache); optional")
	authLogoutURL := flag.String("auth-logout-url", envOr("AUTH_LOGOUT_URL", "https://auth.cosmao.info/logout"), "SSO logout URL the UI redirects to")
	flag.Parse()

	auth := api.AuthConfig{
		UserHeader:   *authUserHeader,
		NameHeader:   *authNameHeader,
		GroupsHeader: *authGroupsHeader,
		ROGroups:     api.SplitGroups(*authROGroup),
		RWGroups:     api.SplitGroups(*authRWGroup),
		AdminGroups:  api.SplitGroups(*authAdminGroup),
		LogoutURL:    *authLogoutURL,
	}

	backingDir := *backing
	if backingDir == "" {
		backingDir = filepath.Join(filepath.Dir(*dbPath), "backing")
	}
	sfDir := expandHome(*soundfontDir)
	if sfDir == "" {
		sfDir = filepath.Join(filepath.Dir(*dbPath), "soundfonts") // on the data PVC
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

	api.New(st, *root, backingDir, sfDir, expandHome(*mscore), expandHome(*gp2midi), auth).Register(e)

	log.Printf("vibescore listening on %s (db=%s, auth=%v)", *addr, *dbPath, auth.Enabled())
	if err := e.Start(*addr); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
}

// expandHome turns a leading ~ into the user's home directory.
func expandHome(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, p[1:])
		}
	}
	return p
}

// envOr returns the environment variable named key, or def when it is unset.
func envOr(key, def string) string {
	if v, ok := os.LookupEnv(key); ok {
		return v
	}
	return def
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
