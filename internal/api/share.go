package api

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"log"
	"net/http"
	"path/filepath"

	"github.com/labstack/echo/v5"
	"vibescore/internal/store"
)

// newShareToken returns an unguessable URL-safe token (capability for public
// read-only access to one song).
func newShareToken() (string, error) {
	b := make([]byte, 18)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// postShare creates (or rotates) a song's public read-only share token. Writers
// only (enforced by authMiddleware on the mutating method).
func (s *Server) postShare(c *echo.Context) error {
	id, err := idParam(c)
	if err != nil {
		return err
	}
	row, err := s.st.Get(id)
	if err != nil {
		return echo.NewHTTPError(http.StatusNotFound, "song not found")
	}
	tok, err := newShareToken()
	if err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}
	if err := s.st.SetShareToken(id, tok); err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}
	// Pre-generate the .mid in the background so the first visitor of the share
	// doesn't wait for MuseScore on demand (it's cached on the data PVC after).
	if !fileExists(s.midiPath(id)) {
		go func() {
			def := s.midiDefaults()
			if _, herr := s.generateMidiFile(row, def.Engine, def.Humanizer, true); herr != nil {
				log.Printf("share: pre-generate midi id=%d failed: %v", id, herr.Message)
			}
		}()
	}
	return c.JSON(http.StatusOK, map[string]string{"share_token": tok, "url": "/share/" + tok})
}

// deleteShare revokes a song's public share token.
func (s *Server) deleteShare(c *echo.Context) error {
	id, err := idParam(c)
	if err != nil {
		return err
	}
	if err := s.st.ClearShareToken(id); err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}
	return c.NoContent(http.StatusNoContent)
}

// --- public, unauthenticated read-only access by share token --------------- //
// These routes live under /api/public and are NOT behind authMiddleware. A token
// resolves to exactly one song; nothing here can mutate or reach another song.

// publicRow resolves the :token path param to its song, 404 on miss.
func (s *Server) publicRow(c *echo.Context) (store.Song, error) {
	row, err := s.st.GetByShareToken(c.Param("token"))
	if err != nil {
		return store.Song{}, echo.NewHTTPError(http.StatusNotFound, "not found")
	}
	return row, nil
}

// publicSong serves the read-only song document for a shared token: the chart +
// the shared (not per-user) MIDI mix, with private fields (note, token) stripped.
func (s *Server) publicSong(c *echo.Context) error {
	row, err := s.publicRow(c)
	if err != nil {
		return err
	}
	song, overridden, err := s.loadSongDoc(row)
	if err != nil {
		return err
	}
	var backingSync json.RawMessage
	if row.BackingSync != "" {
		backingSync = json.RawMessage(row.BackingSync)
	}
	var midiMix json.RawMessage
	if row.MidiMix != "" {
		midiMix = json.RawMessage(row.MidiMix)
	}
	tracks := publishedOnly(s.st.BackingTracks(row.ID))
	videos, _ := s.st.Videos(row.ID)
	attachments, _ := s.st.Attachments(row.ID)
	return c.JSON(http.StatusOK, songEnvelope{
		Song: song, Starred: row.Starred, Transpose: row.Transpose,
		BackingTracks: tracks, BackingSync: backingSync,
		ChordOverrides: overridden, Format: row.Format,
		Category: row.Category, PatternType: row.PatternType, MidiMix: midiMix,
		HasMidi: fileExists(s.midiPath(row.ID)), Public: true, Videos: videos, Attachments: attachments,
	})
}

// publishedOnly drops the song's draft tracks: a share link never exposes a setup
// still being worked on.
func publishedOnly(tracks []store.BackingTrack, _ error) []store.BackingTrack {
	out := make([]store.BackingTrack, 0, len(tracks))
	for _, t := range tracks {
		if t.Published {
			out = append(out, t)
		}
	}
	return out
}

// publicTab serves the tablature for a shared song.
func (s *Server) publicTab(c *echo.Context) error {
	row, err := s.publicRow(c)
	if err != nil {
		return err
	}
	return s.serveTab(c, row)
}

// publicMidi serves the generated .mid for a shared song so visitors can play it
// with the synth. The .mid is a derived artifact (like a cache): if it doesn't
// exist yet it's generated on demand with the default engine, then cached on disk
// — so this stays read-only with respect to the song itself.
func (s *Server) publicMidi(c *echo.Context) error {
	row, err := s.publicRow(c)
	if err != nil {
		return err
	}
	if !fileExists(s.midiPath(row.ID)) {
		def := s.midiDefaults()
		if _, herr := s.generateMidiFile(row, def.Engine, def.Humanizer, true); herr != nil {
			return echo.NewHTTPError(http.StatusNotFound, "no midi")
		}
	}
	return serveFile(c, s.midiPath(row.ID))
}

// publicBackingAudio serves a backing-track audio file for a shared song, only if
// the track actually belongs to that song.
func (s *Server) publicBackingAudio(c *echo.Context) error {
	row, err := s.publicRow(c)
	if err != nil {
		return err
	}
	tid, err := tidParam(c)
	if err != nil {
		return err
	}
	t, err := s.st.GetBackingTrack(tid)
	if err != nil || t.Filename == "" || t.SongID != row.ID || !t.Published {
		return echo.NewHTTPError(http.StatusNotFound, "no backing track")
	}
	return serveFile(c, filepath.Join(s.backingDir, t.Filename))
}

// publicVideoFile serves a song's video memo for a shared link, only if the clip
// belongs to that song (range-enabled via c.File, so seeking works).
func (s *Server) publicVideoFile(c *echo.Context) error {
	row, err := s.publicRow(c)
	if err != nil {
		return err
	}
	vid, err := vidParam(c)
	if err != nil {
		return err
	}
	v, err := s.st.GetVideo(vid)
	if err != nil || v.Filename == "" || v.SongID != row.ID {
		return echo.NewHTTPError(http.StatusNotFound, "no video")
	}
	return serveFile(c, filepath.Join(s.backingDir, v.Filename))
}

// publicSoundfontInfo reports the global default soundfont (needed to render MIDI).
func (s *Server) publicSoundfontInfo(c *echo.Context) error {
	sel := s.selectedSoundfont()
	return c.JSON(http.StatusOK, map[string]any{"present": sel != "", "selected": sel})
}

// publicSoundfontFile serves the global soundfont bytes by name.
func (s *Server) publicSoundfontFile(c *echo.Context) error {
	return s.serveSoundfont(c, c.Param("name"))
}
