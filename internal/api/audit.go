package api

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/labstack/echo/v5"

	"vibescore/internal/store"
)

// auditMiddleware records every /api request (who, from where, what, result,
// error message, uploaded file names) into the audit_log table. It wraps the
// auth middleware so rejected requests are recorded too; the identity that
// middleware resolves is read back from the shared context afterwards.
func (s *Server) auditMiddleware() echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c *echo.Context) error {
			err := next(c)
			_, status := echo.ResolveResponseStatus(c.Response(), err)
			id := identityFromCtx(c)
			user := id.User
			if user == "" {
				user = "local" // auth disabled / single-user mode
			}
			msg := ""
			var he *echo.HTTPError
			if errors.As(err, &he) {
				msg = he.Message
			} else if err != nil {
				msg = err.Error()
			}
			var files []string
			if mf := c.Request().MultipartForm; mf != nil {
				for _, fhs := range mf.File {
					for _, fh := range fhs {
						files = append(files, fmt.Sprintf("%s (%d B)", fh.Filename, fh.Size))
					}
				}
			}
			_ = s.st.AddAudit(store.AuditEntry{
				TS:     time.Now().Unix(),
				User:   user,
				IP:     c.RealIP(),
				Method: c.Request().Method,
				Path:   c.Request().URL.RequestURI(), // real path (with ids) and query, not the route pattern
				Status: status,
				Detail: strings.Join(files, ", "),
				Error:  msg,
			})
			return err
		}
	}
}

// getAuditLog serves the audit trail (admin only — enforced here because the
// auth middleware waves all GETs through). An optional `user` query param filters
// to one user; the distinct user list is returned alongside so the UI can offer
// a filter dropdown.
func (s *Server) getAuditLog(c *echo.Context) error {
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
func (s *Server) downloadAuditLog(c *echo.Context) error {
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
