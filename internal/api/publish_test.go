package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/labstack/echo/v5"

	"vibescore/internal/store"
)

// newAuthTestServer is newTestServer with role enforcement on, so the
// draft-visibility rules actually apply (with auth disabled everyone is admin).
func newAuthTestServer(t *testing.T) (*Server, int64) {
	t.Helper()
	s, id := newTestServer(t)
	s.auth = AuthConfig{
		UserHeader: "Remote-User", GroupsHeader: "Remote-Groups",
		ROGroups: []string{"readers"}, RWGroups: []string{"writers"}, AdminGroups: []string{"admins"},
	}
	return s, id
}

// ctxAs builds a request context for one caller. group "" means anonymous.
func ctxAs(s *Server, user, group string, req *http.Request, rec *httptest.ResponseRecorder) *echo.Context {
	c := echo.New().NewContext(req, rec)
	if user != "" {
		req.Header.Set("Remote-User", user)
		req.Header.Set("Remote-Groups", group)
	}
	c.Set(identityKey, s.auth.resolve(req))
	return c
}

func TestCanSeeTrack(t *testing.T) {
	s, _ := newAuthTestServer(t)
	draft := store.BackingTrack{AddedBy: "ju"}
	live := store.BackingTrack{AddedBy: "ju", Published: true}

	cases := []struct {
		name, user, group string
		track             store.BackingTrack
		want              bool
	}{
		{"admin sees a draft", "boss", "admins", draft, true},
		{"uploader sees their own draft", "ju", "writers", draft, true},
		{"another writer does not", "max", "writers", draft, false},
		{"a reader does not", "max", "readers", draft, false},
		{"everyone sees a published track", "max", "readers", live, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := ctxAs(s, tc.user, tc.group, httptest.NewRequest(http.MethodGet, "/", nil), httptest.NewRecorder())
			if got := s.canSeeTrack(c, tc.track); got != tc.want {
				t.Errorf("canSeeTrack = %v, want %v", got, tc.want)
			}
		})
	}
}

// The audio bytes follow the same rule as the track listing: a draft stem is a
// 404 for anyone but its uploader and the admins.
func TestBackingTrackAudioHidesDrafts(t *testing.T) {
	s, songID := newAuthTestServer(t)
	tid, err := s.st.AddBackingTrack(songID, "bass", "bass.mp3", "ju")
	if err != nil {
		t.Fatalf("AddBackingTrack: %v", err)
	}
	if err := os.WriteFile(filepath.Join(s.backingDir, "bass.mp3"), []byte("audio"), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	status := func(user, group string) int {
		rec := httptest.NewRecorder()
		c := ctxAs(s, user, group, httptest.NewRequest(http.MethodGet, "/", nil), rec)
		c.SetPathValues(echo.PathValues{{Name: "id", Value: strconv.FormatInt(songID, 10)}, {Name: "tid", Value: strconv.FormatInt(tid, 10)}})
		err := s.getBackingTrackAudio(c)
		if code := echo.StatusCode(err); code != 0 {
			return code
		}
		if err != nil {
			t.Fatalf("unexpected error type: %v", err)
		}
		return rec.Code
	}

	if got := status("max", "readers"); got != http.StatusNotFound {
		t.Errorf("draft audio for a stranger: status = %d, want 404", got)
	}
	if _, err := s.st.PublishBackingTracks(songID); err != nil {
		t.Fatalf("PublishBackingTracks: %v", err)
	}
	if got := status("max", "readers"); got != http.StatusOK {
		t.Errorf("published audio for a reader: status = %d, want 200", got)
	}
}

// A share link never exposes a setup still being worked on.
func TestPublishedOnlyDropsDrafts(t *testing.T) {
	in := []store.BackingTrack{{ID: 1}, {ID: 2, Published: true}}
	got := publishedOnly(in, nil)
	if len(got) != 1 || got[0].ID != 2 {
		t.Errorf("publishedOnly = %v, want only the published track", got)
	}
}

// Publishing a song makes its drafts visible AND promotes the caller's own
// overlays as the shared defaults, in one action.
func TestPostPublishSong(t *testing.T) {
	s, songID := newAuthTestServer(t)
	tid, err := s.st.AddBackingTrack(songID, "bass", "bass.mp3", "boss")
	if err != nil {
		t.Fatalf("AddBackingTrack: %v", err)
	}
	if err := s.st.SetUserPref("boss", songID, "transpose", `{"transpose":3}`); err != nil {
		t.Fatalf("SetUserPref: %v", err)
	}
	if err := s.st.SetUserMidiMix("boss", songID, `{"master":0.5}`); err != nil {
		t.Fatalf("SetUserMidiMix: %v", err)
	}

	rec := httptest.NewRecorder()
	c := ctxAs(s, "boss", "admins", httptest.NewRequest(http.MethodPost, "/", nil), rec)
	c.SetPathValues(echo.PathValues{{Name: "id", Value: strconv.FormatInt(songID, 10)}})
	if err := s.postPublishSong(c); err != nil {
		t.Fatalf("postPublishSong: %v", err)
	}

	var body struct {
		PublishedTracks int      `json:"published_tracks"`
		Promoted        []string `json:"promoted"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if body.PublishedTracks != 1 {
		t.Errorf("published_tracks = %d, want 1", body.PublishedTracks)
	}
	if got := strings.Join(body.Promoted, ","); got != "midi_mix,transpose" {
		t.Errorf("promoted = %q, want the kinds the caller had saved", got)
	}
	if got, _ := s.st.GetBackingTrack(tid); !got.Published {
		t.Error("track still draft after publish")
	}
	row, err := s.st.Get(songID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if row.Transpose != 3 {
		t.Errorf("song transpose = %d, want the promoted 3", row.Transpose)
	}
	if row.MidiMix != `{"master":0.5}` {
		t.Errorf("song midi_mix = %q, want the promoted mix", row.MidiMix)
	}
}

// Sending a track back to draft is an admin call, even for the track's uploader.
func TestSetTrackPublishedIsAdminOnly(t *testing.T) {
	s, songID := newAuthTestServer(t)
	tid, err := s.st.AddBackingTrack(songID, "bass", "bass.mp3", "ju")
	if err != nil {
		t.Fatalf("AddBackingTrack: %v", err)
	}
	if _, err := s.st.PublishBackingTracks(songID); err != nil {
		t.Fatalf("PublishBackingTracks: %v", err)
	}

	patch := func(user, group string) int {
		req := httptest.NewRequest(http.MethodPatch, "/", strings.NewReader(`{"published":false}`))
		req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
		rec := httptest.NewRecorder()
		c := ctxAs(s, user, group, req, rec)
		c.SetPathValues(echo.PathValues{{Name: "id", Value: strconv.FormatInt(songID, 10)}, {Name: "tid", Value: strconv.FormatInt(tid, 10)}})
		err := s.updateBackingTrack(c)
		if code := echo.StatusCode(err); code != 0 {
			return code
		}
		if err != nil {
			t.Fatalf("unexpected error type: %v", err)
		}
		return rec.Code
	}

	if got := patch("ju", "writers"); got != http.StatusForbidden {
		t.Errorf("uploader unpublishing: status = %d, want 403", got)
	}
	if got, _ := s.st.GetBackingTrack(tid); !got.Published {
		t.Error("a writer managed to unpublish a track")
	}
	if got := patch("boss", "admins"); got != http.StatusNoContent {
		t.Errorf("admin unpublishing: status = %d, want 204", got)
	}
	if got, _ := s.st.GetBackingTrack(tid); got.Published {
		t.Error("track still published after the admin sent it back to draft")
	}
}

// Levels are personal: an admin publishing their setup shares the sound design
// and the stem offsets, but never their volume / mute / solo.
func TestPublishKeepsLevelsPersonal(t *testing.T) {
	s, songID := newAuthTestServer(t)
	tid, err := s.st.AddBackingTrack(songID, "bass", "bass.mp3", "boss")
	if err != nil {
		t.Fatalf("AddBackingTrack: %v", err)
	}
	key := strconv.FormatInt(tid, 10)
	if err := s.st.SetUserPref("boss", songID, "backing",
		`{"`+key+`":{"volume":0.2,"muted":true,"solo":true,"offset":0.5}}`); err != nil {
		t.Fatalf("SetUserPref: %v", err)
	}
	if err := s.st.SetUserMidiMix("boss", songID,
		`{"master":{"gain":0.5},"ch":{"3":{"v":0.1,"m":1,"s":1,"pn":-0.4}}}`); err != nil {
		t.Fatalf("SetUserMidiMix: %v", err)
	}

	rec := httptest.NewRecorder()
	c := ctxAs(s, "boss", "admins", httptest.NewRequest(http.MethodPost, "/", nil), rec)
	c.SetPathValues(echo.PathValues{{Name: "id", Value: strconv.FormatInt(songID, 10)}})
	if err := s.postPublishSong(c); err != nil {
		t.Fatalf("postPublishSong: %v", err)
	}

	tr, err := s.st.GetBackingTrack(tid)
	if err != nil {
		t.Fatalf("GetBackingTrack: %v", err)
	}
	if tr.Volume != 1 || tr.Muted {
		t.Errorf("track default volume/muted = %v/%v, want the untouched 1/false", tr.Volume, tr.Muted)
	}
	if tr.Offset != 0.5 {
		t.Errorf("track default offset = %v, want the promoted 0.5", tr.Offset)
	}
	row, err := s.st.Get(songID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	for _, k := range []string{`"v"`, `"m"`, `"s"`} {
		if strings.Contains(row.MidiMix, k) {
			t.Errorf("song midi_mix %q still carries %s", row.MidiMix, k)
		}
	}
	if !strings.Contains(row.MidiMix, `"pn":-0.4`) || !strings.Contains(row.MidiMix, `"gain":0.5`) {
		t.Errorf("song midi_mix = %q, want the sound design kept", row.MidiMix)
	}
}
