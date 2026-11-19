package api

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/labstack/echo/v5"

	"vibescore/internal/store"
)

// Tag sharing: users, app-managed groups, and the share list of a tag. See
// store/sharing.go for the model. Every write here goes through the default
// auth rule (writers only).

// getUsers lists the users that have signed in, for the share pickers.
func (s *Server) getUsers(c *echo.Context) error {
	users, err := s.st.Users()
	if err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}
	return c.JSON(http.StatusOK, map[string]any{"users": users})
}

// knownUsers returns the subset of names that are known users, minus self.
func (s *Server) knownUsers(names []string, self string) ([]string, error) {
	users, err := s.st.Users()
	if err != nil {
		return nil, err
	}
	known := map[string]bool{}
	for _, u := range users {
		known[u.User] = true
	}
	out := []string{}
	seen := map[string]bool{}
	for _, n := range names {
		if n = strings.TrimSpace(n); n == "" || n == self || !known[n] || seen[n] {
			continue
		}
		seen[n] = true
		out = append(out, n)
	}
	return out, nil
}

// getGroups lists the groups the caller owns or belongs to.
func (s *Server) getGroups(c *echo.Context) error {
	groups, err := s.st.Groups(identityFromCtx(c).owner())
	if err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}
	return c.JSON(http.StatusOK, map[string]any{"groups": groups})
}

// saveGroup creates (POST /groups) or updates (PUT /groups/:gid) one of the
// caller's groups. Body: {"name": string, "members": [username]}.
func (s *Server) saveGroup(c *echo.Context) error {
	var id int64
	if v := c.Param("gid"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n <= 0 {
			return echo.NewHTTPError(http.StatusBadRequest, "invalid group id")
		}
		id = n
	}
	var body struct {
		Name    string   `json:"name"`
		Members []string `json:"members"`
	}
	if err := c.Bind(&body); err != nil {
		return echo.NewHTTPError(http.StatusBadRequest, "invalid body")
	}
	name := strings.TrimSpace(body.Name)
	if name == "" || len(name) > 40 {
		return echo.NewHTTPError(http.StatusBadRequest, "group name must be 1 to 40 characters")
	}
	owner := identityFromCtx(c).owner()
	members, err := s.knownUsers(body.Members, owner)
	if err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}
	gid, err := s.st.SaveGroup(id, owner, name, members)
	if errors.Is(err, store.ErrNotOwner) {
		return echo.NewHTTPError(http.StatusForbidden, "only the group's owner can edit it")
	}
	if err != nil {
		// the only expected failure: UNIQUE (owner, name)
		return echo.NewHTTPError(http.StatusConflict, "you already have a group with that name")
	}
	return c.JSON(http.StatusOK, store.Group{ID: gid, Name: name, Owner: owner, Members: members})
}

// deleteGroup removes one of the caller's groups and the shares targeting it.
func (s *Server) deleteGroup(c *echo.Context) error {
	id, err := strconv.ParseInt(c.Param("gid"), 10, 64)
	if err != nil {
		return echo.NewHTTPError(http.StatusBadRequest, "invalid group id")
	}
	err = s.st.DeleteGroup(id, identityFromCtx(c).owner())
	if errors.Is(err, store.ErrNotOwner) {
		return echo.NewHTTPError(http.StatusForbidden, "only the group's owner can delete it")
	}
	if err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}
	return c.NoContent(http.StatusNoContent)
}

// normTag trims one tag and applies the same length rule as normTags.
func normTag(t string) (string, bool) {
	t = strings.TrimSpace(t)
	return t, t != "" && len(t) <= 24
}

// getTagShares returns who the caller's tag (?tag=) is shared with.
func (s *Server) getTagShares(c *echo.Context) error {
	tag, ok := normTag(c.QueryParam("tag"))
	if !ok {
		return echo.NewHTTPError(http.StatusBadRequest, "invalid tag")
	}
	shares, err := s.st.TagShares(identityFromCtx(c).owner(), tag)
	if err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}
	return c.JSON(http.StatusOK, map[string]any{"tag": tag, "shares": shares})
}

// putTagShares replaces the share list of one of the caller's tags. Body:
// {"tag": string, "shares": [{"kind": "user"|"group", "target": string}]}.
// A user target must be a known user; a group target a group the caller owns
// or belongs to.
func (s *Server) putTagShares(c *echo.Context) error {
	var body struct {
		Tag    string           `json:"tag"`
		Shares []store.TagShare `json:"shares"`
	}
	if err := c.Bind(&body); err != nil {
		return echo.NewHTTPError(http.StatusBadRequest, "invalid body")
	}
	tag, ok := normTag(body.Tag)
	if !ok {
		return echo.NewHTTPError(http.StatusBadRequest, "invalid tag")
	}
	owner := identityFromCtx(c).owner()
	var users []string
	shares := []store.TagShare{}
	for _, sh := range body.Shares {
		switch sh.Kind {
		case "user":
			users = append(users, sh.Target)
		case "group":
			gid, err := strconv.ParseInt(sh.Target, 10, 64)
			if err != nil {
				return echo.NewHTTPError(http.StatusBadRequest, "invalid group id")
			}
			in, err := s.st.InGroup(gid, owner)
			if err != nil {
				return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
			}
			if !in {
				return echo.NewHTTPError(http.StatusForbidden, "not a member of that group")
			}
			shares = append(shares, store.TagShare{Kind: "group", Target: strconv.FormatInt(gid, 10)})
		default:
			return echo.NewHTTPError(http.StatusBadRequest, "share kind must be user or group")
		}
	}
	users, err := s.knownUsers(users, owner)
	if err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}
	for _, u := range users {
		shares = append(shares, store.TagShare{Kind: "user", Target: u})
	}
	if err := s.st.SetTagShares(owner, tag, shares); err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}
	return c.JSON(http.StatusOK, map[string]any{"tag": tag, "shares": shares})
}

// putSongSharedTag puts a song under (or removes it from) a tag another user
// shared with the caller. Body: {"owner": string, "tag": string, "on": bool}.
// Returns the song's shared tags as the caller sees them.
func (s *Server) putSongSharedTag(c *echo.Context) error {
	id, err := idParam(c)
	if err != nil {
		return err
	}
	var body struct {
		Owner string `json:"owner"`
		Tag   string `json:"tag"`
		On    bool   `json:"on"`
	}
	if err := c.Bind(&body); err != nil {
		return echo.NewHTTPError(http.StatusBadRequest, "invalid body")
	}
	user := identityFromCtx(c).owner()
	ok, err := s.st.SharedTagAccess(user, body.Owner, body.Tag)
	if err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}
	if !ok {
		return echo.NewHTTPError(http.StatusForbidden, "that tag is not shared with you")
	}
	if _, err := s.st.Get(id); err != nil {
		return echo.NewHTTPError(http.StatusNotFound, "song not found")
	}
	if err := s.st.SetSharedTag(id, body.Owner, body.Tag, user, body.On); err != nil {
		if errors.Is(err, store.ErrNotTagger) {
			return echo.NewHTTPError(http.StatusForbidden, err.Error())
		}
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}
	tags, err := s.st.SongSharedTags(id, user)
	if err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}
	if tags == nil {
		tags = []store.SharedTag{}
	}
	return c.JSON(http.StatusOK, map[string]any{"id": id, "shared_tags": tags})
}

// parseSharedTags decodes ?stag=<owner>:<tag> filter values.
func parseSharedTags(vals []string) []store.SharedTag {
	var out []store.SharedTag
	for _, v := range vals {
		owner, tag, ok := strings.Cut(v, ":")
		if !ok || owner == "" || tag == "" || len(out) >= 16 {
			continue
		}
		out = append(out, store.SharedTag{Owner: owner, Tag: tag})
	}
	return out
}
