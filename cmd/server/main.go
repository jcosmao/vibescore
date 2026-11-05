// Command server runs the VibeScore HTTP API (Echo) and serves the embedded Vue
// SPA.
//
//	server --db vibescore.db --root ~/nas.lan/guitare/GuitarPro --addr :8080
package main

import (
	"context"
	"errors"
	"flag"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"

	"github.com/labstack/echo/v5"
	"github.com/labstack/echo/v5/middleware"

	"vibescore/internal/api"
	"vibescore/internal/store"
	"vibescore/web"
)

func main() {
	dbPath := flag.String("db", "vibescore.db", "path to the SQLite index database")
	root := flag.String("root", "", "collection root (enables POST /api/reindex)")
	addr := flag.String("addr", ":8080", "listen address")
	backing := flag.String("backing", "", "directory for uploaded backing tracks (default: <db dir>/backing)")
	uploadsDir := flag.String("uploads-dir", envOr("UPLOADS_DIR", ""), "writable dir for UI-uploaded scores when the root is read-only (default: <root>/_uploads)")
	soundfontDir := flag.String("soundfont-dir", envOr("SOUNDFONT_DIR", ""), "directory of uploadable .sf2/.sf3 soundfonts (default: <db dir>/soundfonts)")
	mscore := flag.String("mscore", envOr("MSCORE", ""), "MuseScore binary for .gp/.gpx -> .mid generation (empty disables it)")
	dev := flag.Bool("dev", false, "enable permissive CORS for the Vite dev server")
	maxUpload := flag.String("max-upload", envOr("MAX_UPLOAD", "2G"), "max request body size (caps uploads; raise for large soundfonts)")

	// Header-based auth (populated by an upstream SSO proxy). Each -auth-*-group
	// accepts a comma-separated list. Auth turns on once ro/rw groups are set.
	authUserHeader := flag.String("auth-user-header", envOr("AUTH_USER_HEADER", "Remote-User"), "header carrying the authenticated username")
	authNameHeader := flag.String("auth-name-header", envOr("AUTH_NAME_HEADER", "Remote-Name"), "header carrying the display name")
	authGroupsHeader := flag.String("auth-groups-header", envOr("AUTH_GROUPS_HEADER", "Remote-Groups"), "header carrying the user's groups")
	authROGroup := flag.String("auth-ro-group", os.Getenv("AUTH_RO_GROUP"), "comma-separated read-only groups")
	authRWGroup := flag.String("auth-rw-group", os.Getenv("AUTH_RW_GROUP"), "comma-separated read-write groups")
	authAdminGroup := flag.String("auth-admin-group", os.Getenv("AUTH_ADMIN_GROUP"), "comma-separated admin groups (reindex/clearcache); optional")
	authLogoutURL := flag.String("auth-logout-url", envOr("AUTH_LOGOUT_URL", "https://auth.cosmao.info/logout"), "SSO logout URL the UI redirects to")
	migrateStarredTo := flag.String("migrate-starred-to", os.Getenv("MIGRATE_STARRED_TO"), "one-shot: copy the legacy global starred flags into this user's per-user list, then continue")
	flag.Parse()
	noCoreDumps()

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

	if *migrateStarredTo != "" {
		n, err := st.MigrateStarredTo(*migrateStarredTo)
		if err != nil {
			log.Fatalf("migrate starred: %v", err)
		}
		log.Printf("migrated %d legacy starred songs to user %q", n, *migrateStarredTo)
	}

	bodyLimit, err := parseSize(*maxUpload)
	if err != nil {
		log.Fatalf("max-upload: %v", err)
	}

	e := echo.New()
	// Behind the SSO reverse proxy: take the client IP from X-Forwarded-For, but
	// only hops added by trusted (loopback/private) proxies count, so a client
	// cannot spoof the audit log IP by sending its own header.
	e.IPExtractor = echo.ExtractIPFromXFFHeader()
	e.Use(middleware.Recover())
	e.Use(middleware.RequestLogger())
	// Cap request bodies to stop an unauthenticated disk-fill DoS via uploads.
	e.Use(middleware.BodyLimit(bodyLimit))
	// Security response headers. CSP allows what the app actually needs: blob:
	// for Web Audio worklets, wasm-unsafe-eval for the synth wasm, inline styles
	// for the Vue SPA. Tighten if you remove any of those features.
	e.Use(middleware.SecureWithConfig(middleware.SecureConfig{
		ContentTypeNosniff: "nosniff",
		XFrameOptions:      "SAMEORIGIN",
		ContentSecurityPolicy: "default-src 'self'; " +
			"script-src 'self' 'wasm-unsafe-eval' blob:; " +
			"style-src 'self' 'unsafe-inline'; " +
			"img-src 'self' data: blob:; " +
			"media-src 'self' data: blob:; " +
			"font-src 'self' data:; " +
			"connect-src 'self' data: blob:; " +
			"worker-src 'self' blob:; " +
			"object-src 'none'; base-uri 'self'; frame-ancestors 'self'",
	}))
	if *dev {
		e.Use(middleware.CORS())
	}

	// Loud warning: auth disabled while listening on a non-loopback address means
	// every caller is treated as admin and can reach reindex/upload/delete.
	if !auth.Enabled() && !isLoopbackAddr(*addr) {
		log.Printf("WARNING: auth is DISABLED and listening on %s (not loopback): "+
			"every request is granted ADMIN. Set AUTH_RO_GROUP/AUTH_RW_GROUP or "+
			"bind to 127.0.0.1, and ensure the SSO proxy strips client Remote-* headers.", *addr)
	}

	// Serve the embedded SPA (static assets + index.html fallback) for every
	// non-/api path. Registered before the API so the static middleware runs in
	// the chain, but it skips /api so API routes are reached.
	serveSPA(e, web.Dist())

	api.New(st, *root, expandHome(*uploadsDir), backingDir, sfDir, expandHome(*mscore), auth).Register(e)

	log.Printf("vibescore listening on %s (db=%s, auth=%v)", *addr, *dbPath, auth.Enabled())
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	sc := echo.StartConfig{Address: *addr, HideBanner: true}
	if err := sc.Start(ctx, e); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
}

// parseSize parses a byte size like "2G", "512M" or "1048576" (1024-based
// suffixes K/M/G/T, optional trailing B, case-insensitive).
func parseSize(v string) (int64, error) {
	s := strings.TrimSuffix(strings.ToUpper(strings.TrimSpace(v)), "B")
	mult := int64(1)
	if n := len(s); n > 0 {
		if i := strings.IndexByte("KMGT", s[n-1]); i >= 0 {
			mult = int64(1) << (10 * (i + 1))
			s = s[:n-1]
		}
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n <= 0 {
		return 0, errors.New("invalid size " + strconv.Quote(v))
	}
	return n * mult, nil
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

// isLoopbackAddr reports whether a listen address binds only to loopback (so a
// disabled-auth instance is not actually exposed). Conservative: an empty host
// (":8080") binds all interfaces and counts as non-loopback.
func isLoopbackAddr(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		host = strings.TrimSuffix(addr, ":")
	}
	if host == "" {
		return false // ":8080" -> all interfaces
	}
	if host == "localhost" {
		return true
	}
	if ip := net.ParseIP(host); ip != nil {
		return ip.IsLoopback()
	}
	return false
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
//
// Cache policy: without explicit headers browsers HEURISTICALLY cache
// index.html, so after a deploy clients kept running the previous bundle
// (hash-named assets never match again) — "my fix isn't there" bugs. The
// hashed /assets/* are immutable forever; everything else (index.html, logos)
// must revalidate on every load.
func serveSPA(e *echo.Echo, fsys fs.FS) {
	e.Use(func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c *echo.Context) error {
			p := c.Request().URL.Path
			if !strings.HasPrefix(p, "/api/") {
				if strings.HasPrefix(p, "/assets/") {
					c.Response().Header().Set("Cache-Control", "public, max-age=31536000, immutable")
				} else {
					c.Response().Header().Set("Cache-Control", "no-cache")
				}
			}
			return next(c)
		}
	})
	e.Use(middleware.StaticWithConfig(middleware.StaticConfig{
		Root:       ".",
		Filesystem: fsys,
		HTML5:      true,
		Skipper: func(c *echo.Context) bool {
			return strings.HasPrefix(c.Request().URL.Path, "/api/")
		},
	}))
}

// noCoreDumps stops crash dumps from piling up on the data volume. The node's
// core_pattern is the relative "core" and the working dir is /data, so every
// MuseScore crash (a child of this process) wrote a core.<pid> of up to 250MB
// there. A zero core limit is inherited by those children; dumps already
// written are removed at startup.
func noCoreDumps() {
	if err := syscall.Setrlimit(syscall.RLIMIT_CORE, &syscall.Rlimit{}); err != nil {
		log.Printf("core dumps: could not disable: %v", err)
	}
	coreFile := regexp.MustCompile(`^core\.[0-9]+$`)
	entries, _ := os.ReadDir(".")
	for _, e := range entries {
		if e.Type().IsRegular() && coreFile.MatchString(e.Name()) {
			if err := os.Remove(e.Name()); err == nil {
				log.Printf("core dumps: removed %s", e.Name())
			}
		}
	}
}
