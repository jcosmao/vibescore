package api

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/labstack/echo/v5"
)

// Soundfont metadata sidecar: user tags per file, searchable in the per-track
// instrument picker (fuzzy search matches "font tags preset"), plus an optional
// kind override. Lives next to the fonts as <soundfontDir>/soundfont.meta.json:
//
//	{ "<filename>": { "tags": ["clean", "guitar"], "kind": "specific" } }
//
// kind classifies a font: "gm" = a full General-MIDI set (eligible as the global
// default); "specific" = a subset (a few instruments / a voice) usable only as a
// per-channel override, never the default. Empty = auto-detect from the preset
// coverage. A stored value forces the classification.
type sfMeta struct {
	Tags []string `json:"tags,omitempty"`
	Kind string   `json:"kind,omitempty"` // "", "gm", "specific"
}

// gmProgramThreshold: a font covering at least this many distinct melodic
// programs is auto-classified "gm" (a full GM bank has 128). Guitar/vocal subset
// fonts carry only a handful, so they fall under it and read as "specific".
const gmProgramThreshold = 24

// autoKind cache: parsing a font's presets is cheap but not free, so remember the
// result per file, invalidated on mtime change.
var (
	sfKindMu    sync.Mutex
	sfKindCache = map[string]struct {
		mtime int64
		kind  string
	}{}
)

func (s *Server) sfMetaPath() string { return filepath.Join(s.soundfontDir, "soundfont.meta.json") }

func (s *Server) loadSfMeta() map[string]sfMeta {
	out := map[string]sfMeta{}
	if s.soundfontDir == "" {
		return out
	}
	b, err := os.ReadFile(s.sfMetaPath()) // #nosec G304 -- fixed path in the soundfont dir
	if err != nil {
		return out
	}
	_ = json.Unmarshal(b, &out)
	return out
}

func (s *Server) saveSfMeta(m map[string]sfMeta) error {
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(s.sfMetaPath(), b, 0o600)
}

// soundfontTags returns the tags of the LISTED files only (stale sidecar
// entries for deleted fonts are ignored, not served).
func (s *Server) soundfontTags() map[string][]string {
	m := s.loadSfMeta()
	out := map[string][]string{}
	for _, f := range s.listSoundfonts() {
		if e, ok := m[f]; ok && len(e.Tags) > 0 {
			out[f] = e.Tags
		}
	}
	return out
}

// autoKind classifies a font by its melodic-program coverage (cached by mtime).
// Returns "gm" for a broad set, "specific" for a subset. A parse failure defaults
// to "gm" so a broken read never silently blocks a font from being the default.
func (s *Server) autoKind(name string) string {
	path := filepath.Join(s.soundfontDir, name)
	fi, err := os.Stat(path) // #nosec G304 G703 -- callers pass a listed soundfont name (validated), never raw input
	if err != nil {
		return "gm"
	}
	sfKindMu.Lock()
	if c, ok := sfKindCache[name]; ok && c.mtime == fi.ModTime().UnixNano() {
		sfKindMu.Unlock()
		return c.kind
	}
	sfKindMu.Unlock()

	kind := "gm"
	if presets, err := parseSoundfontPresets(path); err == nil {
		progs := map[int]bool{}
		for _, p := range presets {
			if !p.Drum {
				progs[p.Program] = true
			}
		}
		if len(progs) < gmProgramThreshold {
			kind = "specific"
		}
	}
	sfKindMu.Lock()
	sfKindCache[name] = struct {
		mtime int64
		kind  string
	}{fi.ModTime().UnixNano(), kind}
	sfKindMu.Unlock()
	return kind
}

// kindOf returns the effective kind of a font: the sidecar override if set, else
// the auto-detected kind.
func (s *Server) kindOf(name string, m map[string]sfMeta) string {
	if e, ok := m[name]; ok && e.Kind != "" {
		return e.Kind
	}
	return s.autoKind(name)
}

// soundfontKinds returns the effective kind ("gm" | "specific") of every listed
// font, for the config UI and the default-selection guard.
func (s *Server) soundfontKinds() map[string]string {
	m := s.loadSfMeta()
	out := map[string]string{}
	for _, f := range s.listSoundfonts() {
		out[f] = s.kindOf(f, m)
	}
	return out
}

// firstGMSoundfont returns the first listed font classified "gm" ("" if none),
// used to fall back when the persisted default is a specific (override-only) font.
func (s *Server) firstGMSoundfont() string {
	m := s.loadSfMeta()
	for _, f := range s.listSoundfonts() {
		if s.kindOf(f, m) == "gm" {
			return f
		}
	}
	return ""
}

// setSoundfontKind stores a font's kind override ("gm" | "specific"); "" or "auto"
// clears it back to auto-detection.
func (s *Server) setSoundfontKind(c *echo.Context) error {
	var body struct {
		Name string `json:"name"`
		Kind string `json:"kind"`
	}
	if err := c.Bind(&body); err != nil {
		return echo.NewHTTPError(http.StatusBadRequest, "invalid body")
	}
	if !s.isListedSoundfont(body.Name) {
		return echo.NewHTTPError(http.StatusBadRequest, "unknown soundfont")
	}
	switch body.Kind {
	case "", "auto", "gm", "specific": // ok
	default:
		return echo.NewHTTPError(http.StatusBadRequest, "invalid kind")
	}
	m := s.loadSfMeta()
	e := m[body.Name]
	if body.Kind == "" || body.Kind == "auto" {
		e.Kind = ""
	} else {
		e.Kind = body.Kind
	}
	if len(e.Tags) == 0 && e.Kind == "" {
		delete(m, body.Name)
	} else {
		m[body.Name] = e
	}
	if err := s.saveSfMeta(m); err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}
	return c.JSON(http.StatusOK, map[string]any{"kinds": s.soundfontKinds()})
}

// normTags cleans a tag list: trimmed, deduplicated (case-insensitive), capped
// in count and length so the sidecar can't grow silly.
func normTags(tags []string) []string {
	return normTagsMax(tags, 16)
}

// normTagsMax is normTags with an explicit cap; max <= 0 means unlimited.
func normTagsMax(tags []string, max int) []string {
	out := []string{}
	seen := map[string]bool{}
	for _, t := range tags {
		t = strings.TrimSpace(t)
		if t == "" || len(t) > 24 {
			continue
		}
		k := strings.ToLower(t)
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, t)
		if max > 0 && len(out) >= max {
			break
		}
	}
	return out
}

// setSoundfontTags stores the tag list of one font (empty list clears it).
func (s *Server) setSoundfontTags(c *echo.Context) error {
	var body struct {
		Name string   `json:"name"`
		Tags []string `json:"tags"`
	}
	if err := c.Bind(&body); err != nil {
		return echo.NewHTTPError(http.StatusBadRequest, "invalid body")
	}
	if !s.isListedSoundfont(body.Name) {
		return echo.NewHTTPError(http.StatusBadRequest, "unknown soundfont")
	}
	m := s.loadSfMeta()
	tags := normTags(body.Tags)
	e := m[body.Name]
	e.Tags = tags // preserve any kind override on the same entry
	if len(e.Tags) == 0 && e.Kind == "" {
		delete(m, body.Name)
	} else {
		m[body.Name] = e
	}
	if err := s.saveSfMeta(m); err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}
	return c.JSON(http.StatusOK, map[string]any{"tags": s.soundfontTags()})
}

// renameSoundfont renames a font file (same extension enforced; "to" may omit
// it). The tag sidecar entry and the default-font selection follow the rename.
// NOTE: per-song cross-font patches reference fonts BY NAME and keep the old
// one — those channels fall back to the main font until re-picked.
func (s *Server) renameSoundfont(c *echo.Context) error {
	var body struct {
		From string `json:"from"`
		To   string `json:"to"`
	}
	if err := c.Bind(&body); err != nil {
		return echo.NewHTTPError(http.StatusBadRequest, "invalid body")
	}
	if !s.isListedSoundfont(body.From) {
		return echo.NewHTTPError(http.StatusBadRequest, "unknown soundfont")
	}
	ext := strings.ToLower(filepath.Ext(body.From))
	to := filepath.Base(strings.TrimSpace(body.To)) // strip any path
	if to == "" || to == "." || strings.HasPrefix(to, ".") {
		return echo.NewHTTPError(http.StatusBadRequest, "invalid name")
	}
	if strings.ToLower(filepath.Ext(to)) != ext {
		to += ext // extension omitted (or changed): keep the original one
	}
	if to == body.From {
		return c.JSON(http.StatusOK, map[string]any{"files": s.listSoundfonts(), "selected": s.selectedSoundfont(), "tags": s.soundfontTags()})
	}
	dst := filepath.Join(s.soundfontDir, to)
	if _, err := os.Stat(dst); err == nil {
		return echo.NewHTTPError(http.StatusConflict, "a soundfont with that name already exists")
	}
	if err := os.Rename(filepath.Join(s.soundfontDir, body.From), dst); err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}
	// move the sidecar entry + follow the default selection
	m := s.loadSfMeta()
	if e, ok := m[body.From]; ok {
		delete(m, body.From)
		m[to] = e
		_ = s.saveSfMeta(m)
	}
	if p := s.selPath(); p != "" {
		if b, err := os.ReadFile(p); err == nil && strings.TrimSpace(string(b)) == body.From { // #nosec G304 -- fixed path
			_ = os.WriteFile(p, []byte(to), 0o600)
		}
	}
	return c.JSON(http.StatusOK, map[string]any{"files": s.listSoundfonts(), "selected": s.selectedSoundfont(), "tags": s.soundfontTags()})
}

// isListedSoundfont reports whether name is one of the served font files.
func (s *Server) isListedSoundfont(name string) bool {
	for _, f := range s.listSoundfonts() {
		if f == name {
			return true
		}
	}
	return false
}
