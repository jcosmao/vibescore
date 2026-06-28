package gpx

import (
	"path/filepath"
	"testing"
)

func TestParseTab(t *testing.T) {
	dir := filepath.Join("..", "..", "testdata")
	tab, err := LoadTab(filepath.Join(dir, "david-bowie_heroes-official-2457982.gpx"))
	if err != nil {
		t.Fatalf("LoadTab: %v", err)
	}
	if len(tab.Tracks) == 0 {
		t.Fatal("expected at least one fretted track")
	}
	// Default (first) track must be a guitar, not a key/vocal that GP tuned like
	// a guitar, and never a GP helper track.
	first := tab.Tracks[0]
	if trackRank(first) != 0 {
		t.Errorf("first track should be a guitar, got %q (%s)", first.Name, first.Instrument)
	}
	for _, tr := range tab.Tracks {
		if isMetaTrack(tr.Name) {
			t.Errorf("meta track leaked into tab: %q", tr.Name)
		}
		if len(tr.Tuning) == 0 {
			t.Errorf("track %q has no tuning", tr.Name)
		}
	}
	// Beats must carry timeline + valid notes (string within the tuning's range).
	notes, rests := 0, 0
	for _, b := range first.Beats {
		if b.Dur <= 0 {
			t.Fatalf("non-positive beat duration in %q", first.Name)
		}
		if b.Rest {
			rests++
		}
		for _, n := range b.Notes {
			notes++
			if n.String < 0 || n.String >= len(first.Tuning) {
				t.Errorf("string index %d out of range for %d-string track", n.String, len(first.Tuning))
			}
			if n.Fret < 0 {
				t.Errorf("negative fret %d", n.Fret)
			}
		}
	}
	if notes == 0 {
		t.Errorf("first track %q has no notes", first.Name)
	}
	t.Logf("first track %q: %d beats, %d notes, %d rests, %d strings",
		first.Name, len(first.Beats), notes, rests, len(first.Tuning))
}
