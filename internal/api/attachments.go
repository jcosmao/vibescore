package api

import (
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/labstack/echo/v5"

	"vibescore/internal/store"
)

// Files linked to a song (PDF sheet music, photos of a chart), handled like
// video memos: visible to everyone and on the public share, ANY authenticated
// user (read-only included) may add one, and only the uploader or an admin may
// rename or delete it (the routes sit in roPaths, so ownsAttachment carries
// the whole check).

// attachmentExts are the accepted upload extensions. Only formats a browser
// shows on its own, and never HTML or SVG: the files are served from the app's
// origin, so a scriptable document would be stored XSS. The served
// Content-Type comes from this extension, not from the uploaded bytes.
var attachmentExts = map[string]bool{
	".pdf": true, ".jpg": true, ".jpeg": true, ".png": true, ".webp": true, ".gif": true,
}

func (s *Server) ownsAttachment(c *echo.Context, a store.Attachment) bool {
	id := identityFromCtx(c)
	if !s.auth.Enabled() || s.auth.canAdmin(id.Role) {
		return true
	}
	return a.AddedBy == id.owner()
}

// serveAttachment serves the file inline under its display name. A PDF drops
// the app's Content-Security-Policy: the browser's own viewer renders it, and
// object-src 'none' can leave that viewer blank. A PDF is not an app document,
// and the other types are plain images.
func (s *Server) serveAttachment(c *echo.Context, a store.Attachment) error {
	ext := filepath.Ext(a.Filename)
	if ext == ".pdf" {
		c.Response().Header().Del("Content-Security-Policy")
	}
	c.Response().Header().Set(echo.HeaderContentDisposition,
		mime.FormatMediaType("inline", map[string]string{"filename": a.Name + ext}))
	return serveFile(c, filepath.Join(s.backingDir, a.Filename))
}

func attParam(c *echo.Context) (int64, error) {
	v, err := strconv.ParseInt(c.Param("aid"), 10, 64)
	if err != nil {
		return 0, echo.NewHTTPError(http.StatusBadRequest, "bad attachment id")
	}
	return v, nil
}

// uploadAttachment stores one uploaded file for a song (form field "file",
// optional "name"); added_by records the uploader.
func (s *Server) uploadAttachment(c *echo.Context) error {
	id, err := idParam(c)
	if err != nil {
		return err
	}
	if s.backingDir == "" {
		return echo.NewHTTPError(http.StatusServiceUnavailable, "media storage not configured")
	}
	if _, err := s.st.Get(id); err != nil {
		return echo.NewHTTPError(http.StatusNotFound, "song not found")
	}
	fh, err := c.FormFile("file")
	if err != nil {
		return echo.NewHTTPError(http.StatusBadRequest, "missing file")
	}
	ext := strings.ToLower(filepath.Ext(fh.Filename))
	if !attachmentExts[ext] {
		return echo.NewHTTPError(http.StatusBadRequest, "unsupported file type (PDF or image only)")
	}
	name := c.FormValue("name")
	if name == "" {
		name = strings.TrimSuffix(fh.Filename, filepath.Ext(fh.Filename))
	}
	src, err := fh.Open()
	if err != nil {
		return echo.NewHTTPError(http.StatusBadRequest, err.Error())
	}
	defer src.Close()
	aid, err := s.st.AddAttachment(id, name, identityFromCtx(c).owner())
	if err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}
	// "att-<songID>-<attachmentID><ext>" keeps files distinct from audio and video.
	fname := "att-" + strconv.FormatInt(id, 10) + "-" + strconv.FormatInt(aid, 10) + ext
	dst, err := os.Create(filepath.Join(s.backingDir, fname)) // #nosec G304 -- fname is built from numeric ids and an allowlisted extension, under backingDir
	if err != nil {
		_ = s.st.DeleteAttachment(aid)
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}
	if _, err := io.Copy(dst, src); err != nil {
		dst.Close()
		_ = os.Remove(filepath.Join(s.backingDir, fname))
		_ = s.st.DeleteAttachment(aid)
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}
	dst.Close()
	if err := s.st.SetAttachmentFilename(aid, fname); err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}
	_ = s.st.AddNews(time.Now().Unix(), identityFromCtx(c).owner(), store.NewsAttachment, id, aid, name)
	a, _ := s.st.GetAttachment(aid)
	return c.JSON(http.StatusOK, a)
}

// getAttachmentFile serves one file, only under the song it belongs to.
func (s *Server) getAttachmentFile(c *echo.Context) error {
	id, err := idParam(c)
	if err != nil {
		return err
	}
	aid, err := attParam(c)
	if err != nil {
		return err
	}
	a, err := s.st.GetAttachment(aid)
	if err != nil || a.Filename == "" || a.SongID != id {
		return echo.NewHTTPError(http.StatusNotFound, "no file")
	}
	return s.serveAttachment(c, a)
}

// renameAttachment updates a file's display name. Body: {"name": "..."}.
func (s *Server) renameAttachment(c *echo.Context) error {
	aid, err := attParam(c)
	if err != nil {
		return err
	}
	a, err := s.st.GetAttachment(aid)
	if err != nil {
		return echo.NewHTTPError(http.StatusNotFound, "file not found")
	}
	if !s.ownsAttachment(c, a) {
		return echo.NewHTTPError(http.StatusForbidden, "not your file")
	}
	var body struct {
		Name string `json:"name"`
	}
	if err := c.Bind(&body); err != nil {
		return echo.NewHTTPError(http.StatusBadRequest, "invalid body")
	}
	if err := s.st.UpdateAttachmentName(aid, body.Name); err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}
	return c.NoContent(http.StatusNoContent)
}

// deleteAttachment removes a file and its row.
func (s *Server) deleteAttachment(c *echo.Context) error {
	aid, err := attParam(c)
	if err != nil {
		return err
	}
	a, err := s.st.GetAttachment(aid)
	if err != nil {
		return echo.NewHTTPError(http.StatusNotFound, "file not found")
	}
	if !s.ownsAttachment(c, a) {
		return echo.NewHTTPError(http.StatusForbidden, "not your file")
	}
	if a.Filename != "" {
		_ = os.Remove(filepath.Join(s.backingDir, a.Filename))
	}
	if err := s.st.DeleteAttachment(aid); err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}
	return c.NoContent(http.StatusNoContent)
}

// publicAttachmentFile serves a file for a shared link, only if it belongs to
// the shared song.
func (s *Server) publicAttachmentFile(c *echo.Context) error {
	row, err := s.publicRow(c)
	if err != nil {
		return err
	}
	aid, err := attParam(c)
	if err != nil {
		return err
	}
	a, err := s.st.GetAttachment(aid)
	if err != nil || a.Filename == "" || a.SongID != row.ID {
		return echo.NewHTTPError(http.StatusNotFound, "no file")
	}
	return s.serveAttachment(c, a)
}
