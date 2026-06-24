// Package gpx decodes Guitar Pro files (.gpx / .gp) into a structured,
// JSON-serialisable song sheet: metadata, chord diagrams, and sections whose
// per-bar chords and lyrics are aligned on an absolute musical timeline.
//
// It is a faithful Go port of the reference/gpx2json.py proof of concept.
package gpx

// Metadata is the lightweight header extracted for the search index. Its JSON
// shape matches the Python converter's "metadata" object exactly.
type Metadata struct {
	Title          string   `json:"title"`
	Artist         string   `json:"artist"`
	Album          string   `json:"album"`
	TempoBPM       *int     `json:"tempo_bpm"`
	TimeSignatures []string `json:"time_signatures"`
	Key            string   `json:"key"` // e.g. "D Major", "A Minor", "" if absent
	Bars           int      `json:"bars"`
	LyricTrack     *string  `json:"lyric_track"`
	ChordTrack     *string  `json:"chord_track"`
}

// Chord is a chord-diagram entry. Frets runs low->high string; nil means muted,
// 0 means open. BaseFret is the diagram's starting fret.
type Chord struct {
	Frets    []*int `json:"frets"`
	BaseFret int    `json:"base_fret"`
}

// Bar holds the chord names sounding within a single bar, plus the duration
// (in quarter-note beats) each chord occupies. Durs is parallel to Chords; it
// lets the UI size chord cells proportionally. Older cached docs may omit it.
type Bar struct {
	Bar    int       `json:"bar"`
	Chords []string  `json:"chords"`
	Durs   []float64 `json:"durs,omitempty"`
	Sig    string    `json:"sig,omitempty"` // time signature ("3/4", "2/4"); empty = 4/4
}

// chordDurs converts per-chord onsets (bar-relative beats) and the total bar
// length into the beat-duration each chord occupies. The first chord absorbs
// any lead-in rest so the durations sum to barLen.
func chordDurs(onsets []float64, barLen float64) []float64 {
	if len(onsets) == 0 {
		return nil
	}
	durs := make([]float64, len(onsets))
	for i := range onsets {
		start := onsets[i]
		if i == 0 {
			start = 0
		}
		end := barLen
		if i+1 < len(onsets) {
			end = onsets[i+1]
		}
		if end < start {
			end = start
		}
		durs[i] = end - start
	}
	return durs
}

// LyricChord places a chord name at a character offset within a section's lyric
// text block.
type LyricChord struct {
	Pos   int    `json:"pos"`
	Chord string `json:"chord"`
}

// Lyrics is a section's lyric block plus the chord changes anchored inside it.
type Lyrics struct {
	Text   string       `json:"text"`
	Chords []LyricChord `json:"chords"`
}

// Section is one structural part of the song (Intro, Verse, Chorus, ...).
type Section struct {
	Name     string  `json:"name"`
	StartBar int     `json:"start_bar"`
	Bars     []Bar   `json:"bars"`
	Lyrics   *Lyrics `json:"lyrics"`
}

// Song is the full converted document.
type Song struct {
	Metadata Metadata         `json:"metadata"`
	Chords   map[string]Chord `json:"chords"`
	Sections []Section        `json:"sections"`
}
