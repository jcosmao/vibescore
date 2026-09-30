package api

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"path"
	"strings"

	"github.com/labstack/echo/v4"

	"vibescore/internal/store"
)

// Caps on what one archive may unpack to. The upload itself is bounded by the
// global BodyLimit, but a compressed archive can expand far beyond it (a zip
// bomb would fill the data volume), so the extracted bytes are counted too.
const (
	maxArchiveBytes  = 8 << 30
	maxArchiveTracks = 64
)

var errArchiveTooBig = errors.New("archive expands beyond the size limit")

// archiveKind is "zip" or "tgz" for a backing upload that is an archive of
// tracks, "" for a plain audio file.
func archiveKind(filename string) string {
	n := strings.ToLower(filename)
	switch {
	case strings.HasSuffix(n, ".zip"):
		return "zip"
	case strings.HasSuffix(n, ".tar.gz"), strings.HasSuffix(n, ".tgz"):
		return "tgz"
	}
	return ""
}

// archiveEntryExt is the extension of an archive member worth importing as a
// track, "" to skip it: folders, macOS resource forks (__MACOSX/, ._foo) and
// anything outside the audio whitelist.
func archiveEntryExt(name string) string {
	base := path.Base(name)
	if strings.HasPrefix(base, ".") || strings.Contains(name, "__MACOSX/") {
		return ""
	}
	ext := strings.ToLower(path.Ext(base))
	if audioExts[ext] || ext == ".mogg" {
		return ext
	}
	return ""
}

// capReader fails with errArchiveTooBig once more than left bytes are read,
// shared across every entry of one archive.
type capReader struct {
	r    io.Reader
	left *int64
}

func (c capReader) Read(p []byte) (int, error) {
	if *c.left <= 0 {
		return 0, errArchiveTooBig
	}
	if int64(len(p)) > *c.left {
		p = p[:*c.left]
	}
	n, err := c.r.Read(p)
	*c.left -= int64(n)
	return n, err
}

// addBackingArchive imports every supported audio file of an uploaded .zip or
// .tar.gz as backing track(s) of song id, named after the file. It stops at the
// first failing entry; tracks stored before it are kept.
func (s *Server) addBackingArchive(id int64, owner string, fh *multipart.FileHeader, kind string) ([]store.BackingTrack, error) {
	src, err := fh.Open()
	if err != nil {
		return nil, echo.NewHTTPError(http.StatusBadRequest, err.Error())
	}
	defer src.Close()

	left := int64(maxArchiveBytes)
	created := []store.BackingTrack{}
	add := func(name string, r io.Reader) error {
		ext := archiveEntryExt(name)
		if ext == "" {
			return nil
		}
		if len(created) >= maxArchiveTracks {
			return echo.NewHTTPError(http.StatusRequestEntityTooLarge, "archive holds too many tracks")
		}
		base := path.Base(name)
		ts, err := s.ingestBacking(id, strings.TrimSuffix(base, path.Ext(base)), owner, ext, capReader{r, &left})
		created = append(created, ts...)
		return err
	}

	switch kind {
	case "zip":
		zr, err := zip.NewReader(src, fh.Size)
		if err != nil {
			return nil, echo.NewHTTPError(http.StatusBadRequest, "zip: "+err.Error())
		}
		for _, f := range zr.File {
			if f.FileInfo().IsDir() {
				continue
			}
			r, err := f.Open()
			if err != nil {
				return nil, echo.NewHTTPError(http.StatusBadRequest, "zip: "+err.Error())
			}
			err = add(f.Name, r)
			r.Close()
			if err != nil {
				return nil, err
			}
		}
	case "tgz":
		gz, err := gzip.NewReader(src)
		if err != nil {
			return nil, echo.NewHTTPError(http.StatusBadRequest, "gzip: "+err.Error())
		}
		defer gz.Close()
		tr := tar.NewReader(gz)
		for {
			h, err := tr.Next()
			if err == io.EOF {
				break
			}
			if err != nil {
				return nil, echo.NewHTTPError(http.StatusBadRequest, "tar: "+err.Error())
			}
			if h.Typeflag != tar.TypeReg {
				continue
			}
			if err := add(h.Name, tr); err != nil {
				return nil, err
			}
		}
	}
	if len(created) == 0 {
		return nil, echo.NewHTTPError(http.StatusBadRequest, "archive holds no supported audio file")
	}
	return created, nil
}
