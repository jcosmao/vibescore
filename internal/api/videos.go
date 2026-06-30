package api

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/labstack/echo/v4"
)

// Per-song video memos: short clips of the player playing the song. Stored like
// backing tracks (file on the media dir, metadata in the store). Writer-only to
// add/rename/delete; the file GET is open (same as backing audio). Not part of
// the public share payload — these are private memos.

func vidParam(c echo.Context) (int64, error) {
	v, err := strconv.ParseInt(c.Param("vid"), 10, 64)
	if err != nil {
		return 0, echo.NewHTTPError(http.StatusBadRequest, "bad video id")
	}
	return v, nil
}

// videoExts are the accepted upload extensions (browser-playable containers).
var videoExts = map[string]bool{
	".mp4": true, ".webm": true, ".mov": true, ".m4v": true, ".ogv": true, ".mkv": true,
}

// uploadVideo stores an uploaded clip for a song (writer-only).
func (s *Server) uploadVideo(c echo.Context) error {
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
	if !videoExts[ext] {
		return echo.NewHTTPError(http.StatusBadRequest, "unsupported video format")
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
	vid, err := s.st.AddVideo(id, name, "", identityFromCtx(c).owner())
	if err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}
	// "vid-<songID>-<videoID><ext>" keeps clips distinct from backing audio on disk.
	fname := "vid-" + strconv.FormatInt(id, 10) + "-" + strconv.FormatInt(vid, 10) + ext
	dst, err := os.Create(filepath.Join(s.backingDir, fname)) // #nosec G304 -- fname is built from numeric ids, scoped under backingDir
	if err != nil {
		_ = s.st.DeleteVideo(vid)
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}
	if _, err := io.Copy(dst, src); err != nil {
		dst.Close()
		_ = s.st.DeleteVideo(vid)
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}
	dst.Close()
	if err := s.st.SetVideoFilename(vid, fname); err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}
	v, _ := s.st.GetVideo(vid)
	return c.JSON(http.StatusOK, v)
}

// getVideoFile streams a clip (c.File serves byte ranges, so seeking works).
func (s *Server) getVideoFile(c echo.Context) error {
	vid, err := vidParam(c)
	if err != nil {
		return err
	}
	v, err := s.st.GetVideo(vid)
	if err != nil || v.Filename == "" {
		return echo.NewHTTPError(http.StatusNotFound, "no video")
	}
	return c.File(filepath.Join(s.backingDir, v.Filename))
}

// renameVideo updates a clip's display name (writer-only). Body: {"name": "..."}.
func (s *Server) renameVideo(c echo.Context) error {
	vid, err := vidParam(c)
	if err != nil {
		return err
	}
	if _, err := s.st.GetVideo(vid); err != nil {
		return echo.NewHTTPError(http.StatusNotFound, "video not found")
	}
	var body struct {
		Name string `json:"name"`
	}
	if err := c.Bind(&body); err != nil {
		return echo.NewHTTPError(http.StatusBadRequest, "invalid body")
	}
	if err := s.st.UpdateVideoName(vid, body.Name); err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}
	return c.NoContent(http.StatusNoContent)
}

// deleteVideo removes a clip and its file (writer-only).
func (s *Server) deleteVideo(c echo.Context) error {
	vid, err := vidParam(c)
	if err != nil {
		return err
	}
	v, err := s.st.GetVideo(vid)
	if err != nil {
		return echo.NewHTTPError(http.StatusNotFound, "video not found")
	}
	if v.Filename != "" {
		_ = os.Remove(filepath.Join(s.backingDir, v.Filename))
	}
	if err := s.st.DeleteVideo(vid); err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}
	return c.NoContent(http.StatusNoContent)
}
