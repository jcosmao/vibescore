package api

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/labstack/echo/v4"
)

// Soundfont metadata sidecar: user tags per file, searchable in the per-track
// instrument picker (fuzzy search matches "font tags preset"). Lives next to
// the fonts as <soundfontDir>/soundfont.meta.json:
//
//	{ "<filename>": { "tags": ["clean", "guitar"] } }
type sfMeta struct {
	Tags []string `json:"tags,omitempty"`
}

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

// normTags cleans a tag list: trimmed, deduplicated (case-insensitive), capped
// in count and length so the sidecar can't grow silly.
func normTags(tags []string) []string {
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
		if len(out) >= 16 {
			break
		}
	}
	return out
}

// setSoundfontTags stores the tag list of one font (empty list clears it).
func (s *Server) setSoundfontTags(c echo.Context) error {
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
	if len(tags) == 0 {
		delete(m, body.Name)
	} else {
		m[body.Name] = sfMeta{Tags: tags}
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
func (s *Server) renameSoundfont(c echo.Context) error {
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
