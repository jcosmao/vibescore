// Package api exposes the song index and on-demand full-song JSON over HTTP
// using the Echo framework.
package api

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/labstack/echo/v4"

	"context"

	"vibescore/internal/gpx"
	"vibescore/internal/index"
	"vibescore/internal/lrclib"
	"vibescore/internal/store"
)

// lyricsSyncOverlay is the JSON stored per song when lyrics are synced from an
// external provider; the plain lyrics drive the on-demand line layout.
type lyricsSyncOverlay struct {
	Source string `json:"source"`
	Plain  string `json:"plain"`
}

// Server holds the dependencies shared by the HTTP handlers.
type Server struct {
	st         *store.Store
	root       string // collection root, used by reindex
	backingDir string // where uploaded backing tracks are stored
	auth       AuthConfig

	reindex reindexState
}

type reindexState struct {
	mu      sync.Mutex
	running bool
	stats   index.Stats
	started time.Time
	done    time.Time
}

// New creates an API server over the given store, collection root, the
// directory where backing tracks are uploaded, and the auth configuration.
func New(st *store.Store, root, backingDir string, auth AuthConfig) *Server {
	if backingDir != "" {
		_ = os.MkdirAll(backingDir, 0o755)
	}
	return &Server{st: st, root: root, backingDir: backingDir, auth: auth}
}

// Register mounts the API routes under /api on e.
func (s *Server) Register(e *echo.Echo) {
	g := e.Group("/api")
	g.Use(s.auth.authMiddleware(map[string]bool{
		"/api/reindex":    true,
		"/api/clearcache": true,
	}))
	g.GET("/me", s.getMe)
	g.GET("/songs", s.searchSongs)
	g.GET("/songs/:id", s.getSong)
	g.GET("/songs/:id/download", s.downloadSong)
	g.POST("/songs/:id/star", s.postStar)
	g.POST("/songs/:id/transpose", s.postTranspose)
	g.POST("/songs/:id/note", s.postNote)
	g.GET("/songs/:id/annotations", s.getAnnotations)
	g.PUT("/songs/:id/annotations/:bar", s.putAnnotation)
	g.DELETE("/songs/:id/annotations/:bar", s.deleteAnnotation)
	g.PUT("/songs/:id/chords/:name", s.putChordOverride)
	g.DELETE("/songs/:id/chords/:name", s.deleteChordOverride)
	g.POST("/songs/:id/backing/tracks", s.addBackingTrack)
	g.PATCH("/songs/:id/backing/tracks/:tid", s.updateBackingTrack)
	g.POST("/songs/:id/backing/tracks/reorder", s.reorderBackingTracks)
	g.DELETE("/songs/:id/backing/tracks/:tid", s.deleteBackingTrack)
	g.GET("/songs/:id/backing/tracks/:tid/audio", s.getBackingTrackAudio)
	g.POST("/songs/:id/backing/sync", s.postBackingSync)
	g.POST("/songs/:id/lyrics/sync", s.postLyricsSync)
	g.DELETE("/songs/:id/lyrics/sync", s.deleteLyricsSync)
	g.GET("/openapi.yaml", s.getOpenAPISpec)
	g.GET("/docs", s.getDocs)
	g.GET("/facets", s.getFacets)
	g.POST("/reindex", s.postReindex)
	g.GET("/reindex/status", s.getReindexStatus)
	g.POST("/clearcache", s.postClearCache)
}

// searchSongs handles GET /api/songs with metadata filters and pagination.
func (s *Server) searchSongs(c echo.Context) error {
	p := store.SearchParams{
		Q:        c.QueryParam("q"),
		Artist:   c.QueryParam("artist"),
		Album:    c.QueryParam("album"),
		TempoMin: atoiDefault(c.QueryParam("tempo_min"), 0),
		TempoMax: atoiDefault(c.QueryParam("tempo_max"), 0),
		Sig:      c.QueryParam("sig"),
		Key:      c.QueryParam("key"),
		Starred:  c.QueryParam("starred") == "1" || c.QueryParam("starred") == "true",
		Sort:     c.QueryParam("sort"),
		Limit:    atoiDefault(c.QueryParam("limit"), 50),
		Offset:   atoiDefault(c.QueryParam("offset"), 0),
	}
	if page := atoiDefault(c.QueryParam("page"), 0); page > 1 && p.Offset == 0 {
		p.Offset = (page - 1) * p.Limit
	}
	songs, total, err := s.st.Search(p)
	if err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}
	if songs == nil {
		songs = []store.Song{}
	}
	return c.JSON(http.StatusOK, map[string]any{
		"total":  total,
		"limit":  p.Limit,
		"offset": p.Offset,
		"songs":  songs,
	})
}

// getSong handles GET /api/songs/:id, returning the full converted song JSON.
// Results are cached in the index, keyed by the source file's mtime.
func (s *Server) getSong(c echo.Context) error {
	id, err := idParam(c)
	if err != nil {
		return err
	}
	row, err := s.st.Get(id)
	if err != nil {
		return echo.NewHTTPError(http.StatusNotFound, "song not found")
	}

	// The cache holds the canonical conversion; the title/artist overlay is
	// applied per response so it always reflects the current index.
	song, ok := s.cachedSong(id, row)
	if !ok {
		if s.root == "" {
			return echo.NewHTTPError(http.StatusServiceUnavailable, "server started without --root; cannot locate file")
		}
		song, err = gpx.LoadSong(filepath.Join(s.root, row.RelPath))
		if err != nil {
			return echo.NewHTTPError(http.StatusUnprocessableEntity, "cannot parse song: "+err.Error())
		}
		if blob, err := json.Marshal(song); err == nil {
			_ = s.st.SetCache(id, string(blob), row.Mtime)
		}
	}
	// Reflect the indexed (and possibly split) title/artist so the detail view
	// matches the search results.
	song.Metadata.Title = row.Title
	if row.Artist != "" {
		song.Metadata.Artist = row.Artist
	}
	// Re-flow lyric line breaks from a synced-lyrics overlay, when present. Done
	// per-response (not cached) so clearing the overlay reverts the layout.
	lyricsSynced := false
	if blob, ok, _ := s.st.LyricsSync(id); ok {
		var ov lyricsSyncOverlay
		if json.Unmarshal([]byte(blob), &ov) == nil && ov.Plain != "" {
			if matched, total := gpx.AlignSectionLyrics(song.Sections, ov.Plain); total > 0 && matched*2 >= total {
				lyricsSynced = true
			}
		}
	}
	// Apply custom chord fingerings (per-response, not cached, so removing an
	// override reverts cleanly). Track which names were overridden for the UI.
	var overridden []string
	if overrides, err := s.st.ChordOverrides(id); err == nil && len(overrides) > 0 {
		if song.Chords == nil {
			song.Chords = map[string]gpx.Chord{}
		}
		for name, raw := range overrides {
			var ch gpx.Chord
			if json.Unmarshal(raw, &ch) == nil {
				song.Chords[name] = ch
				overridden = append(overridden, name)
			}
		}
	}
	// Include star, transpose, override list (live in the index, not the song).
	var backingSync json.RawMessage
	if row.BackingSync != "" {
		backingSync = json.RawMessage(row.BackingSync)
	}
	tracks, _ := s.st.BackingTracks(id)
	return c.JSON(http.StatusOK, struct {
		gpx.Song
		Starred        bool                 `json:"starred"`
		Transpose      int                  `json:"transpose"`
		Note           string               `json:"note"`
		Backing        string               `json:"backing"`
		BackingTracks  []store.BackingTrack `json:"backing_tracks"`
		BackingSync    json.RawMessage      `json:"backing_sync,omitempty"`
		ChordOverrides []string             `json:"chord_overrides"`
		LyricsSynced   bool                 `json:"lyrics_synced"`
		Format         string               `json:"format"`
		Filename       string               `json:"filename"`
	}{song, row.Starred, row.Transpose, row.Note, row.Backing, tracks, backingSync, overridden, lyricsSynced, row.Format, row.Filename})
}

// downloadSong serves the original source file (the .gpx/.mscz/... on disk) as a
// download, named after the indexed filename.
func (s *Server) downloadSong(c echo.Context) error {
	id, err := idParam(c)
	if err != nil {
		return err
	}
	if s.root == "" {
		return echo.NewHTTPError(http.StatusServiceUnavailable, "server started without --root; cannot locate file")
	}
	row, err := s.st.Get(id)
	if err != nil {
		return echo.NewHTTPError(http.StatusNotFound, "song not found")
	}
	name := row.Filename
	if name == "" {
		name = filepath.Base(row.RelPath)
	}
	return c.Attachment(filepath.Join(s.root, row.RelPath), name)
}

// addBackingTrack stores an uploaded audio file as a new backing track (stem)
// for the song. The optional "name" form field labels it (e.g. bass, drums).
func (s *Server) addBackingTrack(c echo.Context) error {
	id, err := idParam(c)
	if err != nil {
		return err
	}
	if s.backingDir == "" {
		return echo.NewHTTPError(http.StatusServiceUnavailable, "backing storage not configured")
	}
	fh, err := c.FormFile("file")
	if err != nil {
		return echo.NewHTTPError(http.StatusBadRequest, "missing file")
	}
	name := c.FormValue("name")
	if name == "" {
		name = strings.TrimSuffix(fh.Filename, filepath.Ext(fh.Filename))
	}
	ext := strings.ToLower(filepath.Ext(fh.Filename))
	if ext == "" {
		ext = ".mp3"
	}
	src, err := fh.Open()
	if err != nil {
		return echo.NewHTTPError(http.StatusBadRequest, err.Error())
	}
	defer src.Close()
	tid, err := s.st.AddBackingTrack(id, name, "")
	if err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}
	// File name embeds song+track id so multiple stems never collide on disk.
	fname := strconv.FormatInt(id, 10) + "-" + strconv.FormatInt(tid, 10) + ext
	dst, err := os.Create(filepath.Join(s.backingDir, fname))
	if err != nil {
		_ = s.st.DeleteBackingTrack(tid)
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}
	if _, err := io.Copy(dst, src); err != nil {
		dst.Close()
		_ = s.st.DeleteBackingTrack(tid)
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}
	dst.Close()
	if err := s.st.SetBackingTrackFilename(tid, fname); err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}
	t, _ := s.st.GetBackingTrack(tid)
	return c.JSON(http.StatusOK, t)
}

// updateBackingTrack updates a track's name, volume and mute state.
func (s *Server) updateBackingTrack(c echo.Context) error {
	tid, err := tidParam(c)
	if err != nil {
		return err
	}
	cur, err := s.st.GetBackingTrack(tid)
	if err != nil {
		return echo.NewHTTPError(http.StatusNotFound, "track not found")
	}
	var body struct {
		Name   *string  `json:"name"`
		Volume *float64 `json:"volume"`
		Muted  *bool    `json:"muted"`
	}
	if err := c.Bind(&body); err != nil {
		return echo.NewHTTPError(http.StatusBadRequest, "invalid body")
	}
	name, vol, muted := cur.Name, cur.Volume, cur.Muted
	if body.Name != nil {
		name = *body.Name
	}
	if body.Volume != nil {
		vol = *body.Volume
	}
	if body.Muted != nil {
		muted = *body.Muted
	}
	if err := s.st.UpdateBackingTrack(tid, name, vol, muted); err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}
	return c.NoContent(http.StatusNoContent)
}

// reorderBackingTracks persists a new stem order (body: {"order": [tid, ...]}).
func (s *Server) reorderBackingTracks(c echo.Context) error {
	id, err := idParam(c)
	if err != nil {
		return err
	}
	var body struct {
		Order []int64 `json:"order"`
	}
	if err := c.Bind(&body); err != nil {
		return echo.NewHTTPError(http.StatusBadRequest, "invalid body")
	}
	if err := s.st.ReorderBackingTracks(id, body.Order); err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}
	return c.NoContent(http.StatusNoContent)
}

// deleteBackingTrack removes one track (file + db row). When the last track of a
// song is removed, the per-song sync data is cleared too.
func (s *Server) deleteBackingTrack(c echo.Context) error {
	id, err := idParam(c)
	if err != nil {
		return err
	}
	tid, err := tidParam(c)
	if err != nil {
		return err
	}
	if t, err := s.st.GetBackingTrack(tid); err == nil && t.Filename != "" {
		_ = os.Remove(filepath.Join(s.backingDir, t.Filename))
	}
	if err := s.st.DeleteBackingTrack(tid); err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}
	if rest, err := s.st.BackingTracks(id); err == nil && len(rest) == 0 {
		_ = s.st.SetBacking(id, "")
		_ = s.st.SetBackingSync(id, "")
	}
	return c.NoContent(http.StatusNoContent)
}

// getBackingTrackAudio serves a track's audio file (Range-enabled for seeking).
func (s *Server) getBackingTrackAudio(c echo.Context) error {
	tid, err := tidParam(c)
	if err != nil {
		return err
	}
	t, err := s.st.GetBackingTrack(tid)
	if err != nil || t.Filename == "" {
		return echo.NewHTTPError(http.StatusNotFound, "no backing track")
	}
	return c.File(filepath.Join(s.backingDir, t.Filename))
}

// postBackingSync stores the sync data (offset, bpm, section markers) as JSON.
func (s *Server) postBackingSync(c echo.Context) error {
	id, err := idParam(c)
	if err != nil {
		return err
	}
	body, err := io.ReadAll(c.Request().Body)
	if err != nil {
		return echo.NewHTTPError(http.StatusBadRequest, "invalid body")
	}
	if !json.Valid(body) {
		return echo.NewHTTPError(http.StatusBadRequest, "invalid json")
	}
	if err := s.st.SetBackingSync(id, string(body)); err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}
	return c.NoContent(http.StatusNoContent)
}

// postLyricsSync fetches lyrics from LRCLIB for the song's artist/title and
// stores them as an overlay. Only ever runs on explicit user request (never
// during indexing). Returns how well the fetched lyrics aligned to the score.
func (s *Server) postLyricsSync(c echo.Context) error {
	id, err := idParam(c)
	if err != nil {
		return err
	}
	row, err := s.st.Get(id)
	if err != nil {
		return echo.NewHTTPError(http.StatusNotFound, "song not found")
	}
	if strings.TrimSpace(row.Title) == "" {
		return echo.NewHTTPError(http.StatusUnprocessableEntity, "song has no title to search by")
	}

	ctx, cancel := context.WithTimeout(c.Request().Context(), 15*time.Second)
	defer cancel()
	track, err := lrclib.New().Get(ctx, row.Artist, row.Title, row.Album, 0)
	if err != nil {
		return echo.NewHTTPError(http.StatusBadGateway, "lrclib: "+err.Error())
	}
	plain := track.PlainLyrics
	if plain == "" {
		plain = stripLRCTimestamps(track.SyncedLyrics)
	}
	if strings.TrimSpace(plain) == "" {
		return echo.NewHTTPError(http.StatusUnprocessableEntity, "no usable lyrics in match")
	}

	// Measure alignment quality against the converted song before committing.
	song, ok := s.cachedSong(id, row)
	if !ok && s.root != "" {
		song, _ = gpx.LoadSong(filepath.Join(s.root, row.RelPath))
	}
	matched, total := gpx.AlignSectionLyrics(song.Sections, plain)

	blob, _ := json.Marshal(lyricsSyncOverlay{
		Source: "lrclib:" + strconv.FormatInt(track.ID, 10),
		Plain:  plain,
	})
	if err := s.st.SetLyricsSync(id, string(blob)); err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}
	return c.JSON(http.StatusOK, map[string]any{
		"source":  "lrclib:" + strconv.FormatInt(track.ID, 10),
		"matched": matched,
		"total":   total,
		"track":   track.TrackName,
		"artist":  track.ArtistName,
	})
}

// deleteLyricsSync clears the synced-lyrics overlay, reverting to the parser's
// own lyric layout.
func (s *Server) deleteLyricsSync(c echo.Context) error {
	id, err := idParam(c)
	if err != nil {
		return err
	}
	if err := s.st.SetLyricsSync(id, ""); err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}
	return c.NoContent(http.StatusNoContent)
}

// stripLRCTimestamps turns synced LRC lines ("[mm:ss.xx] text") into plain text.
func stripLRCTimestamps(lrc string) string {
	var b strings.Builder
	for _, line := range strings.Split(lrc, "\n") {
		for {
			i := strings.IndexByte(line, '[')
			j := strings.IndexByte(line, ']')
			if i != 0 || j < 0 {
				break
			}
			line = line[j+1:]
		}
		b.WriteString(strings.TrimSpace(line))
		b.WriteByte('\n')
	}
	return b.String()
}

// postNote sets the song's markdown note. Body: {"note": string}.
func (s *Server) postNote(c echo.Context) error {
	id, err := idParam(c)
	if err != nil {
		return err
	}
	var body struct {
		Note string `json:"note"`
	}
	if err := c.Bind(&body); err != nil {
		return echo.NewHTTPError(http.StatusBadRequest, "invalid body")
	}
	if err := s.st.SetSongNote(id, body.Note); err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}
	return c.JSON(http.StatusOK, map[string]any{"id": id, "note": body.Note})
}

// postTranspose sets the display transposition. Body: {"semitones": int}.
func (s *Server) postTranspose(c echo.Context) error {
	id, err := idParam(c)
	if err != nil {
		return err
	}
	var body struct {
		Semitones int `json:"semitones"`
	}
	if err := c.Bind(&body); err != nil {
		return echo.NewHTTPError(http.StatusBadRequest, "invalid body")
	}
	// Keep within one octave either way.
	if body.Semitones < -11 {
		body.Semitones = -11
	}
	if body.Semitones > 11 {
		body.Semitones = 11
	}
	if err := s.st.SetTranspose(id, body.Semitones); err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}
	return c.JSON(http.StatusOK, map[string]any{"id": id, "transpose": body.Semitones})
}

// putChordOverride sets a custom fingering for a chord in a song. Body:
// {"frets": [..|null], "base_fret": n}.
func (s *Server) putChordOverride(c echo.Context) error {
	id, err := idParam(c)
	if err != nil {
		return err
	}
	name := c.Param("name")
	body, err := io.ReadAll(c.Request().Body)
	if err != nil {
		return echo.NewHTTPError(http.StatusBadRequest, "invalid body")
	}
	// Validate it parses as a chord diagram before storing.
	var ch gpx.Chord
	if err := json.Unmarshal(body, &ch); err != nil {
		return echo.NewHTTPError(http.StatusBadRequest, "invalid diagram")
	}
	if err := s.st.PutChordOverride(id, name, json.RawMessage(body)); err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}
	return c.JSON(http.StatusOK, ch)
}

// deleteChordOverride removes a chord's custom fingering (revert to original).
func (s *Server) deleteChordOverride(c echo.Context) error {
	id, err := idParam(c)
	if err != nil {
		return err
	}
	if err := s.st.DeleteChordOverride(id, c.Param("name")); err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}
	return c.NoContent(http.StatusNoContent)
}

// postClearCache drops all cached song JSON so songs are re-parsed with the
// current converter on next view (no full reindex needed).
func (s *Server) postClearCache(c echo.Context) error {
	if err := s.st.ClearCaches(); err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}
	return c.JSON(http.StatusOK, map[string]any{"status": "cleared"})
}

// postStar toggles the worked-on flag for a song. Body: {"starred": bool}.
func (s *Server) postStar(c echo.Context) error {
	id, err := idParam(c)
	if err != nil {
		return err
	}
	var body struct {
		Starred bool `json:"starred"`
	}
	if err := c.Bind(&body); err != nil {
		return echo.NewHTTPError(http.StatusBadRequest, "invalid body")
	}
	if err := s.st.SetStar(id, body.Starred); err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}
	return c.JSON(http.StatusOK, map[string]any{"id": id, "starred": body.Starred})
}

// getAnnotations returns all per-bar annotations for a song.
func (s *Server) getAnnotations(c echo.Context) error {
	id, err := idParam(c)
	if err != nil {
		return err
	}
	anns, err := s.st.Annotations(id)
	if err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}
	if anns == nil {
		anns = []store.Annotation{}
	}
	return c.JSON(http.StatusOK, anns)
}

// putAnnotation upserts the annotation for a bar. An empty text and no diagram
// clears it. Body: {"text": string, "diagram": {...}|null}.
func (s *Server) putAnnotation(c echo.Context) error {
	id, err := idParam(c)
	if err != nil {
		return err
	}
	bar, err := strconv.Atoi(c.Param("bar"))
	if err != nil {
		return echo.NewHTTPError(http.StatusBadRequest, "invalid bar")
	}
	var a store.Annotation
	if err := c.Bind(&a); err != nil {
		return echo.NewHTTPError(http.StatusBadRequest, "invalid body")
	}
	a.Bar = bar
	if err := s.st.PutAnnotation(id, a); err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}
	return c.JSON(http.StatusOK, a)
}

// deleteAnnotation removes the annotation for a bar.
func (s *Server) deleteAnnotation(c echo.Context) error {
	id, err := idParam(c)
	if err != nil {
		return err
	}
	bar, err := strconv.Atoi(c.Param("bar"))
	if err != nil {
		return echo.NewHTTPError(http.StatusBadRequest, "invalid bar")
	}
	if err := s.st.DeleteAnnotation(id, bar); err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}
	return c.NoContent(http.StatusNoContent)
}

// cachedSong returns the canonical converted song from the index cache, if a
// valid (matching mtime) entry exists.
func (s *Server) cachedSong(id int64, row store.Song) (gpx.Song, bool) {
	cached, ok, _ := s.st.GetCache(id, row.Mtime)
	if !ok {
		return gpx.Song{}, false
	}
	var song gpx.Song
	if err := json.Unmarshal([]byte(cached), &song); err != nil {
		return gpx.Song{}, false
	}
	return song, true
}

// getFacets handles GET /api/facets, returning filter values for the UI.
func (s *Server) getFacets(c echo.Context) error {
	f, err := s.st.Facets()
	if err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}
	return c.JSON(http.StatusOK, f)
}

// postReindex starts a background reindex of the collection root.
func (s *Server) postReindex(c echo.Context) error {
	if s.root == "" {
		return echo.NewHTTPError(http.StatusBadRequest, "server started without --root")
	}
	s.reindex.mu.Lock()
	if s.reindex.running {
		s.reindex.mu.Unlock()
		return echo.NewHTTPError(http.StatusConflict, "reindex already running")
	}
	full, _ := strconv.ParseBool(c.QueryParam("full"))
	s.reindex.running = true
	s.reindex.started = time.Now()
	s.reindex.stats = index.Stats{}
	s.reindex.mu.Unlock()

	go func() {
		stats, _ := index.Run(s.st, index.Options{
			Root:    s.root,
			Workers: 8,
			Full:    full,
			Progress: func(st index.Stats, _ string) {
				s.reindex.mu.Lock()
				s.reindex.stats = st
				s.reindex.mu.Unlock()
			},
		})
		s.reindex.mu.Lock()
		s.reindex.stats = stats
		s.reindex.running = false
		s.reindex.done = time.Now()
		s.reindex.mu.Unlock()
	}()
	return c.JSON(http.StatusAccepted, map[string]any{"status": "started"})
}

// getReindexStatus reports the progress of the current/last reindex.
func (s *Server) getReindexStatus(c echo.Context) error {
	s.reindex.mu.Lock()
	defer s.reindex.mu.Unlock()
	return c.JSON(http.StatusOK, map[string]any{
		"running": s.reindex.running,
		"stats":   s.reindex.stats,
		"started": s.reindex.started,
		"done":    s.reindex.done,
	})
}

// idParam parses the :id path parameter, returning a 400 HTTP error when it is
// missing or not an integer.
func idParam(c echo.Context) (int64, error) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		return 0, echo.NewHTTPError(http.StatusBadRequest, "invalid id")
	}
	return id, nil
}

func tidParam(c echo.Context) (int64, error) {
	tid, err := strconv.ParseInt(c.Param("tid"), 10, 64)
	if err != nil {
		return 0, echo.NewHTTPError(http.StatusBadRequest, "invalid track id")
	}
	return tid, nil
}

func atoiDefault(s string, def int) int {
	if s == "" {
		return def
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		return def
	}
	return n
}
