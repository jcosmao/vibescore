// Package api exposes the song index and on-demand full-song JSON over HTTP
// using the Echo framework.
package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/labstack/echo/v5"

	"vibescore/internal/gpx"
	"vibescore/internal/index"
	"vibescore/internal/midi"
	"vibescore/internal/multitrack"
	"vibescore/internal/soundfont"
	"vibescore/internal/store"
)

// Server holds the dependencies shared by the HTTP handlers.
type Server struct {
	st           *store.Store
	root         string // collection root, used by reindex
	uploadsDir   string // writable dir of UI-uploaded scores ("" = <root>/_uploads)
	backingDir   string // where uploaded backing tracks are stored
	soundfontDir string // dir of uploadable .sf2/.sf3 soundfonts (on the data PVC)
	mscore       string // MuseScore binary for .gp/.gpx -> .mid generation ("" = off)
	ffmpeg       string // ffmpeg binary: .sf2 -> .sf3 samples, multitrack split ("" = off)
	ffprobe      string // ffprobe binary: channel count of uploaded backing audio ("" = no split)
	auth         AuthConfig

	reindex reindexState
	sf3jobs sf3State
	tabs    sync.Map // id -> tabCacheEntry (lazy, in-memory tablature cache)
	midiGen sync.Map // id -> *sync.Mutex: one MuseScore run per song at a time
	openapi []byte   // OpenAPI spec generated from the route table at Register time
}

// songPath resolves a song's rel_path to its on-disk file: UI uploads (rel
// "_uploads/…") live in the writable uploadsDir when one is configured,
// everything else under the (possibly read-only) collection root.
func (s *Server) songPath(rel string) string {
	if s.uploadsDir != "" {
		if r, ok := strings.CutPrefix(rel, index.UploadsPrefix); ok {
			return filepath.Join(s.uploadsDir, r)
		}
	}
	return filepath.Join(s.root, rel)
}

// tabCacheEntry caches a parsed tablature JSON blob, valid for one file mtime.
type tabCacheEntry struct {
	mtime int64
	blob  []byte
}

type reindexState struct {
	mu      sync.Mutex
	running bool
	stats   index.Stats
	started time.Time
	done    time.Time
}

// sf3Job tracks one background .sf2 -> .sf3 compression, surfaced to the UI.
type sf3Job struct {
	Name    string    `json:"name"`            // source .sf2 filename
	State   string    `json:"state"`           // "converting" | "done" | "error"
	Err     string    `json:"error,omitempty"` // set when State == "error"
	Started time.Time `json:"started"`
	Done    time.Time `json:"done,omitempty"`
}

// sf3State is the registry of background conversion jobs (in-memory; the work is
// transient and a restart simply leaves whatever files exist on disk).
type sf3State struct {
	mu   sync.Mutex
	jobs []*sf3Job
}

func (st *sf3State) add(name string) *sf3Job {
	st.mu.Lock()
	defer st.mu.Unlock()
	j := &sf3Job{Name: name, State: "converting", Started: time.Now()}
	st.jobs = append(st.jobs, j)
	return j
}

func (st *sf3State) finish(j *sf3Job, err error) {
	st.mu.Lock()
	defer st.mu.Unlock()
	j.Done = time.Now()
	if err != nil {
		j.State = "error"
		j.Err = err.Error()
	} else {
		j.State = "done"
	}
}

// list returns a snapshot, dropping finished jobs older than 60s so the UI shows
// a result briefly then clears it.
func (st *sf3State) list() []sf3Job {
	st.mu.Lock()
	defer st.mu.Unlock()
	kept := st.jobs[:0]
	out := []sf3Job{}
	for _, j := range st.jobs {
		if j.State != "converting" && time.Since(j.Done) > 60*time.Second {
			continue
		}
		kept = append(kept, j)
		out = append(out, *j)
	}
	st.jobs = kept
	return out
}

// New creates an API server over the given store, collection root, the
// directory where backing tracks are uploaded, and the auth configuration.
// uploadsDir is the writable home of UI-uploaded scores when the collection
// root is read-only (indexed under the virtual "_uploads/" rel_path prefix);
// empty keeps the historic <root>/_uploads location.
func New(st *store.Store, root, uploadsDir, backingDir, soundfontDir, mscore string, auth AuthConfig) *Server {
	if backingDir != "" {
		_ = os.MkdirAll(backingDir, 0o750)
	}
	if uploadsDir != "" {
		_ = os.MkdirAll(uploadsDir, 0o750)
		log.Printf("uploads: scores stored in %s (rel_path prefix _uploads/)", uploadsDir)
	}
	if soundfontDir != "" {
		_ = os.MkdirAll(soundfontDir, 0o750)
	}
	if mscore == "" {
		log.Printf("midi: MuseScore disabled (no -mscore)")
	} else if !fileExists(mscore) {
		log.Printf("midi: WARNING MuseScore not found at %q", mscore)
	} else {
		log.Printf("midi: MuseScore enabled (%s)", mscore)
	}
	// .sf2 -> .sf3 compression is ours (internal/soundfont); ffmpeg only encodes
	// the individual samples to Ogg Vorbis. Absent -> uploads stay uncompressed.
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		log.Printf("soundfont: ffmpeg not found; uploaded .sf2 kept uncompressed")
		ffmpeg = ""
	} else {
		log.Printf("soundfont: sf2->sf3 compression enabled (%s)", ffmpeg)
	}
	// multichannel backing uploads (.mogg/.ogx stems) are split with ffmpeg;
	// ffprobe tells them apart from plain mono/stereo files.
	ffprobe, err := exec.LookPath("ffprobe")
	if err != nil || ffmpeg == "" {
		log.Printf("backing: ffmpeg/ffprobe not found; multitrack uploads not split")
		ffprobe = ""
	}
	return &Server{st: st, root: root, uploadsDir: uploadsDir, backingDir: backingDir, soundfontDir: soundfontDir, mscore: mscore, ffmpeg: ffmpeg, ffprobe: ffprobe, auth: auth}
}

// Register mounts the API routes under /api on e.
func (s *Server) Register(e *echo.Echo) {
	g := e.Group("/api")
	g.Use(s.auditMiddleware()) // outermost: also records requests the auth middleware rejects
	g.Use(s.auth.authMiddleware(map[string]bool{
		"/api/reindex":              true,
		"/api/clearcache":           true,
		"/api/config":               true, // admin: set MIDI generation defaults
		"/api/soundfont/upload":     true, // admin: upload a soundfont
		"/api/soundfont/select":     true, // admin: set the global default
		"/api/soundfont/kind":       true, // admin: classify a font gm/specific
		"/api/soundfont/rename":     true, // admin: renames a shared file (breaks other users' selection)
		"/api/soundfont/file/:name": true, // DELETE is admin (GET is open: handled first)
		"/api/songs/:id/prefs/:kind/default": true, // admin: promote a user's prefs to song default
		"/api/admin/pref-requests/accept":    true,
		"/api/admin/pref-requests/reject":    true,
		"/api/songs/:id/publish":             true, // admin: make the song's draft setup live
		"/api/songs/:id/share":               true, // admin: create/rotate/revoke the public link
		"/api/songs/:id/recache":             true, // admin: drop and re-parse the song's cache
	}, map[string]bool{
		// read-only callers may trigger MIDI generation so they can play a song
		// (it only writes the derived .mid, like a cache).
		"/api/songs/:id/midi/generate": true,
		// PERSONAL writes: these mutate only the caller's own per-user state
		// (starred list, practice overlays, their MIDI mix) — never the shared
		// library — so read-only callers may use them too.
		"/api/songs/:id/star":              true,
		"/api/songs/:id/tags":              true, // tags are personal: each user has their own
		"/api/songs/:id/prefs/:kind":       true,
		"/api/songs/:id/midi/mix":          true,
		"/api/songs/:id/backing/sync":      true,
		"/api/songs/:id/transpose":         true,
		"/api/songs/:id/backing/tracks/:tid": true, // volume/mute/offset are personal; name/binding re-checked in the handler
		// video memos: any user records their own; rename/delete guarded by
		// ownsVideo in the handlers (uploader or admin only)
		"/api/songs/:id/videos":       true,
		"/api/songs/:id/videos/:vid":  true,
		// linked files (PDF, photos): same rule as videos, ownsAttachment guards edits
		"/api/songs/:id/attachments":      true,
		"/api/songs/:id/attachments/:aid": true,
		"/api/songs/:id/prefs/request": true, // file/cancel your own promotion request
	}))
	g.GET("/me", s.getMe)
	g.GET("/admin/audit", s.getAuditLog)
	g.GET("/admin/audit/download", s.downloadAuditLog)
	g.GET("/news", s.getNews)
	g.GET("/songs", s.searchSongs)
	g.GET("/songs/:id", s.getSong)
	g.POST("/songs/upload", s.uploadSong)
	g.GET("/songs/:id/download", s.downloadSong)
	g.GET("/songs/:id/tab", s.getTab)
	g.POST("/songs/:id/share", s.postShare)   // create/rotate public share link (admin)
	g.DELETE("/songs/:id/share", s.deleteShare) // revoke public share link (admin)
	g.POST("/songs/:id/recache", s.postRecacheSong)
	g.POST("/songs/:id/star", s.postStar)
	// Per-user practice overlays (see user_song_prefs): each caller reads and
	// writes their OWN state; admins can list everyone's and promote one to
	// the shared song default.
	g.GET("/songs/:id/prefs", s.getMyPrefs)
	g.PUT("/songs/:id/prefs/:kind", s.putMyPref)
	g.DELETE("/songs/:id/prefs/:kind", s.deleteMyPref)
	g.GET("/songs/:id/prefs/:kind/all", s.getAllPrefs)          // admin
	g.POST("/songs/:id/prefs/:kind/default", s.postPrefDefault) // admin
	// "promote my setup" requests: any user files one; admin lists/accepts/rejects
	g.POST("/songs/:id/prefs/request", s.postPrefRequest)
	g.DELETE("/songs/:id/prefs/request", s.deletePrefRequest)
	g.GET("/admin/pref-requests", s.getPrefRequests)
	g.POST("/admin/pref-requests/accept", s.postAcceptPrefRequest)
	g.POST("/admin/pref-requests/reject", s.postRejectPrefRequest)
	g.POST("/songs/:id/publish", s.postPublishSong) // admin: publish the draft setup
	g.POST("/songs/:id/transpose", s.postTranspose)
	g.POST("/songs/:id/note", s.postNote)
	g.PUT("/songs/:id/tags", s.putSongTags)
	// Tag sharing: a tag's owner shares it with users or groups, who then see
	// it and may put songs under it (see store/sharing.go).
	g.PUT("/songs/:id/shared-tags", s.putSongSharedTag)
	g.GET("/tag-shares", s.getTagShares)
	g.PUT("/tag-shares", s.putTagShares)
	g.GET("/users", s.getUsers)
	g.GET("/groups", s.getGroups)
	g.POST("/groups", s.saveGroup)
	g.PUT("/groups/:gid", s.saveGroup)
	g.DELETE("/groups/:gid", s.deleteGroup)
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
	// Per-song video memos (upload/rename/delete are writer-only; file GET is open).
	g.POST("/songs/:id/videos", s.uploadVideo)
	g.GET("/songs/:id/videos/:vid/file", s.getVideoFile)
	g.PATCH("/songs/:id/videos/:vid", s.renameVideo)
	g.DELETE("/songs/:id/videos/:vid", s.deleteVideo)
	// Files linked to a song (PDF sheet music, photos): same rules as videos.
	g.POST("/songs/:id/attachments", s.uploadAttachment)
	g.GET("/songs/:id/attachments/:aid/file", s.getAttachmentFile)
	g.PATCH("/songs/:id/attachments/:aid", s.renameAttachment)
	g.DELETE("/songs/:id/attachments/:aid", s.deleteAttachment)
	g.POST("/songs/:id/backing/sync", s.postBackingSync)
	g.POST("/songs/:id/midi/mix", s.postMidiMix)
	// Per-song MIDI backing (played in the browser via the global soundfont).
	g.POST("/songs/:id/midi", s.uploadMidi)
	g.POST("/songs/:id/midi/generate", s.generateMidi)
	g.GET("/songs/:id/midi", s.getMidi)
	g.DELETE("/songs/:id/midi", s.deleteMidi)
	// One global SoundFont (.sf2) shared by every song's MIDI playback.
	g.GET("/soundfont/info", s.soundfontInfo)
	g.GET("/soundfont/list", s.soundfontList)
	g.GET("/soundfont/jobs", s.soundfontJobs)
	g.POST("/soundfont/upload", s.uploadSoundfont)
	g.POST("/soundfont/select", s.selectSoundfont)
	g.POST("/soundfont/kind", s.setSoundfontKind)
	g.POST("/soundfont/tags", s.setSoundfontTags)
	g.POST("/soundfont/rename", s.renameSoundfont)
	g.GET("/presets/channel", s.listChannelPresets)
	g.POST("/presets/channel", s.saveChannelPreset)
	g.DELETE("/presets/channel/:id", s.deleteChannelPreset)
	g.GET("/soundfont/file/:name", s.soundfontFile)
	g.GET("/soundfont/presets/:name", s.soundfontPresets)
	g.DELETE("/soundfont/file/:name", s.deleteSoundfont)
	g.GET("/config", s.getConfig)
	g.POST("/config", s.postConfig)
	g.GET("/openapi.json", s.getOpenAPISpec)
	g.GET("/docs", s.getDocs)
	g.GET("/redoc.js", s.getRedocJS)
	g.GET("/facets", s.getFacets)
	g.POST("/reindex", s.postReindex)
	g.GET("/reindex/status", s.getReindexStatus)
	g.POST("/clearcache", s.postClearCache)

	// Public, UNAUTHENTICATED read-only access by share token. This group is NOT
	// behind authMiddleware; every route resolves a token to exactly one song and
	// can only read. The upstream SSO proxy (authelia) must allow /api/public/**
	// without auth — see PUBLIC_SHARE.md.
	pub := e.Group("/api/public")
	pub.GET("/song/:token", s.publicSong)
	pub.GET("/song/:token/tab", s.publicTab)
	pub.GET("/song/:token/midi", s.publicMidi)
	pub.GET("/song/:token/backing/:tid/audio", s.publicBackingAudio)
	pub.GET("/song/:token/videos/:vid/file", s.publicVideoFile)
	pub.GET("/song/:token/attachments/:aid/file", s.publicAttachmentFile)
	pub.GET("/soundfont", s.publicSoundfontInfo)
	pub.GET("/soundfont/file/:name", s.publicSoundfontFile)

	// Generate the OpenAPI doc from the now-complete route table (served at
	// /api/openapi.json, rendered by Redoc at /api/docs).
	s.openapi = buildOpenAPISpec(e)
}

// searchSongs handles GET /api/songs with metadata filters and pagination.
func (s *Server) searchSongs(c *echo.Context) error {
	p := store.SearchParams{
		Q:           c.QueryParam("q"),
		Artist:      c.QueryParam("artist"),
		Album:       c.QueryParam("album"),
		TempoMin:    atoiDefault(c.QueryParam("tempo_min"), 0),
		TempoMax:    atoiDefault(c.QueryParam("tempo_max"), 0),
		Sig:         c.QueryParam("sig"),
		Key:         c.QueryParam("key"),
		Starred:     c.QueryParam("starred") == "1" || c.QueryParam("starred") == "true",
		User:        identityFromCtx(c).owner(),
		Category:    c.QueryParam("category"),
		PatternType: c.QueryParam("pattern_type"),
		Sort:        c.QueryParam("sort"),
		Tags:        normTags(c.QueryParams()["tag"]),
		SharedTags:  parseSharedTags(c.QueryParams()["stag"]),
		Limit:       atoiDefault(c.QueryParam("limit"), 50),
		Offset:      atoiDefault(c.QueryParam("offset"), 0),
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
	if err := s.st.AttachStarred(p.User, songs); err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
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
// loadSongDoc returns the canonical converted song (from cache or by parsing the
// source), with the indexed title/artist overlaid and custom chord fingerings
// applied. overridden lists the chord names that were overridden.
func (s *Server) loadSongDoc(row store.Song) (song gpx.Song, overridden []string, err error) {
	cached, ok := s.cachedSong(row.ID, row)
	if ok {
		song = cached
	} else {
		if s.root == "" {
			return gpx.Song{}, nil, echo.NewHTTPError(http.StatusServiceUnavailable, "server started without --root; cannot locate file")
		}
		song, err = gpx.LoadSong(s.songPath(row.RelPath))
		if err != nil {
			return gpx.Song{}, nil, echo.NewHTTPError(http.StatusUnprocessableEntity, "cannot parse song: "+err.Error())
		}
		if blob, e := json.Marshal(song); e == nil {
			_ = s.st.SetCache(row.ID, string(blob), row.Mtime)
		}
	}
	song.Metadata.Title = row.Title
	if row.Artist != "" {
		song.Metadata.Artist = row.Artist
	}
	if overrides, e := s.st.ChordOverrides(row.ID); e == nil && len(overrides) > 0 {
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
	return song, overridden, nil
}

// songEnvelope is the full song-detail payload (chart + index-side state). The
// public read-only view omits the private/owner fields (note, share token) and
// uses the shared MIDI mix.
type songEnvelope struct {
	gpx.Song
	Starred        bool                 `json:"starred"`
	Tags           []string             `json:"tags,omitempty"` // the caller's personal tags; never in the public share
	TagsBy         map[string]string    `json:"tags_by,omitempty"` // own tags another user put on the song (tag -> user)
	SharedTags     []store.SharedTag    `json:"shared_tags,omitempty"` // tags other users shared with the caller
	Transpose      int                  `json:"transpose"`
	Note           string               `json:"note,omitempty"`
	BackingTracks  []store.BackingTrack `json:"backing_tracks"`
	BackingSync    json.RawMessage      `json:"backing_sync,omitempty"`
	ChordOverrides []string             `json:"chord_overrides"`
	Format         string               `json:"format"`
	Filename       string               `json:"filename,omitempty"`
	Category       string               `json:"category"`
	PatternType    string               `json:"pattern_type"`
	MidiMix        json.RawMessage      `json:"midi_mix,omitempty"`
	HasMidi        bool                 `json:"has_midi"`
	ShareToken     string               `json:"share_token,omitempty"`
	Public         bool                 `json:"public,omitempty"`
	Videos         []store.Video        `json:"videos,omitempty"`
	Attachments    []store.Attachment   `json:"attachments,omitempty"` // linked files (PDF, photos)
	// Prefs lists the caller's OWN per-user overlays by kind ('sync',
	// 'transpose', 'backing', plus 'midi_mix' from user_midi_mix). The
	// top-level fields above already carry the merged values; this map tells
	// the UI which of them are personal overrides (reset = DELETE the kind).
	Prefs map[string]json.RawMessage `json:"prefs,omitempty"`
	// Promotion-request workflow: MyPrefRequest = the caller has a pending
	// "promote my setup" request; PrefRequests (admins only) = users with one
	// on this song; PreviewUser echoes ?as=<user> when an admin is listening
	// to somebody else's setup.
	MyPrefRequest bool     `json:"my_pref_request,omitempty"`
	PrefRequests  []string `json:"pref_requests,omitempty"`
	PreviewUser   string   `json:"preview_user,omitempty"`
	// DraftTracks counts the unpublished backing tracks the caller can see, so
	// the UI can offer "publish this setup".
	DraftTracks int `json:"draft_tracks,omitempty"`
}

// backingOverlay is the per-user 'backing' pref: per-track playback state.
type backingOverlay map[string]struct {
	Volume *float64 `json:"volume,omitempty"`
	Muted  *bool    `json:"muted,omitempty"`
	Solo   *bool    `json:"solo,omitempty"`
	Offset *float64 `json:"offset,omitempty"`
}

// applyBackingOverlay merges a user's 'backing' pref into the shared track
// rows (volume / muted / solo / offset are personal; everything else is library).
func applyBackingOverlay(tracks []store.BackingTrack, raw string) {
	if raw == "" {
		return
	}
	var ov backingOverlay
	if json.Unmarshal([]byte(raw), &ov) != nil {
		return
	}
	for i := range tracks {
		o, ok := ov[strconv.FormatInt(tracks[i].ID, 10)]
		if !ok {
			continue
		}
		if o.Volume != nil {
			tracks[i].Volume = *o.Volume
		}
		if o.Muted != nil {
			tracks[i].Muted = *o.Muted
		}
		if o.Solo != nil {
			tracks[i].Solo = *o.Solo
		}
		if o.Offset != nil {
			tracks[i].Offset = *o.Offset
		}
	}
}

func (s *Server) getSong(c *echo.Context) error {
	id, err := idParam(c)
	if err != nil {
		return err
	}
	row, err := s.st.Get(id)
	if err != nil {
		return echo.NewHTTPError(http.StatusNotFound, "song not found")
	}
	song, overridden, err := s.loadSongDoc(row)
	if err != nil {
		return err
	}
	ident := identityFromCtx(c)
	owner := ident.owner()
	isAdmin := s.auth.canAdmin(ident.Role)
	// Admin preview: ?as=<user> swaps in THAT user's overlays so an admin can
	// hear a requested setup before promoting it. Admin-only by design.
	previewUser := ""
	if as := c.QueryParam("as"); as != "" && isAdmin {
		previewUser = as
		owner = as
	}
	// Per-user overlays: each field below is the caller's override when set,
	// else the shared song default. `prefs` reports which are overrides.
	userPrefs, _ := s.st.UserPrefs(owner, id)
	prefs := map[string]json.RawMessage{}
	for k, v := range userPrefs {
		prefs[k] = json.RawMessage(v)
	}
	var backingSync json.RawMessage
	if v, ok := userPrefs["sync"]; ok {
		backingSync = json.RawMessage(v)
	} else if row.BackingSync != "" {
		backingSync = json.RawMessage(row.BackingSync)
	}
	transpose := row.Transpose
	if v, ok := userPrefs["transpose"]; ok {
		var t struct {
			Transpose int `json:"transpose"`
		}
		if json.Unmarshal([]byte(v), &t) == nil {
			transpose = t.Transpose
		}
	}
	// MIDI mix is per-user: the caller's saved mix wins, else the shared default.
	var midiMix json.RawMessage
	if um, ok, _ := s.st.UserMidiMix(owner, id); ok {
		midiMix = json.RawMessage(um)
		prefs["midi_mix"] = midiMix
	} else if row.MidiMix != "" {
		midiMix = json.RawMessage(row.MidiMix)
	}
	sg := []store.Song{row}
	_ = s.st.AttachStarred(ident.owner(), sg) // starred stays the CALLER's even in preview
	all, _ := s.st.BackingTracks(id)
	tracks := make([]store.BackingTrack, 0, len(all))
	drafts := 0
	for _, t := range all {
		if !s.canSeeTrack(c, t) {
			continue
		}
		if !t.Published {
			drafts++
		}
		tracks = append(tracks, t)
	}
	applyBackingOverlay(tracks, userPrefs["backing"])
	videos, _ := s.st.Videos(id)
	attachments, _ := s.st.Attachments(id)
	tags, _ := s.st.Tags(id, ident.owner()) // the caller's own, even in an admin preview
	tagsBy, _ := s.st.TagsBy(id, ident.owner())
	sharedTags, _ := s.st.SongSharedTags(id, ident.owner())
	reqUsers, _ := s.st.PrefRequestUsers(id)
	myReq := false
	for _, u := range reqUsers {
		if u == ident.owner() {
			myReq = true
		}
	}
	if !isAdmin {
		reqUsers = nil // the pending list is admin information
	}
	return c.JSON(http.StatusOK, songEnvelope{
		Song: song, Starred: sg[0].Starred, Tags: tags, TagsBy: tagsBy, SharedTags: sharedTags, Transpose: transpose, Note: row.Note,
		BackingTracks: tracks, BackingSync: backingSync,
		ChordOverrides: overridden, Format: row.Format, Filename: row.Filename,
		Category: row.Category, PatternType: row.PatternType, MidiMix: midiMix,
		HasMidi: fileExists(s.midiPath(id)), ShareToken: row.ShareToken, Videos: videos, Attachments: attachments,
		Prefs: prefs, MyPrefRequest: myReq, PrefRequests: reqUsers, PreviewUser: previewUser,
		DraftTracks: drafts,
	})
}

// getTab serves a song's tablature (per stringed track) as JSON, parsed lazily
// from the source file and cached in memory (keyed by file mtime). Separate from
// getSong so the lighter song document stays cheap for views that never open tab.
func (s *Server) getTab(c *echo.Context) error {
	id, err := idParam(c)
	if err != nil {
		return err
	}
	row, err := s.st.Get(id)
	if err != nil {
		return echo.NewHTTPError(http.StatusNotFound, "song not found")
	}
	return s.serveTab(c, row)
}

// serveTab serves a song row's tablature JSON (lazy parse, in-memory cache).
func (s *Server) serveTab(c *echo.Context, row store.Song) error {
	if v, ok := s.tabs.Load(row.ID); ok {
		if e := v.(tabCacheEntry); e.mtime == row.Mtime {
			return c.JSONBlob(http.StatusOK, e.blob)
		}
	}
	if s.root == "" {
		return echo.NewHTTPError(http.StatusServiceUnavailable, "server started without --root; cannot locate file")
	}
	tab, err := gpx.LoadTab(s.songPath(row.RelPath))
	if err != nil {
		return echo.NewHTTPError(http.StatusUnprocessableEntity, "cannot parse tab: "+err.Error())
	}
	blob, err := json.Marshal(tab)
	if err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}
	s.tabs.Store(row.ID, tabCacheEntry{mtime: row.Mtime, blob: blob})
	return c.JSONBlob(http.StatusOK, blob)
}

// downloadSong serves the original source file (the .gpx/.gp/... on disk) as a
// download, named after the indexed filename.
func (s *Server) downloadSong(c *echo.Context) error {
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
	c.Response().Header().Set(echo.HeaderContentDisposition, mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	return serveFile(c, s.songPath(row.RelPath))
}

// audioExts are the accepted backing-track extensions. This is a security
// boundary, not just input validation: the stored file keeps the uploaded
// extension and is later served by c.File, which derives Content-Type from it.
// Without the whitelist an upload named ".html"/".js" would be served as such
// from the app's own origin — same-origin script the CSP happily allows.
var audioExts = map[string]bool{
	".mp3": true, ".ogg": true, ".oga": true, ".ogx": true, ".wav": true, ".flac": true,
	".m4a": true, ".aac": true, ".opus": true, ".weba": true, ".webm": true,
}

// addBackingTrack stores an uploaded audio file as a new backing track (stem)
// for the song. The optional "name" form field labels it (e.g. bass, drums).
//
// A file with more than two channels (a Rock Band style multitrack) is split
// into one stem per instrument instead, see internal/multitrack; the response
// is then the list of created tracks. A .mogg is always unwrapped first (its
// header stripped) since browsers cannot decode it as-is.
//
// A .zip / .tar.gz / .tgz is unpacked instead: every supported audio file in
// it becomes a track (named after its file), anything else is skipped, and the
// response is the list of created tracks (see backing_archive.go).
func (s *Server) addBackingTrack(c *echo.Context) error {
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
	owner := identityFromCtx(c).owner()
	if kind := archiveKind(fh.Filename); kind != "" {
		created, err := s.addBackingArchive(id, owner, fh, kind)
		if err != nil {
			return err
		}
		return c.JSON(http.StatusOK, created)
	}
	name := c.FormValue("name")
	if name == "" {
		name = strings.TrimSuffix(fh.Filename, filepath.Ext(fh.Filename))
	}
	ext := strings.ToLower(filepath.Ext(fh.Filename))
	if ext == "" {
		ext = ".mp3"
	}
	if !audioExts[ext] && ext != ".mogg" {
		return echo.NewHTTPError(http.StatusBadRequest, "unsupported audio format")
	}
	src, err := fh.Open()
	if err != nil {
		return echo.NewHTTPError(http.StatusBadRequest, err.Error())
	}
	defer src.Close()
	created, err := s.ingestBacking(id, name, owner, ext, src)
	if err != nil {
		return err
	}
	if len(created) == 1 {
		return c.JSON(http.StatusOK, created[0])
	}
	return c.JSON(http.StatusOK, created)
}

// ingestBacking stores one audio stream (extension ext, already whitelisted)
// as backing track(s) of song id: a .mogg is unwrapped, and a file with more
// than two channels is split into one stem per instrument. Errors are
// *echo.HTTPError.
func (s *Server) ingestBacking(id int64, name, owner, ext string, src io.Reader) ([]store.BackingTrack, error) {
	mogg := ext == ".mogg"
	if mogg && s.ffprobe == "" {
		return nil, echo.NewHTTPError(http.StatusServiceUnavailable, ".mogg needs ffmpeg on the server")
	}
	tmp, err := os.CreateTemp(s.backingDir, "upload-*.tmp")
	if err != nil {
		return nil, echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}
	defer func() { _ = os.Remove(tmp.Name()) }() // renamed away on success; no-op then
	if mogg {
		ext = ".ogg"
		err = multitrack.StripMogg(src, tmp)
	} else {
		_, err = io.Copy(tmp, src)
	}
	tmp.Close()
	if errors.Is(err, multitrack.ErrEncryptedMogg) {
		return nil, echo.NewHTTPError(http.StatusBadRequest, err.Error())
	}
	if errors.Is(err, errArchiveTooBig) {
		return nil, echo.NewHTTPError(http.StatusRequestEntityTooLarge, err.Error())
	}
	if err != nil {
		return nil, echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}

	n := 0
	if s.ffprobe != "" {
		n, _ = multitrack.Channels(s.ffprobe, tmp.Name()) // unreadable -> stored as-is, like before
	}
	if n <= 2 {
		t, err := s.storeBackingFile(id, name, owner, tmp.Name(), ext)
		if err != nil {
			return nil, echo.NewHTTPError(http.StatusInternalServerError, err.Error())
		}
		return []store.BackingTrack{t}, nil
	}

	st, err := multitrack.Analyze(s.ffmpeg, tmp.Name(), n)
	if err != nil {
		return nil, echo.NewHTTPError(http.StatusBadRequest, "multitrack: "+err.Error())
	}
	groups := multitrack.Group(st)
	if len(groups) == 0 {
		return nil, echo.NewHTTPError(http.StatusBadRequest, "multitrack: every channel is silent")
	}
	outs := make([]string, len(groups))
	for i := range groups {
		outs[i] = fmt.Sprintf("%s-%d.m4a", strings.TrimSuffix(tmp.Name(), ".tmp"), i)
	}
	defer func() {
		for _, o := range outs {
			_ = os.Remove(o)
		}
	}()
	if err := multitrack.Split(s.ffmpeg, tmp.Name(), groups, outs); err != nil {
		return nil, echo.NewHTTPError(http.StatusInternalServerError, "multitrack: "+err.Error())
	}
	created := make([]store.BackingTrack, 0, len(groups))
	for i, g := range groups {
		t, err := s.storeBackingFile(id, name+" "+multitrack.Name(g), owner, outs[i], ".m4a")
		if err != nil {
			return nil, echo.NewHTTPError(http.StatusInternalServerError, err.Error())
		}
		created = append(created, t)
	}
	return created, nil
}

// storeBackingFile registers a backing track row and moves the audio at path
// into backingDir under "<songID>-<trackID><ext>", so stems never collide.
func (s *Server) storeBackingFile(songID int64, name, owner, path, ext string) (store.BackingTrack, error) {
	tid, err := s.st.AddBackingTrack(songID, name, "", owner)
	if err != nil {
		return store.BackingTrack{}, err
	}
	fname := strconv.FormatInt(songID, 10) + "-" + strconv.FormatInt(tid, 10) + ext
	if err := os.Rename(path, filepath.Join(s.backingDir, fname)); err != nil {
		_ = s.st.DeleteBackingTrack(tid)
		return store.BackingTrack{}, err
	}
	if err := s.st.SetBackingTrackFilename(tid, fname); err != nil {
		return store.BackingTrack{}, err
	}
	_ = s.st.AddNews(time.Now().Unix(), owner, store.NewsBacking, songID, tid, name)
	return s.st.GetBackingTrack(tid)
}

// ownsTrack reports whether the caller may modify/delete a backing track. Admins
// (and the disabled-auth single user) may touch any track; an RW user may only
// touch tracks they uploaded themselves.
// canSeeTrack reports whether the caller may see a backing track at all. A
// draft (unpublished) track is visible only to its uploader and to admins,
// which is exactly ownsTrack's rule.
func (s *Server) canSeeTrack(c *echo.Context, t store.BackingTrack) bool {
	return t.Published || s.ownsTrack(c, t)
}

func (s *Server) ownsTrack(c *echo.Context, t store.BackingTrack) bool {
	id := identityFromCtx(c)
	if !s.auth.Enabled() || s.auth.canAdmin(id.Role) {
		return true
	}
	return t.AddedBy == id.owner()
}

// updateBackingTrack updates a track. Split personality: volume / muted /
// solo / offset are PERSONAL playback state and land in the caller's 'backing'
// overlay (any authenticated reader); name and the MIDI-channel binding are
// library structure and stay writer-gated (the route sits in roPaths, so the
// role must be re-checked here).
func (s *Server) updateBackingTrack(c *echo.Context) error {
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
		Solo   *bool    `json:"solo"`
		// midi_channel: absent = leave as-is, null = unbind override, int = bind
		// the track as that channel's override.
		MidiChannel json.RawMessage `json:"midi_channel"`
		Offset      *float64        `json:"offset"`
		// published: admin-only, publishes one track or sends it back to draft.
		Published *bool `json:"published"`
	}
	if err := c.Bind(&body); err != nil {
		return echo.NewHTTPError(http.StatusBadRequest, "invalid body")
	}
	ident := identityFromCtx(c)
	if body.Name != nil || len(body.MidiChannel) > 0 {
		if s.auth.Enabled() && !ident.Role.canWrite() {
			return echo.NewHTTPError(http.StatusForbidden, "read-only access")
		}
		if !s.ownsTrack(c, cur) {
			return echo.NewHTTPError(http.StatusForbidden, "not your track")
		}
	}
	if body.Published != nil {
		if !s.auth.canAdmin(ident.Role) {
			return echo.NewHTTPError(http.StatusForbidden, "admin access required")
		}
		if err := s.st.SetBackingTrackPublished(tid, *body.Published); err != nil {
			return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
		}
	}
	if body.Name != nil {
		if err := s.st.UpdateBackingTrack(tid, *body.Name, cur.Volume, cur.Muted); err != nil {
			return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
		}
	}
	if len(body.MidiChannel) > 0 {
		var ch *int
		if string(body.MidiChannel) != "null" {
			var v int
			if err := json.Unmarshal(body.MidiChannel, &v); err != nil {
				return echo.NewHTTPError(http.StatusBadRequest, "invalid midi_channel")
			}
			ch = &v
		}
		if err := s.st.SetBackingTrackChannel(tid, ch); err != nil {
			return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
		}
	}
	if body.Volume != nil || body.Muted != nil || body.Solo != nil || body.Offset != nil {
		if err := s.mergeBackingPref(ident.owner(), cur.SongID, tid, body.Volume, body.Muted, body.Solo, body.Offset); err != nil {
			return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
		}
	}
	return c.NoContent(http.StatusNoContent)
}

// mergeBackingPref read-modify-writes one track's entry inside the user's
// 'backing' overlay blob.
func (s *Server) mergeBackingPref(user string, songID, tid int64, vol *float64, muted, solo *bool, offset *float64) error {
	raw, _, err := s.st.UserPref(user, songID, "backing")
	if err != nil {
		return err
	}
	ov := map[string]map[string]any{}
	if raw != "" {
		_ = json.Unmarshal([]byte(raw), &ov)
	}
	key := strconv.FormatInt(tid, 10)
	if ov[key] == nil {
		ov[key] = map[string]any{}
	}
	if vol != nil {
		ov[key]["volume"] = *vol
	}
	if muted != nil {
		ov[key]["muted"] = *muted
	}
	if solo != nil {
		ov[key]["solo"] = *solo
	}
	if offset != nil {
		ov[key]["offset"] = *offset
	}
	b, err := json.Marshal(ov)
	if err != nil {
		return err
	}
	return s.st.SetUserPref(user, songID, "backing", string(b))
}

// reorderBackingTracks persists a new stem order (body: {"order": [tid, ...]}).
func (s *Server) reorderBackingTracks(c *echo.Context) error {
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
func (s *Server) deleteBackingTrack(c *echo.Context) error {
	id, err := idParam(c)
	if err != nil {
		return err
	}
	tid, err := tidParam(c)
	if err != nil {
		return err
	}
	if s.auth.Enabled() && !identityFromCtx(c).Role.canWrite() {
		return echo.NewHTTPError(http.StatusForbidden, "read-only access")
	}
	t, err := s.st.GetBackingTrack(tid)
	if err != nil {
		return echo.NewHTTPError(http.StatusNotFound, "track not found")
	}
	if !s.ownsTrack(c, t) {
		return echo.NewHTTPError(http.StatusForbidden, "not your track")
	}
	if t.Filename != "" {
		_ = os.Remove(filepath.Join(s.backingDir, t.Filename))
	}
	if err := s.st.DeleteBackingTrack(tid); err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}
	if rest, err := s.st.BackingTracks(id); err == nil && len(rest) == 0 {
		_ = s.st.SetBackingSync(id, "")
	}
	return c.NoContent(http.StatusNoContent)
}

// getBackingTrackAudio serves a track's audio file (Range-enabled for seeking).
func (s *Server) getBackingTrackAudio(c *echo.Context) error {
	tid, err := tidParam(c)
	if err != nil {
		return err
	}
	t, err := s.st.GetBackingTrack(tid)
	if err != nil || t.Filename == "" || !s.canSeeTrack(c, t) {
		return echo.NewHTTPError(http.StatusNotFound, "no backing track")
	}
	return serveFile(c, filepath.Join(s.backingDir, t.Filename))
}

// serveFile serves the file at an OS path. Echo v5's c.File resolves names
// against e.Filesystem (the working directory), so absolute paths outside it
// (backing dir, soundfonts, the collection root) would 404.
func serveFile(c *echo.Context, p string) error {
	return c.FileFS(filepath.Base(p), os.DirFS(filepath.Dir(p)))
}

// fileExists reports whether path names an existing regular file.
func fileExists(path string) bool {
	if path == "" {
		return false
	}
	fi, err := os.Stat(path)
	return err == nil && !fi.IsDir()
}

// midiPath is the per-song .mid under backingDir; "" when unconfigured.
func (s *Server) midiPath(id int64) string {
	if s.backingDir == "" {
		return ""
	}
	return filepath.Join(s.backingDir, strconv.FormatInt(id, 10)+".mid")
}

// uploadMidi stores an uploaded .mid as the song's MIDI backing (one per song).
func (s *Server) uploadMidi(c *echo.Context) error {
	id, err := idParam(c)
	if err != nil {
		return err
	}
	if s.backingDir == "" {
		return echo.NewHTTPError(http.StatusServiceUnavailable, "storage not configured")
	}
	if _, err := s.st.Get(id); err != nil {
		return echo.NewHTTPError(http.StatusNotFound, "song not found")
	}
	if err := saveUpload(c, s.midiPath(id)); err != nil {
		return err
	}
	return c.JSON(http.StatusOK, map[string]bool{"has_midi": true})
}

// resolveEngine picks the converter for a source file given the requested engine
// ("musescore"|"auto"|""). MuseScore is the only backend today; the param is kept
// so another generation backend can be slotted in later.
func (s *Server) resolveEngine(req, src string) string {
	_ = req
	_ = src
	if s.mscore != "" {
		return "musescore"
	}
	return ""
}

// generateMidi converts the song's source file to a .mid and stores it as the
// song's MIDI backing. Query params (default to the server config): engine =
// musescore|auto, humanizer = off|v1|v2.
func (s *Server) generateMidi(c *echo.Context) error {
	id, err := idParam(c)
	if err != nil {
		return err
	}
	row, err := s.st.Get(id)
	if err != nil {
		return echo.NewHTTPError(http.StatusNotFound, "song not found")
	}
	def := s.midiDefaults()
	humanReq := orStr(c.QueryParam("humanizer"), def.Humanizer)
	engine, herr := s.generateMidiFile(row, orStr(c.QueryParam("engine"), def.Engine), humanReq, false)
	if herr != nil {
		return herr
	}
	return c.JSON(http.StatusOK, map[string]any{"has_midi": true, "engine": engine, "humanizer": humanReq})
}

// generateMidiFile converts a song's source to its .mid (overwriting), then post-
// processes channels/humanization. Shared by the authenticated generate endpoint
// and the on-demand public path. Returns the engine used, or an HTTP error.
//
// Post-processing (best-effort; keep the raw file on any hiccup):
//  0. Sanitize: resync past MuseScore's occasional corrupt byte-bursts so the
//     duration and later strict-parse passes aren't thrown off.
//  1. SeparateChannels: move tracks that collide on one MIDI channel (e.g. two
//     percussion parts both on ch10) onto their own MIDI port so both sound and
//     show as independent mixer rows instead of masking each other.
//  2. Expressive: velocity + legato humanization (when enabled).
//
// Runs for one song are serialized (share pre-generation, public visitors and
// /midi/generate can overlap). onlyIfMissing makes a caller that queued behind
// another run reuse its output instead of regenerating. MuseScore writes to a
// temp file renamed into place, so a reader never sees a half-processed .mid.
func (s *Server) generateMidiFile(row store.Song, engineReq, humanReq string, onlyIfMissing bool) (string, *echo.HTTPError) {
	if s.root == "" || s.backingDir == "" {
		return "", echo.NewHTTPError(http.StatusServiceUnavailable, "server not configured for generation")
	}
	in := s.songPath(row.RelPath)
	if !fileExists(in) {
		return "", echo.NewHTTPError(http.StatusNotFound, "source file missing")
	}
	engine := s.resolveEngine(engineReq, in)
	if engine == "" {
		return "", echo.NewHTTPError(http.StatusNotImplemented, "no MIDI converter available for this file")
	}
	mu, _ := s.midiGen.LoadOrStore(row.ID, &sync.Mutex{})
	mu.(*sync.Mutex).Lock()
	defer mu.(*sync.Mutex).Unlock()
	final := s.midiPath(row.ID)
	if onlyIfMissing && fileExists(final) {
		return engine, nil
	}
	out := strings.TrimSuffix(final, ".mid") + ".gen.mid"
	defer func() { _ = os.Remove(out) }() // gone after the rename; cleans up on failure
	log.Printf("midi: generating id=%d %q via %s (humanizer=%s)", row.ID, in, engine, humanReq)
	start := time.Now()
	// MuseScore 4 is flaky (crashpad/Chromium init races can abort a run that
	// would otherwise succeed), so retry once before giving up.
	var genErr error
	for attempt := 1; attempt <= 2; attempt++ {
		_ = os.Remove(out)
		if genErr = runMscore(s.mscore, in, out); genErr == nil {
			break
		}
		log.Printf("midi: generate attempt %d/2 failed id=%d: %v", attempt, row.ID, genErr)
	}
	if genErr != nil {
		_ = os.Remove(out)
		log.Printf("midi: generate FAILED id=%d after %s: %v", row.ID, time.Since(start), genErr)
		return "", echo.NewHTTPError(http.StatusInternalServerError, "generation failed: "+genErr.Error())
	}
	if raw, err := os.ReadFile(out); err == nil { // #nosec G304 -- out is midiPath(id), a numeric-id path under backingDir
		// Repair MuseScore's occasional corrupt byte-bursts (e.g. a mangled
		// whammy-bend dive) FIRST: a desync there reads the tail as a giant delta
		// and balloons the duration (a 2:30 song showed as 194 min). The strict
		// parsers below bail on such a file, so run this before them.
		proc := midi.Sanitize(raw)
		proc = midi.SeparateChannels(proc)
		// MuseScore calibrates GP bend curves for a 12-semitone range but omits
		// the RPN — declare it so bends play at their real amplitude.
		proc = midi.EnsureBendRange(proc, 12)
		if lvl := humanLevel(humanReq); lvl > 0 {
			if h := midi.Expressive(proc, lvl); len(h) >= 14 && string(h[0:4]) == "MThd" {
				proc = h
			}
		}
		if len(proc) >= 14 && string(proc[0:4]) == "MThd" {
			_ = os.WriteFile(out, proc, 0o600) // #nosec G703 -- out is server-derived midiPath(id)
		}
	}
	if err := os.Rename(out, final); err != nil {
		return "", echo.NewHTTPError(http.StatusInternalServerError, "generation failed: "+err.Error())
	}
	log.Printf("midi: generated id=%d in %s", row.ID, time.Since(start))
	return engine, nil
}

// humanLevel maps a humanizer mode to a Humanize level: "off" -> 0, anything
// else (on; legacy v1/v2) -> 2 (velocity + legato).
func humanLevel(mode string) int {
	if mode == "off" || mode == "" {
		return 0
	}
	return 2
}

func orStr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// midiConfig holds the global default MIDI-generation settings.
type midiConfig struct {
	Engine    string `json:"engine"`    // auto|musescore
	Humanizer string `json:"humanizer"` // off|v1|v2
}

func (s *Server) midiCfgPath() string {
	if s.soundfontDir == "" {
		return ""
	}
	return filepath.Join(s.soundfontDir, "midi-config.json")
}

// midiDefaults reads the stored defaults, falling back to auto/v1.
func (s *Server) midiDefaults() midiConfig {
	cfg := midiConfig{Engine: "auto", Humanizer: "on"}
	if p := s.midiCfgPath(); p != "" {
		if b, err := os.ReadFile(p); err == nil { // #nosec G304 -- p is midiCfgPath(), a fixed filename under soundfontDir
			_ = json.Unmarshal(b, &cfg)
		}
	}
	if cfg.Engine == "" {
		cfg.Engine = "auto"
	}
	if cfg.Humanizer == "" {
		cfg.Humanizer = "on"
	}
	return cfg
}

// getConfig reports the MIDI defaults and which engines are available.
func (s *Server) getConfig(c *echo.Context) error {
	cfg := s.midiDefaults()
	return c.JSON(http.StatusOK, map[string]any{
		"engine":    cfg.Engine,
		"humanizer": cfg.Humanizer,
		"musescore": s.mscore != "",
	})
}

// postConfig sets the MIDI defaults (admin). Body: {engine, humanizer}.
func (s *Server) postConfig(c *echo.Context) error {
	var cfg midiConfig
	if err := c.Bind(&cfg); err != nil {
		return echo.NewHTTPError(http.StatusBadRequest, "invalid body")
	}
	switch cfg.Engine {
	case "auto", "musescore":
	default:
		cfg.Engine = "auto"
	}
	switch cfg.Humanizer {
	case "off", "on":
	default:
		cfg.Humanizer = "on"
	}
	p := s.midiCfgPath()
	if p == "" {
		return echo.NewHTTPError(http.StatusServiceUnavailable, "no soundfont dir configured")
	}
	b, _ := json.Marshal(cfg)
	if err := os.WriteFile(p, b, 0o600); err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}
	return c.NoContent(http.StatusNoContent)
}

// isMIDIFile reports whether path starts with the "MThd" SMF header.
func isMIDIFile(path string) bool {
	f, err := os.Open(path) // #nosec G304 -- path is a server-derived .mid path (midiPath/upload temp), never raw client input
	if err != nil {
		return false
	}
	defer f.Close()
	var h [4]byte
	n, _ := f.Read(h[:])
	return n == 4 && string(h[:]) == "MThd"
}

// runMscore converts in -> out with MuseScore. MuseScore 4 (offscreen) often
// writes the file correctly but then hangs on shutdown, so instead of waiting
// for the process to exit we poll the output: once it's a valid, size-stable
// MIDI we kill the process and succeed. Fails only if no valid file appears.
// mscoreNoise are boilerplate lines the MuseScore AppImage prints on every run
// (found-library listings, pipewire fallback, the locale switch notice). They
// aren't errors and drown the real signal, so we strip them from diagnostics.
var mscoreNoise = []string{
	"/lib/", "findlib:", "AppRun: Using fallback", "libpipewire",
	"Detected locale", "Qt depends on a UTF-8", "reconfigure your locale",
	"for more information", "character encoding",
}

func cleanMscoreLog(s string) string {
	var keep []string
	for _, ln := range strings.Split(s, "\n") {
		t := strings.TrimSpace(ln)
		if t == "" {
			continue
		}
		noise := false
		for _, n := range mscoreNoise {
			if strings.Contains(t, n) {
				noise = true
				break
			}
		}
		if !noise {
			keep = append(keep, t)
		}
	}
	return strings.Join(keep, "; ")
}

// mscoreLogNoise are ERROR lines MuseScore's own log file carries on every
// run in the container (no crashpad, no plugins.json, the generic exit code).
var mscoreLogNoise = []string{"CrashHandler::", "DiagnosticsModule::", "ExtensionsConfiguration::", "ConsoleApp::processConverter"}

var htmlTag = regexp.MustCompile(`<[^>]+>`)

// mscoreLogErrors returns the meaningful ERROR messages from the MuseScore log
// files under dir (its XDG_DATA_HOME for one run). The real cause of a failed
// conversion only lands there, never on stdout/stderr. Server paths are cut.
func mscoreLogErrors(dir string) string {
	files, _ := filepath.Glob(filepath.Join(dir, "MuseScore", "*", "logs", "*.log"))
	var keep []string
	for _, f := range files {
		b, err := os.ReadFile(f) // #nosec G304 -- f is globbed under our own temp dir
		if err != nil {
			continue
		}
		for _, ln := range strings.Split(string(b), "\n") {
			parts := strings.SplitN(ln, " | ", 5)
			if len(parts) < 5 || strings.TrimSpace(parts[1]) != "ERROR" {
				continue
			}
			noise := false
			for _, n := range mscoreLogNoise {
				if strings.HasPrefix(strings.TrimSpace(parts[3]), n) {
					noise = true
					break
				}
			}
			if noise {
				continue
			}
			msg := htmlTag.ReplaceAllString(parts[4], "")
			if i := strings.Index(msg, ", path: "); i >= 0 {
				msg = msg[:i]
			}
			keep = append(keep, strings.TrimSpace(msg))
		}
	}
	return strings.Join(keep, "; ")
}

func runMscore(bin, in, out string) error {
	// -f: without it MuseScore refuses a score it finds corrupted (e.g. a bar
	// holding 17/16 in 4/4) and exits 1320 with nothing on stdout/stderr.
	cmd := exec.Command(bin, "-f", "-o", out, in) // #nosec G204 -- no shell; bin is the trusted --mscore server config, in/out are server-derived paths
	// a private XDG_DATA_HOME gives this run its own MuseScore log file
	logDir, err := os.MkdirTemp("", "mscore-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(logDir) }()
	cmd.Env = append(os.Environ(), "XDG_DATA_HOME="+logDir)
	var logbuf bytes.Buffer // capture stdout+stderr for diagnosis
	cmd.Stdout = &logbuf
	cmd.Stderr = &logbuf
	tail := func() string {
		s := mscoreLogErrors(logDir)
		if s == "" {
			s = cleanMscoreLog(logbuf.String())
		}
		if s == "" {
			s = "no diagnostic output"
		}
		if len(s) > 800 {
			s = s[len(s)-800:]
		}
		return s
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} // own group, so we can
	if err := cmd.Start(); err != nil {                   //                  kill xvfb + mscore too
		return err
	}
	// buffered so the Wait goroutine never blocks; it always reaps the process.
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	// kill the whole group (sh wrapper + xvfb + mscore) when we return; the
	// goroutine above reaps it. Do NOT read `done` here (we may have already).
	defer func() {
		if cmd.Process != nil {
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		}
	}()

	deadline := time.After(90 * time.Second)
	tick := time.NewTicker(400 * time.Millisecond)
	defer tick.Stop()
	var lastSize int64 = -1
	for {
		select {
		case e := <-done: // exited on its own
			if isMIDIFile(out) {
				return nil
			}
			return fmt.Errorf("mscore exited (%v) without a MIDI: %s", e, tail())
		case <-deadline:
			if isMIDIFile(out) {
				return nil // wrote it, just hung at shutdown
			}
			if cmd.Process != nil {
				_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
			}
			e := <-done // let the output copiers finish before reading the log
			return fmt.Errorf("mscore timed out (%v): %s", e, tail())
		case <-tick.C:
			fi, err := os.Stat(out)
			if err != nil || fi.Size() < 8 {
				continue
			}
			if fi.Size() == lastSize && isMIDIFile(out) {
				return nil // file written + stable -> done (deferred kill stops the hang)
			}
			lastSize = fi.Size()
		}
	}
}

// getMidi serves the song's stored .mid bytes.
func (s *Server) getMidi(c *echo.Context) error {
	id, err := idParam(c)
	if err != nil {
		return err
	}
	if !fileExists(s.midiPath(id)) {
		return echo.NewHTTPError(http.StatusNotFound, "no midi")
	}
	return serveFile(c, s.midiPath(id))
}

// deleteMidi removes the song's MIDI backing.
func (s *Server) deleteMidi(c *echo.Context) error {
	id, err := idParam(c)
	if err != nil {
		return err
	}
	if p := s.midiPath(id); p != "" {
		_ = os.Remove(p)
	}
	return c.NoContent(http.StatusNoContent)
}

// --- soundfonts: a directory of .sf2/.sf3 files; one is the global default --- //

// validSoundfont reports whether path is a real soundfont (not missing, and not a
// tiny Git LFS pointer left in place of the binary — which would be served as
// garbage and fail to parse in the browser, "Expected riff got vers").
func validSoundfont(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && !fi.IsDir() && fi.Size() >= 1<<20 // real soundfonts are MBs
}

// listSoundfonts returns the available .sf2/.sf3/.dls filenames (sorted) in the
// dir — all three formats are parsed natively by the in-browser synth.
func (s *Server) listSoundfonts() []string {
	if s.soundfontDir == "" {
		return []string{}
	}
	out := []string{}
	ents, err := os.ReadDir(s.soundfontDir)
	if err != nil {
		return out
	}
	for _, e := range ents {
		if e.IsDir() {
			continue
		}
		ext := strings.ToLower(filepath.Ext(e.Name()))
		if ext == ".sf2" || ext == ".sf3" || ext == ".dls" {
			if validSoundfont(filepath.Join(s.soundfontDir, e.Name())) {
				out = append(out, e.Name())
			}
		}
	}
	sort.Strings(out)
	return out
}

func (s *Server) selPath() string {
	if s.backingDir == "" {
		return ""
	}
	return filepath.Join(s.backingDir, "soundfont.sel")
}

// selectedSoundfont is the chosen default filename, falling back to the first
// available one. "" when no soundfont is available.
func (s *Server) selectedSoundfont() string {
	list := s.listSoundfonts()
	if len(list) == 0 {
		return ""
	}
	if b, err := os.ReadFile(s.selPath()); err == nil {
		name := strings.TrimSpace(string(b))
		for _, f := range list {
			// a persisted default that has since been reclassified as specific
			// (override-only) no longer qualifies — fall through to a GM font.
			if f == name && s.kindOf(name, s.loadSfMeta()) == "gm" {
				return name
			}
		}
	}
	if gm := s.firstGMSoundfont(); gm != "" {
		return gm
	}
	return list[0]
}

// soundfontSizes maps each available soundfont to its size on disk, so the
// library can show what a visitor's browser will have to download.
func (s *Server) soundfontSizes() map[string]int64 {
	out := map[string]int64{}
	for _, f := range s.listSoundfonts() {
		if fi, err := os.Stat(filepath.Join(s.soundfontDir, f)); err == nil {
			out[f] = fi.Size()
		}
	}
	return out
}

// soundfontUsage reports how many saved mixes bind each font to a channel. The
// selected default is deliberately NOT folded in — the UI shows that separately,
// and conflating them would hide that a font is the default AND used as an
// override.
func (s *Server) soundfontUsage() map[string]int {
	u, err := s.st.SoundfontUsage()
	if err != nil {
		log.Printf("soundfont: usage count failed: %v", err)
		return map[string]int{}
	}
	return u
}

// soundfontList reports the available soundfonts + the selected default.
func (s *Server) soundfontList(c *echo.Context) error {
	return c.JSON(http.StatusOK, map[string]any{
		"files":    s.listSoundfonts(),
		"selected": s.selectedSoundfont(),
		"tags":     s.soundfontTags(),
		"kinds":    s.soundfontKinds(),
		"sizes":    s.soundfontSizes(),
		"used":     s.soundfontUsage(),
	})
}

// soundfontInfo: whether a usable soundfont is available + the selected name.
// Playback calls this on every play, so the usage count (a scan of every saved
// MIDI mix) is only computed when asked for with ?usage=1.
func (s *Server) soundfontInfo(c *echo.Context) error {
	sel := s.selectedSoundfont()
	out := map[string]any{
		"present":  sel != "",
		"selected": sel,
		"files":    s.listSoundfonts(),
		"tags":     s.soundfontTags(),
		"kinds":    s.soundfontKinds(),
		"sizes":    s.soundfontSizes(),
	}
	if c.QueryParam("usage") != "" {
		out["used"] = s.soundfontUsage()
	}
	return c.JSON(http.StatusOK, out)
}

// selectSoundfont sets the global default soundfont (admin only).
func (s *Server) selectSoundfont(c *echo.Context) error {
	var body struct {
		Name string `json:"name"`
	}
	if err := c.Bind(&body); err != nil {
		return echo.NewHTTPError(http.StatusBadRequest, "invalid body")
	}
	if !s.isListedSoundfont(body.Name) {
		return echo.NewHTTPError(http.StatusBadRequest, "unknown soundfont")
	}
	// only a full GM font may be the global default; subset fonts are override-only.
	if s.kindOf(body.Name, s.loadSfMeta()) != "gm" {
		return echo.NewHTTPError(http.StatusBadRequest, "this soundfont is a subset (override-only) and cannot be the default")
	}
	if s.selPath() == "" {
		return echo.NewHTTPError(http.StatusServiceUnavailable, "storage not configured")
	}
	if err := os.WriteFile(s.selPath(), []byte(body.Name), 0o600); err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}
	return c.JSON(http.StatusOK, map[string]string{"selected": body.Name})
}

// soundfontFile serves one soundfont by name (immutable, name-keyed cache). The
// name must be one of the listed files (no path traversal).
func (s *Server) soundfontFile(c *echo.Context) error { return s.serveSoundfont(c, c.Param("name")) }

// serveSoundfont serves a soundfont by name, but only if it is one of the listed
// files (guards against path traversal).
func (s *Server) serveSoundfont(c *echo.Context, name string) error {
	if !s.isListedSoundfont(name) {
		return echo.NewHTTPError(http.StatusNotFound, "no soundfont")
	}
	c.Response().Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	return serveFile(c, filepath.Join(s.soundfontDir, name))
}

// uploadSoundfont stores an uploaded .sf2/.sf3 into the soundfont dir (admin).
func (s *Server) uploadSoundfont(c *echo.Context) error {
	if s.soundfontDir == "" {
		return echo.NewHTTPError(http.StatusServiceUnavailable, "storage not configured")
	}
	fh, err := c.FormFile("file")
	if err != nil {
		return echo.NewHTTPError(http.StatusBadRequest, "missing file")
	}
	name := filepath.Base(fh.Filename) // strip any path
	ext := strings.ToLower(filepath.Ext(name))
	if ext != ".sf2" && ext != ".sf3" && ext != ".dls" {
		return echo.NewHTTPError(http.StatusBadRequest, "only .sf2/.sf3/.dls accepted")
	}
	dst := filepath.Join(s.soundfontDir, name)
	if err := saveUpload(c, dst); err != nil {
		return err
	}
	// Optionally compress .sf2 -> .sf3 (Ogg Vorbis samples; ~4-8x smaller, so the
	// browser fetches far less). The convert flag defaults on. Runs in the
	// BACKGROUND: the response returns immediately and the .sf2 is usable until
	// the .sf3 is ready; progress is surfaced via /api/soundfont/jobs.
	convert := c.FormValue("convert") != "0" && c.FormValue("convert") != "false"
	quality := vorbisQuality(c.FormValue("quality"))
	converting := false
	if convert && ext == ".sf2" && s.ffmpeg != "" {
		converting = true
		sf3 := strings.TrimSuffix(dst, ext) + ".sf3"
		job := s.sf3jobs.add(name)
		go func() {
			err := runSf2ToSf3(s.ffmpeg, dst, sf3, quality)
			if err != nil {
				log.Printf("soundfont: sf3 compression of %q failed, keeping .sf2: %v", name, err)
			} else {
				_ = os.Remove(dst) // keep only the compressed .sf3
				log.Printf("soundfont: compressed %q -> %q", name, filepath.Base(sf3))
			}
			s.sf3jobs.finish(job, err)
		}()
	}
	return c.JSON(http.StatusOK, map[string]any{
		"files": s.listSoundfonts(), "selected": s.selectedSoundfont(), "converting": converting,
	})
}

// soundfontJobs reports the background .sf2 -> .sf3 conversion jobs (admin).
func (s *Server) soundfontJobs(c *echo.Context) error {
	return c.JSON(http.StatusOK, map[string]any{"jobs": s.sf3jobs.list()})
}

// vorbisQuality parses a requested libvorbis quality, falling back to the
// default for anything absent or outside the -1..10 the encoder accepts.
func vorbisQuality(s string) float64 {
	q, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil || q < -1 || q > 10 {
		return soundfont.QualityDefault
	}
	return q
}

// runSf2ToSf3 compresses in (.sf2) to out (.sf3). It writes to a temp file and
// renames on success, so a crash mid-encode never leaves a truncated .sf3 that
// listSoundfonts would serve as garbage.
func runSf2ToSf3(ffmpeg, in, out string, quality float64) error {
	tmp := out + ".tmp"
	if err := soundfont.Convert(ffmpeg, in, tmp, quality); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if !validSoundfont(tmp) {
		_ = os.Remove(tmp)
		return fmt.Errorf("conversion produced no usable file")
	}
	return os.Rename(tmp, out)
}

// deleteSoundfont removes a soundfont by name (admin).
func (s *Server) deleteSoundfont(c *echo.Context) error {
	name := filepath.Base(c.Param("name"))
	if s.soundfontDir == "" {
		return echo.NewHTTPError(http.StatusServiceUnavailable, "storage not configured")
	}
	_ = os.Remove(filepath.Join(s.soundfontDir, name))
	return c.JSON(http.StatusOK, map[string]any{"files": s.listSoundfonts(), "selected": s.selectedSoundfont()})
}

// saveUpload streams the "file" multipart field to path (atomically via a temp
// file + rename so a failed/partial upload never replaces a good file).
func saveUpload(c *echo.Context, path string) error {
	fh, err := c.FormFile("file")
	if err != nil {
		return echo.NewHTTPError(http.StatusBadRequest, "missing file")
	}
	src, err := fh.Open()
	if err != nil {
		return echo.NewHTTPError(http.StatusBadRequest, err.Error())
	}
	defer src.Close()
	tmp := path + ".tmp"
	dst, err := os.Create(tmp) // #nosec G304 -- callers pass filepath.Join(dir, filepath.Base(name)); base strips traversal
	if err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}
	if _, err := io.Copy(dst, src); err != nil {
		dst.Close()
		_ = os.Remove(tmp)
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}
	dst.Close()
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}
	return nil
}

// maxJSONBody caps the opaque JSON documents the client stores verbatim (sync
// grid, mixer state, chord diagrams). The global BodyLimit is sized for
// soundfont uploads (gigabytes), which would otherwise let any writer push an
// arbitrarily large blob straight into a SQLite row.
const maxJSONBody = 1 << 20

// readJSONBody reads at most maxJSONBody bytes of request body and verifies it
// parses as JSON, returning the raw bytes for verbatim storage.
func readJSONBody(c *echo.Context) ([]byte, error) {
	body, err := io.ReadAll(io.LimitReader(c.Request().Body, maxJSONBody+1))
	if err != nil {
		return nil, echo.NewHTTPError(http.StatusBadRequest, "invalid body")
	}
	if len(body) > maxJSONBody {
		return nil, echo.NewHTTPError(http.StatusRequestEntityTooLarge, "body too large")
	}
	if !json.Valid(body) {
		return nil, echo.NewHTTPError(http.StatusBadRequest, "invalid json")
	}
	return body, nil
}

// postBackingSync stores the caller's sync data (offset, bpm, section markers)
// as their personal 'sync' overlay. The shared song default only changes when
// an admin promotes a user's version (postPrefDefault).
func (s *Server) postBackingSync(c *echo.Context) error {
	id, err := idParam(c)
	if err != nil {
		return err
	}
	body, err := readJSONBody(c)
	if err != nil {
		return err
	}
	if err := s.st.SetUserPref(identityFromCtx(c).owner(), id, "sync", string(body)); err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}
	return c.NoContent(http.StatusNoContent)
}

// prefKinds are the practice-state blobs a user may write via PUT /prefs.
// 'midi_mix' is deliberately absent: the mixer overlay has its own endpoint
// (POST /midi/mix -> user_midi_mix) but is still listable/promotable below.
// 'cues' (sound cues pinned on the bar grid) is personal only: it has no
// shared song default, so it cannot be promoted.
var prefKinds = map[string]bool{"sync": true, "transpose": true, "backing": true, "note": true, "cues": true}

// getMyPrefs returns the caller's per-user overlays for a song, keyed by kind.
func (s *Server) getMyPrefs(c *echo.Context) error {
	id, err := idParam(c)
	if err != nil {
		return err
	}
	prefs, err := s.st.UserPrefs(identityFromCtx(c).owner(), id)
	if err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}
	out := map[string]json.RawMessage{}
	for k, v := range prefs {
		out[k] = json.RawMessage(v)
	}
	if um, ok, _ := s.st.UserMidiMix(identityFromCtx(c).owner(), id); ok {
		out["midi_mix"] = json.RawMessage(um)
	}
	return c.JSON(http.StatusOK, out)
}

// putMyPref stores one of the caller's overlays. Body: the kind's JSON blob.
func (s *Server) putMyPref(c *echo.Context) error {
	id, err := idParam(c)
	if err != nil {
		return err
	}
	kind := c.Param("kind")
	if !prefKinds[kind] {
		return echo.NewHTTPError(http.StatusBadRequest, "unknown pref kind")
	}
	body, err := readJSONBody(c)
	if err != nil {
		return err
	}
	if err := s.st.SetUserPref(identityFromCtx(c).owner(), id, kind, string(body)); err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}
	return c.NoContent(http.StatusNoContent)
}

// deleteMyPref drops one of the caller's overlays (back to the song default).
func (s *Server) deleteMyPref(c *echo.Context) error {
	id, err := idParam(c)
	if err != nil {
		return err
	}
	kind := c.Param("kind")
	if kind == "midi_mix" {
		if err := s.st.SetUserMidiMix(identityFromCtx(c).owner(), id, ""); err != nil {
			return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
		}
		return c.NoContent(http.StatusNoContent)
	}
	if !prefKinds[kind] {
		return echo.NewHTTPError(http.StatusBadRequest, "unknown pref kind")
	}
	if err := s.st.SetUserPref(identityFromCtx(c).owner(), id, kind, ""); err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}
	return c.NoContent(http.StatusNoContent)
}

// getAllPrefs (admin) lists every user's version of one kind for a song, so
// the admin can compare and promote one as the shared default.
func (s *Server) getAllPrefs(c *echo.Context) error {
	if !s.auth.canAdmin(identityFromCtx(c).Role) {
		return echo.NewHTTPError(http.StatusForbidden, "admin access required")
	}
	id, err := idParam(c)
	if err != nil {
		return err
	}
	kind := c.Param("kind")
	if !prefKinds[kind] && kind != "midi_mix" {
		return echo.NewHTTPError(http.StatusBadRequest, "unknown pref kind")
	}
	vs, err := s.st.AllUserPrefs(id, kind)
	if err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}
	if vs == nil {
		vs = []store.UserPrefVersion{}
	}
	// also expose the current shared default for comparison
	row, err := s.st.Get(id)
	if err != nil {
		return echo.NewHTTPError(http.StatusNotFound, "song not found")
	}
	var def any
	switch kind {
	case "sync":
		if row.BackingSync != "" {
			def = json.RawMessage(row.BackingSync)
		}
	case "transpose":
		def = map[string]int{"transpose": row.Transpose}
	case "note":
		def = map[string]string{"note": row.Note}
	case "midi_mix":
		if row.MidiMix != "" {
			def = json.RawMessage(row.MidiMix)
		}
	case "backing":
		tracks, _ := s.st.BackingTracks(id)
		def = tracks
	}
	return c.JSON(http.StatusOK, map[string]any{"kind": kind, "default": def, "versions": vs})
}

// postPrefDefault (admin, enforced by the route table) promotes one user's
// overlay to the shared song default. Body: {"user": "name"}.
func (s *Server) postPrefDefault(c *echo.Context) error {
	id, err := idParam(c)
	if err != nil {
		return err
	}
	kind := c.Param("kind")
	var body struct {
		User string `json:"user"`
	}
	if err := c.Bind(&body); err != nil || body.User == "" {
		return echo.NewHTTPError(http.StatusBadRequest, "invalid body (need user)")
	}
	if err := s.promoteKind(id, body.User, kind); err != nil {
		return err
	}
	return c.JSON(http.StatusOK, map[string]any{"id": id, "kind": kind, "from_user": body.User})
}

// errNoPrefVersion marks "that user saved nothing for this kind".
var errNoPrefVersion = echo.NewHTTPError(http.StatusNotFound, "that user has no saved version of this kind")

// promoteKind copies one user's overlay of `kind` into the shared song
// default. Returns an *echo.HTTPError on failure.
func (s *Server) promoteKind(id int64, user, kind string) error {
	var raw string
	var ok bool
	var err error
	if kind == "midi_mix" {
		raw, ok, err = s.st.UserMidiMix(user, id)
	} else if prefKinds[kind] {
		raw, ok, err = s.st.UserPref(user, id, kind)
	} else {
		return echo.NewHTTPError(http.StatusBadRequest, "unknown pref kind")
	}
	if err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}
	if !ok {
		return errNoPrefVersion
	}
	switch kind {
	case "cues":
		return echo.NewHTTPError(http.StatusBadRequest, "cues have no shared default")
	case "midi_mix":
		err = s.st.SetMidiMix(id, stripPersonalMix(raw))
	case "sync":
		err = s.st.SetBackingSync(id, raw)
	case "transpose":
		var t struct {
			Transpose int `json:"transpose"`
		}
		if json.Unmarshal([]byte(raw), &t) != nil {
			return echo.NewHTTPError(http.StatusInternalServerError, "corrupt transpose pref")
		}
		err = s.st.SetTranspose(id, t.Transpose)
	case "note":
		var n struct {
			Note string `json:"note"`
		}
		if json.Unmarshal([]byte(raw), &n) != nil {
			return echo.NewHTTPError(http.StatusInternalServerError, "corrupt note pref")
		}
		err = s.st.SetSongNote(id, n.Note)
	case "backing":
		var ov backingOverlay
		if json.Unmarshal([]byte(raw), &ov) != nil {
			return echo.NewHTTPError(http.StatusInternalServerError, "corrupt backing pref")
		}
		for key, o := range ov {
			tid, perr := strconv.ParseInt(key, 10, 64)
			if perr != nil {
				continue
			}
			cur, gerr := s.st.GetBackingTrack(tid)
			if gerr != nil || cur.SongID != id {
				continue // track gone or foreign — skip, don't fail the promote
			}
			// volume / muted / solo stay personal, even on a promote: only the
			// sync offset is library structure.
			if o.Offset == nil {
				continue
			}
			if uerr := s.st.SetBackingTrackOffset(tid, *o.Offset); uerr != nil {
				return echo.NewHTTPError(http.StatusInternalServerError, uerr.Error())
			}
		}
	}
	if err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}
	return nil
}

// stripPersonalMix drops the per-channel volume / mute / solo keys from a MIDI
// mixer blob before it becomes the shared song default: the sound design
// (patches, pedals, pan, octave, order, master fx) is the admin's to share,
// the levels stay each listener's own.
func stripPersonalMix(raw string) string {
	var mix map[string]json.RawMessage
	if json.Unmarshal([]byte(raw), &mix) != nil {
		return raw
	}
	var ch map[string]map[string]json.RawMessage
	if len(mix["ch"]) == 0 || json.Unmarshal(mix["ch"], &ch) != nil {
		return raw
	}
	for _, c := range ch {
		delete(c, "v")
		delete(c, "m")
		delete(c, "s")
	}
	b, err := json.Marshal(ch)
	if err != nil {
		return raw
	}
	mix["ch"] = b
	out, err := json.Marshal(mix)
	if err != nil {
		return raw
	}
	return string(out)
}

// --- "promote my setup as default" request workflow ------------------------ //
// A non-admin saves their overlays, then requests promotion. An admin previews
// the song WITH the requester's setup (GET /songs/:id?as=<user>, admin-only)
// and accepts (promotes every playback kind the user saved) or rejects.

// postPrefRequest (any authenticated user) files/refreshes the caller's request.
func (s *Server) postPrefRequest(c *echo.Context) error {
	id, err := idParam(c)
	if err != nil {
		return err
	}
	owner := identityFromCtx(c).owner()
	// only meaningful when the caller actually saved something
	prefs, err := s.st.UserPrefs(owner, id)
	if err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}
	_, hasMix, _ := s.st.UserMidiMix(owner, id)
	if len(prefs) == 0 && !hasMix {
		return echo.NewHTTPError(http.StatusBadRequest, "you have no saved setup on this song yet")
	}
	if err := s.st.UpsertPrefRequest(id, owner); err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}
	return c.NoContent(http.StatusNoContent)
}

// deletePrefRequest cancels the caller's own pending request.
func (s *Server) deletePrefRequest(c *echo.Context) error {
	id, err := idParam(c)
	if err != nil {
		return err
	}
	if err := s.st.DeletePrefRequest(id, identityFromCtx(c).owner()); err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}
	return c.NoContent(http.StatusNoContent)
}

// getPrefRequests (admin) lists every pending promotion request.
func (s *Server) getPrefRequests(c *echo.Context) error {
	if !s.auth.canAdmin(identityFromCtx(c).Role) {
		return echo.NewHTTPError(http.StatusForbidden, "admin access required")
	}
	rs, err := s.st.ListPrefRequests()
	if err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}
	if rs == nil {
		rs = []store.PrefRequest{}
	}
	return c.JSON(http.StatusOK, map[string]any{"requests": rs})
}

// promoteSetupKinds are the playback kinds an accepted request promotes.
// The private note is deliberately excluded — it stays personal.
var promoteSetupKinds = []string{"midi_mix", "sync", "backing", "transpose"}

// postAcceptPrefRequest (admin, route table) promotes every playback overlay
// the requester saved, then clears the request. Body: {"song_id": n, "user": s}.
func (s *Server) postAcceptPrefRequest(c *echo.Context) error {
	var body struct {
		SongID int64  `json:"song_id"`
		User   string `json:"user"`
	}
	if err := c.Bind(&body); err != nil || body.User == "" || body.SongID == 0 {
		return echo.NewHTTPError(http.StatusBadRequest, "invalid body (need song_id + user)")
	}
	promoted := []string{}
	for _, kind := range promoteSetupKinds {
		err := s.promoteKind(body.SongID, body.User, kind)
		if err == errNoPrefVersion {
			continue // the user never overrode this kind — nothing to promote
		}
		if err != nil {
			return err
		}
		promoted = append(promoted, kind)
	}
	if len(promoted) == 0 {
		return echo.NewHTTPError(http.StatusNotFound, "that user has no saved setup on this song")
	}
	if err := s.st.DeletePrefRequest(body.SongID, body.User); err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}
	return c.JSON(http.StatusOK, map[string]any{"song_id": body.SongID, "from_user": body.User, "promoted": promoted})
}

// postRejectPrefRequest (admin, route table) drops a request without promoting.
func (s *Server) postRejectPrefRequest(c *echo.Context) error {
	var body struct {
		SongID int64  `json:"song_id"`
		User   string `json:"user"`
	}
	if err := c.Bind(&body); err != nil || body.User == "" || body.SongID == 0 {
		return echo.NewHTTPError(http.StatusBadRequest, "invalid body (need song_id + user)")
	}
	if err := s.st.DeletePrefRequest(body.SongID, body.User); err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}
	return c.NoContent(http.StatusNoContent)
}

// postPublishSong (admin, route table) makes an in-progress song setup live in
// one shot: every draft backing track of the song becomes visible to everyone,
// and the caller's own playback overlays (mix, sync, stem offsets, transpose)
// become the shared defaults. Levels — MIDI and stem volume / mute / solo — stay
// personal even here. Other users' personal overrides are left alone.
func (s *Server) postPublishSong(c *echo.Context) error {
	id, err := idParam(c)
	if err != nil {
		return err
	}
	if _, gerr := s.st.Get(id); gerr != nil {
		return echo.NewHTTPError(http.StatusNotFound, "song not found")
	}
	n, err := s.st.PublishBackingTracks(id)
	if err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}
	promoted := []string{}
	for _, kind := range promoteSetupKinds {
		perr := s.promoteKind(id, identityFromCtx(c).owner(), kind)
		if perr == errNoPrefVersion {
			continue // nothing of this kind saved — leave the current default
		}
		if perr != nil {
			return perr
		}
		promoted = append(promoted, kind)
	}
	return c.JSON(http.StatusOK, map[string]any{"published_tracks": n, "promoted": promoted})
}

// postMidiMix stores the per-song MIDI mixer state (master + per-channel) as JSON.
func (s *Server) postMidiMix(c *echo.Context) error {
	id, err := idParam(c)
	if err != nil {
		return err
	}
	body, err := readJSONBody(c)
	if err != nil {
		return err
	}
	// Per-user mix: each caller persists their own override (admins included);
	// the shared song.midi_mix stays as the fallback default.
	if err := s.st.SetUserMidiMix(identityFromCtx(c).owner(), id, string(body)); err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}
	return c.NoContent(http.StatusNoContent)
}

// postNote sets the song's markdown note. Body: {"note": string}.
func (s *Server) postNote(c *echo.Context) error {
	id, err := idParam(c)
	if err != nil {
		return err
	}
	raw, err := readJSONBody(c)
	if err != nil {
		return err
	}
	var body struct {
		Note string `json:"note"`
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		return echo.NewHTTPError(http.StatusBadRequest, "invalid body")
	}
	if err := s.st.SetSongNote(id, body.Note); err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}
	return c.JSON(http.StatusOK, map[string]any{"id": id, "note": body.Note})
}

// putSongTags replaces the caller's personal tag set on a song (other users'
// tags are separate and untouched). Body: {"tags": [string]}. Tags are
// normalised (trimmed, deduped) before storage; more than 16 after
// normalisation is rejected rather than silently truncated.
func (s *Server) putSongTags(c *echo.Context) error {
	id, err := idParam(c)
	if err != nil {
		return err
	}
	var body struct {
		Tags []string `json:"tags"`
	}
	if err := c.Bind(&body); err != nil {
		return echo.NewHTTPError(http.StatusBadRequest, "invalid body")
	}
	tags := normTagsMax(body.Tags, 0)
	if len(tags) > 16 {
		return echo.NewHTTPError(http.StatusBadRequest, "too many tags (max 16)")
	}
	owner := identityFromCtx(c).owner()
	final, err := s.st.SetTags(id, tags, owner)
	if err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}
	if final == nil {
		final = []string{}
	}
	tagsBy, err := s.st.TagsBy(id, owner)
	if err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}
	return c.JSON(http.StatusOK, map[string]any{"id": id, "tags": final, "tags_by": tagsBy})
}

// postTranspose sets the display transposition. Body: {"semitones": int}.
func (s *Server) postTranspose(c *echo.Context) error {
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
	// Personal overlay: transpose is how YOU practice the song; the shared
	// default only changes when an admin promotes someone's version.
	j := fmt.Sprintf(`{"transpose":%d}`, body.Semitones)
	if err := s.st.SetUserPref(identityFromCtx(c).owner(), id, "transpose", j); err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}
	return c.JSON(http.StatusOK, map[string]any{"id": id, "transpose": body.Semitones})
}

// putChordOverride sets a custom fingering for a chord in a song. Body:
// {"frets": [..|null], "base_fret": n}.
func (s *Server) putChordOverride(c *echo.Context) error {
	id, err := idParam(c)
	if err != nil {
		return err
	}
	name := c.Param("name")
	body, err := readJSONBody(c)
	if err != nil {
		return err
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
func (s *Server) deleteChordOverride(c *echo.Context) error {
	id, err := idParam(c)
	if err != nil {
		return err
	}
	if err := s.st.DeleteChordOverride(id, c.Param("name")); err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}
	return c.NoContent(http.StatusNoContent)
}

// postClearCache drops all cached song and tab JSON so songs are re-parsed with the
// current converter on next view (no full reindex needed).
func (s *Server) postClearCache(c *echo.Context) error {
	if err := s.st.ClearCaches(); err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}
	s.tabs.Clear()
	return c.JSON(http.StatusOK, map[string]any{"status": "cleared"})
}

// uploadSong stores an uploaded score (.gp/.gpx/.gp5) under <root>/_uploads,
// indexes it, and returns the new song id so the SPA can open it.
func (s *Server) uploadSong(c *echo.Context) error {
	if s.root == "" {
		return echo.NewHTTPError(http.StatusServiceUnavailable, "server started without --root")
	}
	fh, err := c.FormFile("file")
	if err != nil {
		return echo.NewHTTPError(http.StatusBadRequest, "missing file")
	}
	name := filepath.Base(fh.Filename)
	if name == "" || name == "." || !index.Supported(name) {
		return echo.NewHTTPError(http.StatusBadRequest, "unsupported file type")
	}
	// uploads live on writable storage (uploadsDir) when the collection root is
	// read-only; either way they're indexed under the _uploads/ rel prefix.
	dir := filepath.Join(s.root, "_uploads")
	if s.uploadsDir != "" {
		dir = s.uploadsDir
	}
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}
	dst := filepath.Join(dir, name)
	if err := saveUpload(c, dst); err != nil {
		return err
	}
	id, err := index.IndexFile(s.st, index.UploadsPrefix+name, dst)
	if err != nil {
		_ = os.Remove(dst)
		return echo.NewHTTPError(http.StatusUnprocessableEntity, "cannot parse file: "+err.Error())
	}
	s.tabs.Delete(id)
	_ = s.st.AddNews(time.Now().Unix(), identityFromCtx(c).owner(), store.NewsSong, id, id, name)
	return c.JSON(http.StatusOK, map[string]any{"id": id})
}

// postRecacheSong drops one song's cached song and tab JSON so it's re-parsed on the next view
// (e.g. to pick up converter changes without a full reindex).
func (s *Server) postRecacheSong(c *echo.Context) error {
	id, err := idParam(c)
	if err != nil {
		return err
	}
	if err := s.st.ClearCache(id); err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}
	s.tabs.Delete(id)
	return c.NoContent(http.StatusNoContent)
}

// postStar toggles the worked-on flag for a song. Body: {"starred": bool}.
func (s *Server) postStar(c *echo.Context) error {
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
	if err := s.st.SetStar(identityFromCtx(c).owner(), id, body.Starred); err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}
	return c.JSON(http.StatusOK, map[string]any{"id": id, "starred": body.Starred})
}

// getAnnotations returns all per-bar annotations for a song.
func (s *Server) getAnnotations(c *echo.Context) error {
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
func (s *Server) putAnnotation(c *echo.Context) error {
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
func (s *Server) deleteAnnotation(c *echo.Context) error {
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
func (s *Server) getFacets(c *echo.Context) error {
	f, err := s.st.Facets(identityFromCtx(c).owner())
	if err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}
	return c.JSON(http.StatusOK, f)
}

// postReindex starts a background reindex of the collection root.
func (s *Server) postReindex(c *echo.Context) error {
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
			Root:       s.root,
			UploadsDir: s.uploadsDir,
			Workers:    8,
			Full:       full,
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
func (s *Server) getReindexStatus(c *echo.Context) error {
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
func idParam(c *echo.Context) (int64, error) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		return 0, echo.NewHTTPError(http.StatusBadRequest, "invalid id")
	}
	return id, nil
}

func tidParam(c *echo.Context) (int64, error) {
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
