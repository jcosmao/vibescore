package api

import (
	"net/http"
	"strconv"

	"github.com/labstack/echo/v5"
)

// getNews serves the library's "what's new" feed: scores, backing tracks,
// videos and linked files users added, newest first.
func (s *Server) getNews(c *echo.Context) error {
	id := identityFromCtx(c)
	limit, _ := strconv.Atoi(c.QueryParam("limit"))
	items, err := s.st.News(id.owner(), !s.auth.Enabled() || s.auth.canAdmin(id.Role), limit)
	if err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}
	return c.JSON(http.StatusOK, items)
}
