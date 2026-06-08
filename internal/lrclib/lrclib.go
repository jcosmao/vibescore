// Package lrclib is a minimal client for the LRCLIB public lyrics API
// (https://lrclib.net). It fetches plain (and, when available, synced) lyrics for
// a track; the songbook uses the plain lyric line breaks to lay out the converted
// song's lyrics on demand. Only used when the user explicitly triggers a sync.
package lrclib

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

// BaseURL is the LRCLIB API root (overridable in tests).
var BaseURL = "https://lrclib.net"

// userAgent identifies this client per LRCLIB's request guidelines.
const userAgent = "songbook/1.0 (https://github.com/; self-hosted guitar songbook)"

// Track is the subset of an LRCLIB record the songbook consumes.
type Track struct {
	ID           int64   `json:"id"`
	TrackName    string  `json:"trackName"`
	ArtistName   string  `json:"artistName"`
	AlbumName    string  `json:"albumName"`
	Duration     float64 `json:"duration"`
	Instrumental bool    `json:"instrumental"`
	PlainLyrics  string  `json:"plainLyrics"`
	SyncedLyrics string  `json:"syncedLyrics"`
}

// Client queries LRCLIB.
type Client struct {
	HTTP *http.Client
}

// New returns a Client with a sane timeout.
func New() *Client {
	return &Client{HTTP: &http.Client{Timeout: 12 * time.Second}}
}

// Get looks up lyrics by exact metadata, then falls back to a fuzzy search. It
// returns the best match that actually carries lyrics, or an error if none do.
func (c *Client) Get(ctx context.Context, artist, title, album string, durationSec int) (*Track, error) {
	if t, err := c.get(ctx, artist, title, album, durationSec); err == nil && hasLyrics(t) {
		return t, nil
	}
	tracks, err := c.search(ctx, artist, title)
	if err != nil {
		return nil, err
	}
	for i := range tracks {
		if hasLyrics(&tracks[i]) {
			return &tracks[i], nil
		}
	}
	return nil, fmt.Errorf("no lyrics found for %q by %q", title, artist)
}

func hasLyrics(t *Track) bool {
	return t != nil && !t.Instrumental && (t.PlainLyrics != "" || t.SyncedLyrics != "")
}

// get hits /api/get, which requires an exact artist/track (album/duration help
// disambiguate but are optional).
func (c *Client) get(ctx context.Context, artist, title, album string, durationSec int) (*Track, error) {
	q := url.Values{}
	q.Set("artist_name", artist)
	q.Set("track_name", title)
	if album != "" {
		q.Set("album_name", album)
	}
	if durationSec > 0 {
		q.Set("duration", strconv.Itoa(durationSec))
	}
	var t Track
	if err := c.do(ctx, "/api/get?"+q.Encode(), &t); err != nil {
		return nil, err
	}
	return &t, nil
}

// search hits /api/search for a ranked list of candidates.
func (c *Client) search(ctx context.Context, artist, title string) ([]Track, error) {
	q := url.Values{}
	q.Set("track_name", title)
	if artist != "" {
		q.Set("artist_name", artist)
	}
	var ts []Track
	if err := c.do(ctx, "/api/search?"+q.Encode(), &ts); err != nil {
		return nil, err
	}
	return ts, nil
}

func (c *Client) do(ctx context.Context, path string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, BaseURL+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", "application/json")
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return fmt.Errorf("not found")
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("lrclib: status %d", resp.StatusCode)
	}
	return json.NewDecoder(resp.Body).Decode(out)
}
