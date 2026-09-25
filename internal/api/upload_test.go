package api

import (
	"bytes"
	"encoding/binary"
	"errors"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/labstack/echo/v4"

	"vibescore/internal/store"
)

// newTestServer builds a Server over a throwaway SQLite index holding one song,
// with backingDir pointed at a temp dir. Auth stays disabled (single-user mode),
// so handlers run with full rights and only the handler's own checks apply.
func newTestServer(t *testing.T) (*Server, int64) {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	if err := st.Upsert(store.Song{RelPath: "a.gpx", Filename: "a.gpx", Title: "A"}); err != nil {
		t.Fatalf("Upsert: %v", err)
	}
	songs, _, err := st.Search(store.SearchParams{})
	if err != nil || len(songs) != 1 {
		t.Fatalf("Search: %v (%d songs)", err, len(songs))
	}
	backingDir := filepath.Join(dir, "backing")
	if err := os.MkdirAll(backingDir, 0o750); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	return &Server{st: st, backingDir: backingDir}, songs[0].ID
}

// uploadBacking drives addBackingTrack with a one-field multipart body named
// filename, returning the HTTP status the handler produced.
func uploadBacking(t *testing.T, s *Server, songID int64, filename string) int {
	t.Helper()
	return uploadBackingBody(t, s, songID, filename, []byte("not really audio"))
}

func uploadBackingBody(t *testing.T, s *Server, songID int64, filename string, body []byte) int {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	w, err := mw.CreateFormFile("file", filename)
	if err != nil {
		t.Fatalf("CreateFormFile: %v", err)
	}
	if _, err := w.Write(body); err != nil {
		t.Fatalf("write: %v", err)
	}
	mw.Close()

	req := httptest.NewRequest(http.MethodPost, "/", &buf)
	req.Header.Set(echo.HeaderContentType, mw.FormDataContentType())
	rec := httptest.NewRecorder()
	c := echo.New().NewContext(req, rec)
	c.SetParamNames("id")
	c.SetParamValues(strconv.FormatInt(songID, 10))

	if err := s.addBackingTrack(c); err != nil {
		var he *echo.HTTPError
		if errors.As(err, &he) {
			return he.Code
		}
		t.Fatalf("unexpected error type: %v", err)
	}
	return rec.Code
}

// TestAddBackingTrackRejectsNonAudioExtension pins the security boundary: the
// stored file keeps the uploaded extension and is later served by c.File, which
// derives Content-Type from it. A ".html"/".js" upload would become same-origin
// active content, so anything outside audioExts must be refused.
func TestAddBackingTrackRejectsNonAudioExtension(t *testing.T) {
	s, id := newTestServer(t)

	for _, name := range []string{"evil.html", "evil.js", "evil.svg", "evil.htm", "evil.xml"} {
		t.Run(name, func(t *testing.T) {
			if got := uploadBacking(t, s, id, name); got != http.StatusBadRequest {
				t.Errorf("upload %q: status = %d, want %d", name, got, http.StatusBadRequest)
			}
			if files, _ := filepath.Glob(filepath.Join(s.backingDir, "*")); len(files) != 0 {
				t.Errorf("upload %q wrote %v; nothing should have been stored", name, files)
			}
		})
	}
}

// TestAddBackingTrackAcceptsAudio checks the whitelist did not break the real
// use case.
func TestAddBackingTrackAcceptsAudio(t *testing.T) {
	for _, name := range []string{"bass.mp3", "drums.OGG", "voice.flac", "gtr.m4a", "band.ogx"} {
		t.Run(name, func(t *testing.T) {
			s, id := newTestServer(t)
			if got := uploadBacking(t, s, id, name); got != http.StatusOK {
				t.Errorf("upload %q: status = %d, want %d", name, got, http.StatusOK)
			}
		})
	}
}

// A .mogg can't be played without unwrapping, so without ffmpeg it is refused
// rather than stored as an undecodable file.
func TestAddBackingTrackMoggNeedsFfmpeg(t *testing.T) {
	s, id := newTestServer(t)
	if got := uploadBacking(t, s, id, "song.mogg"); got != http.StatusServiceUnavailable {
		t.Errorf("status = %d, want %d", got, http.StatusServiceUnavailable)
	}
}

// An encrypted .mogg (header version != 0x0A) is refused and leaves nothing behind.
func TestAddBackingTrackRejectsEncryptedMogg(t *testing.T) {
	s, id := newTestServer(t)
	s.ffmpeg, s.ffprobe = "ffmpeg", "ffprobe" // never reached: rejected at the header
	body := make([]byte, 16)
	binary.LittleEndian.PutUint32(body[0:], 0x0B)
	binary.LittleEndian.PutUint32(body[4:], 16)
	if got := uploadBackingBody(t, s, id, "song.mogg", body); got != http.StatusBadRequest {
		t.Errorf("status = %d, want %d", got, http.StatusBadRequest)
	}
	if files, _ := filepath.Glob(filepath.Join(s.backingDir, "*")); len(files) != 0 {
		t.Errorf("stored %v; nothing should remain", files)
	}
}
