package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/labstack/echo/v5"
)

// Global channel presets: a named bundle of instrument + effects (cross-font
// patch or GM program, pedalboard, sends, brightness/decay) reusable on any
// song's mixer row. The server stores them opaquely — the payload schema is
// owned by the client — in <soundfontDir>/channel-presets.json.
type chPreset struct {
	ID      string          `json:"id"`
	Name    string          `json:"name"`
	Data    json.RawMessage `json:"data"`
	Updated time.Time       `json:"updated"`
}

func (s *Server) chPresetPath() string { return filepath.Join(s.soundfontDir, "channel-presets.json") }

func (s *Server) loadChPresets() []chPreset {
	out := []chPreset{}
	if s.soundfontDir == "" {
		return out
	}
	b, err := os.ReadFile(s.chPresetPath()) // #nosec G304 -- fixed path in the soundfont dir
	if err != nil {
		return out
	}
	_ = json.Unmarshal(b, &out)
	return out
}

func (s *Server) saveChPresets(list []chPreset) error {
	sort.Slice(list, func(i, j int) bool { return strings.ToLower(list[i].Name) < strings.ToLower(list[j].Name) })
	b, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(s.chPresetPath(), b, 0o600)
}

func (s *Server) listChannelPresets(c *echo.Context) error {
	return c.JSON(http.StatusOK, map[string]any{"presets": s.loadChPresets()})
}

// saveChannelPreset upserts one preset: with a known id it updates in place,
// otherwise it creates a new entry.
func (s *Server) saveChannelPreset(c *echo.Context) error {
	if s.soundfontDir == "" {
		return echo.NewHTTPError(http.StatusServiceUnavailable, "storage not configured")
	}
	var body struct {
		ID   string          `json:"id"`
		Name string          `json:"name"`
		Data json.RawMessage `json:"data"`
	}
	if err := c.Bind(&body); err != nil {
		return echo.NewHTTPError(http.StatusBadRequest, "invalid body")
	}
	name := strings.TrimSpace(body.Name)
	if name == "" || len(name) > 60 {
		return echo.NewHTTPError(http.StatusBadRequest, "preset name required (max 60 chars)")
	}
	if len(body.Data) == 0 || len(body.Data) > 8<<10 {
		return echo.NewHTTPError(http.StatusBadRequest, "preset data missing or too large")
	}
	list := s.loadChPresets()
	updated := false
	for i := range list {
		if list[i].ID == body.ID {
			list[i].Name = name
			list[i].Data = body.Data
			list[i].Updated = time.Now()
			updated = true
			break
		}
	}
	if !updated {
		if len(list) >= 200 {
			return echo.NewHTTPError(http.StatusBadRequest, "too many presets")
		}
		list = append(list, chPreset{
			ID:      fmt.Sprintf("p%d", time.Now().UnixNano()),
			Name:    name,
			Data:    body.Data,
			Updated: time.Now(),
		})
	}
	if err := s.saveChPresets(list); err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}
	return c.JSON(http.StatusOK, map[string]any{"presets": s.loadChPresets()})
}

func (s *Server) deleteChannelPreset(c *echo.Context) error {
	id := c.Param("id")
	list := s.loadChPresets()
	kept := list[:0]
	for _, p := range list {
		if p.ID != id {
			kept = append(kept, p)
		}
	}
	if err := s.saveChPresets(kept); err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}
	return c.JSON(http.StatusOK, map[string]any{"presets": s.loadChPresets()})
}
