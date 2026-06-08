package gpx

import "testing"

// TestAlignSectionLyrics checks that reference line breaks are transferred onto
// the song's lyrics by swapping separators, leaving chord Pos offsets intact.
func TestAlignSectionLyrics(t *testing.T) {
	// Two phrases the parser split every word; chords sit at known offsets.
	sec := []Section{{
		Name: "Verse 1",
		Lyrics: &Lyrics{
			// "won-derin'" is one hyphenated token; offsets below are rune indexes.
			Text: "you're won-derin'\nhow\nI\nknew\n'Bout\nyour\nplans",
			Chords: []LyricChord{
				{Pos: 0, Chord: "D"},  // "you're"
				{Pos: 18, Chord: "A"}, // "how"
			},
		},
	}}
	plain := "you're wonderin' how I knew\n'Bout your plans"

	matched, total := AlignSectionLyrics(sec, plain)
	if matched == 0 || total == 0 {
		t.Fatalf("no alignment: matched=%d total=%d", matched, total)
	}
	got := sec[0].Lyrics.Text
	want := "you're won-derin' how I knew\n'Bout your plans"
	if got != want {
		t.Errorf("text mismatch:\n got %q\nwant %q", got, want)
	}
	// Chord offsets must be unchanged (same characters, separators only swapped).
	if sec[0].Lyrics.Chords[0].Pos != 0 || sec[0].Lyrics.Chords[1].Pos != 18 {
		t.Errorf("chord positions moved: %+v", sec[0].Lyrics.Chords)
	}
	// The word at offset 18 should still be "how".
	r := []rune(got)
	if string(r[18:21]) != "how" {
		t.Errorf("offset 18 = %q, want \"how\"", string(r[18:21]))
	}
}
