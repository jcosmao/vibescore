package gpx

import (
	"path/filepath"
	"testing"
)

// TestMuseScoreLoad checks the MuseScore (.mscz) path end to end: container
// extraction, parser selection, and a few derived fields. It asserts shape, not
// an exact golden, so re-saving the fixture in a newer MuseScore stays robust.
func TestMuseScoreLoad(t *testing.T) {
	path := filepath.Join("..", "..", "testdata", "heroes.mscz")

	meta, format, err := LoadMetadata(path)
	if err != nil {
		t.Fatalf("LoadMetadata: %v", err)
	}
	if format != FormatMuseScoreMSCZ {
		t.Errorf("format = %q, want %q", format, FormatMuseScoreMSCZ)
	}
	if meta.Title != "Heroes" {
		t.Errorf("title = %q, want Heroes", meta.Title)
	}
	if meta.Artist != "David Bowie" {
		t.Errorf("artist = %q, want David Bowie", meta.Artist)
	}
	// Key is chord-derived (matching the GPX path), not the written signature, so
	// the same song indexed from either format lands on the same key.
	if meta.Key != "G Major" {
		t.Errorf("key = %q, want G Major", meta.Key)
	}
	if meta.TempoBPM == nil || *meta.TempoBPM != 112 {
		t.Errorf("tempo = %v, want 112", meta.TempoBPM)
	}
	if meta.Bars < 100 {
		t.Errorf("bars = %d, want a full-length score", meta.Bars)
	}

	song, err := LoadSong(path)
	if err != nil {
		t.Fatalf("LoadSong: %v", err)
	}
	if len(song.Sections) == 0 {
		t.Fatal("no sections parsed")
	}
	// Section names come from RehearsalMarks.
	if song.Sections[0].Name != "Intro" {
		t.Errorf("section[0] = %q, want Intro", song.Sections[0].Name)
	}
	// Chord symbols decode from tonal pitch classes (root + quality).
	want := map[string]bool{"D": true, "G": true, "Am7": true, "Em": true}
	for nm := range want {
		if _, ok := song.Chords[nm]; !ok {
			t.Errorf("missing chord %q in %v", nm, keysOf(song.Chords))
		}
	}
	// At least one section carries lyrics with anchored chords.
	hasLyrics := false
	for _, s := range song.Sections {
		if s.Lyrics != nil && len(s.Lyrics.Chords) > 0 {
			hasLyrics = true
			break
		}
	}
	if !hasLyrics {
		t.Error("no section has lyrics with chords")
	}
}

func keysOf(m map[string]Chord) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

func TestTPCName(t *testing.T) {
	cases := map[int]string{13: "F", 14: "C", 15: "G", 16: "D", 17: "A", 18: "E", 19: "B",
		20: "F#", 12: "Bb", 21: "C#", 8: "Gb"}
	for tpc, want := range cases {
		if got := tpcName(tpc); got != want {
			t.Errorf("tpcName(%d) = %q, want %q", tpc, got, want)
		}
	}
}
