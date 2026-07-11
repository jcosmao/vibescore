package api

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/labstack/echo/v4"

	"vibescore/internal/store"
)

// auditMiddleware records every MUTATING /api request (who, from where, what,
// result) into the audit_log table. Reads are not logged — they'd be pure
// noise. Runs after authMiddleware so the resolved identity is available.
func (s *Server) auditMiddleware() echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c echo.Context) error {
			err := next(c)
			switch c.Request().Method {
			case http.MethodGet, http.MethodHead, http.MethodOptions:
				return err
			}
			status := c.Response().Status
			if err != nil {
				var he *echo.HTTPError
				if errors.As(err, &he) {
					status = he.Code
				} else {
					status = http.StatusInternalServerError
				}
			}
			id := identityFromCtx(c)
			user := id.User
			if user == "" {
				user = "local" // auth disabled / single-user mode
			}
			_ = s.st.AddAudit(store.AuditEntry{
				TS:     time.Now().Unix(),
				User:   user,
				IP:     c.RealIP(),
				Method: c.Request().Method,
				Path:   c.Request().URL.Path, // real path (with ids), not the route pattern
				Status: status,
			})
			return err
		}
	}
}

// getAuditLog serves the audit trail (admin only — enforced here because the
// auth middleware waves all GETs through). An optional `user` query param filters
// to one user; the distinct user list is returned alongside so the UI can offer
// a filter dropdown.
func (s *Server) getAuditLog(c echo.Context) error {
	if !s.auth.canAdmin(identityFromCtx(c).Role) {
		return echo.NewHTTPError(http.StatusForbidden, "admin access required")
	}
	limit, _ := strconv.Atoi(c.QueryParam("limit"))
	offset, _ := strconv.Atoi(c.QueryParam("offset"))
	user := c.QueryParam("user")
	entries, total, err := s.st.AuditLog(user, limit, offset)
	if err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}
	users, err := s.st.AuditUsers()
	if err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}
	return c.JSON(http.StatusOK, map[string]any{"entries": entries, "total": total, "users": users})
}

// downloadAuditLog streams the full audit trail (optionally one user's) as a JSON
// file attachment. Admin only.
func (s *Server) downloadAuditLog(c echo.Context) error {
	if !s.auth.canAdmin(identityFromCtx(c).Role) {
		return echo.NewHTTPError(http.StatusForbidden, "admin access required")
	}
	user := c.QueryParam("user")
	entries, err := s.st.AuditExport(user)
	if err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}
	name := "audit-log"
	if user != "" {
		name += "-" + user
	}
	name += "-" + time.Now().Format("20060102") + ".json"
	c.Response().Header().Set(echo.HeaderContentDisposition, `attachment; filename="`+name+`"`)
	return c.JSON(http.StatusOK, entries)
}
