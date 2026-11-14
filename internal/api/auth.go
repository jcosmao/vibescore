package api

import (
	"net/http"
	"strings"

	"github.com/labstack/echo/v5"
)

// Role is a coarse access level derived from the SSO proxy's group header.
type Role string

const (
	RoleRO    Role = "ro"
	RoleRW    Role = "rw"
	RoleAdmin Role = "admin"
)

// AuthConfig configures header-based authentication. Identity comes entirely
// from headers injected by an upstream SSO proxy: this service does no crypto
// and trusts the proxy to strip any client-supplied Remote-* headers. Auth is
// "enabled" once at least one of ROGroups/RWGroups is configured; until then
// every caller is treated as admin (single-user / local-dev mode).
type AuthConfig struct {
	UserHeader   string   // header carrying the username (e.g. Remote-User)
	NameHeader   string   // header carrying the display name (e.g. Remote-Name)
	GroupsHeader string   // header carrying the groups (e.g. Remote-Groups)
	ROGroups     []string // groups granted read-only (lowercased)
	RWGroups     []string // groups granted read-write (lowercased)
	AdminGroups  []string // groups granted admin ops (lowercased); optional
	LogoutURL    string   // SSO logout endpoint the SPA redirects to; "" hides it
}

// identityKey is the echo context key under which the resolved identity is
// stored by the auth middleware.
const identityKey = "vibescore.identity"

// identity is the resolved caller for one request.
type identity struct {
	User string
	Name string
	Role Role
}

// owner returns the identity's ownership key for per-user data (backing-track
// uploads, MIDI mixes). Falls back to "local" for the disabled-auth / anonymous
// case so single-user instances still get a stable owner.
func (id identity) owner() string {
	if id.User == "" {
		return "local"
	}
	return id.User
}

// Enabled reports whether role enforcement is active.
func (a AuthConfig) Enabled() bool {
	return len(a.ROGroups) > 0 || len(a.RWGroups) > 0
}

// SplitGroups parses a comma/space separated group list into lowercased tokens.
func SplitGroups(s string) []string {
	parts := strings.FieldsFunc(s, func(r rune) bool {
		return r == ',' || r == ' ' || r == '\t'
	})
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.ToLower(strings.TrimSpace(p)); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// canWrite reports whether the role may perform song mutations.
func (r Role) canWrite() bool { return r == RoleRW || r == RoleAdmin }

// canAdmin reports whether the role may perform admin ops (reindex/clearcache).
// When no admin group is configured, any writer is treated as admin so the
// maintainer is never locked out of their own instance.
func (a AuthConfig) canAdmin(role Role) bool {
	if len(a.AdminGroups) == 0 {
		return role.canWrite()
	}
	return role == RoleAdmin
}

// resolve derives the caller's identity from the request headers.
func (a AuthConfig) resolve(r *http.Request) identity {
	user := strings.TrimSpace(r.Header.Get(a.UserHeader))
	name := strings.TrimSpace(r.Header.Get(a.NameHeader))
	if name == "" {
		name = user
	}
	// No user header: the request did not pass through the proxy. Treat as an
	// anonymous reader rather than denying outright.
	if user == "" {
		return identity{Role: RoleRO}
	}
	groups := SplitGroups(r.Header.Get(a.GroupsHeader))
	role := RoleRO // fail-safe: authenticated but matching no group -> read-only
	switch {
	case intersects(groups, a.AdminGroups):
		role = RoleAdmin
	case intersects(groups, a.RWGroups):
		role = RoleRW
	case intersects(groups, a.ROGroups):
		role = RoleRO
	}
	return identity{User: user, Name: name, Role: role}
}

// intersects reports whether any element of have appears in want.
func intersects(have, want []string) bool {
	for _, w := range want {
		for _, h := range have {
			if h == w {
				return true
			}
		}
	}
	return false
}

// identityFromCtx returns the identity stored by the middleware, defaulting to
// admin (the disabled-auth case, where the middleware grants full access).
func identityFromCtx(c *echo.Context) identity {
	if v, ok := c.Get(identityKey).(identity); ok {
		return v
	}
	return identity{Role: RoleAdmin}
}

// authMiddleware resolves the caller, stashes the identity, and enforces the
// role on mutating requests. Reads (GET/HEAD/OPTIONS) are always allowed.
// adminPaths holds route patterns (c.Path()) that require admin rights.
// roPaths holds mutating route patterns that even read-only callers may invoke
// (server-side derived artifacts, not user content — e.g. on-demand MIDI
// generation so a reader can play a song).
func (a AuthConfig) authMiddleware(adminPaths, roPaths map[string]bool) echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c *echo.Context) error {
			id := identity{Role: RoleAdmin} // disabled auth -> full access
			if a.Enabled() {
				id = a.resolve(c.Request())
			}
			c.Set(identityKey, id)

			switch c.Request().Method {
			case http.MethodGet, http.MethodHead, http.MethodOptions:
				return next(c)
			}
			if roPaths[c.Path()] {
				return next(c) // derived artifact, allowed for any reader
			}
			if !id.Role.canWrite() {
				return echo.NewHTTPError(http.StatusForbidden, "read-only access")
			}
			if adminPaths[c.Path()] && !a.canAdmin(id.Role) {
				return echo.NewHTTPError(http.StatusForbidden, "admin access required")
			}
			return next(c)
		}
	}
}

// getMe reports the caller's identity and role to the SPA. Always readable.
func (s *Server) getMe(c *echo.Context) error {
	id := identityFromCtx(c)
	// The SPA calls this at boot: record the user so others can share with them.
	if id.User != "" {
		_ = s.st.TouchUser(id.User, id.Name)
	}
	return c.JSON(http.StatusOK, map[string]any{
		"enabled":    s.auth.Enabled(),
		"user":       id.User,
		"name":       id.Name,
		"role":       id.Role,
		"admin":      s.auth.canAdmin(id.Role),
		"logout_url": s.auth.LogoutURL,
	})
}
