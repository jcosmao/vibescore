// Package gpx decodes Guitar Pro files (.gpx / .gp) into a structured,
// JSON-serialisable song sheet: metadata, chord diagrams, and sections whose
// per-bar chords and lyrics are aligned on an absolute musical timeline.
package gpx

// Metadata is the lightweight header extracted for the search index.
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
	HasTab         bool     `json:"has_tab"` // true if any track carries a fretted tuning (tablature available)
}

// TabNote is a single fretted note: which string (GPIF index, 0 = highest-pitched
// string, drawn at the top) at which fret, plus the playing techniques GP stores
// on it.
type TabNote struct {
	String   int      `json:"string"`
	Fret     int      `json:"fret"`
	Dead     bool     `json:"dead,omitempty"`     // muted "x" note
	Tie      bool     `json:"tie,omitempty"`      // continuation of the previous note (not restruck)
	Slide    int      `json:"slide,omitempty"`    // GP slide flags: 1 shift, 2 legato, 4 out down, 8 out up, 16 in from below, 32 in from above
	PalmMute bool     `json:"palmMute,omitempty"` // P.M.
	LetRing  bool     `json:"letRing,omitempty"`  // let ring
	Hopo     bool     `json:"hopo,omitempty"`     // hammer-on / pull-off origin: slurred into the next note on this string
	Bend     *TabBend `json:"bend,omitempty"`
	Vibrato  string   `json:"vibrato,omitempty"`  // "slight" | "wide"
	Harmonic string   `json:"harmonic,omitempty"` // GP harmonic type, lowercased: natural, artificial, pinch, semi, feedback
	Tapped   bool     `json:"tapped,omitempty"`   // right- or left-hand tap
	Accent   int      `json:"accent,omitempty"`   // GP articulation flags: 1 staccato, 4 heavy accent, 8 accent
}

// TabBend is a bend curve's three key points, in hundredths of a tone (100 = a
// full-tone bend): pitch at the onset, at the middle point, at the end.
type TabBend struct {
	Origin float64 `json:"origin"`
	Middle float64 `json:"middle"`
	Dest   float64 `json:"dest"`
}

// TabBeat is one rhythmic event on a track: its position (master-bar index + bar-
// relative onset in quarter notes), duration in quarter notes, and the notes
// struck (empty + Rest for a rest). Onset/duration drive the cursor timeline.
type TabBeat struct {
	Bar   int       `json:"bar"`            // master-bar index (0-based; matches the chord grid)
	Start float64   `json:"start"`          // bar-relative onset in quarter notes
	Dur   float64   `json:"dur"`            // duration in quarter notes
	Rest  bool      `json:"rest,omitempty"` // no notes (a rest)
	// Grace note: drawn small before the next beat; takes no time on the bar
	// timeline (Start is the onset of the beat it ornaments).
	Grace  bool      `json:"grace,omitempty"`
	Legato bool      `json:"legato,omitempty"` // a phrasing slur starts here and runs into the next beat
	Notes []TabNote `json:"notes,omitempty"`
}

// TabTrack is one stringed track's full tablature: its tuning (MIDI pitches, low
// string -> high string) and capo, plus every beat in master-bar order.
type TabTrack struct {
	Name       string    `json:"name"`
	Instrument string    `json:"instrument,omitempty"` // GP instrument ref (e.g. "e-gtr6", "e-bass4")
	Color      string    `json:"color,omitempty"`      // GP track colour as "#rrggbb"
	IsBass     bool      `json:"isBass,omitempty"`     // bass (vs guitar) — drawn on the lowest strings
	Tuning     []int     `json:"tuning"`               // MIDI pitches, lowest string first (string index 0 = lowest)
	Capo       int       `json:"capo,omitempty"`
	Beats      []TabBeat `json:"beats"`
}

// TabLyric is one sung syllable placed on the master timeline (same bar numbering
// as the tracks), so the UI can show lyrics under the tab aligned to the music.
type TabLyric struct {
	Bar   int     `json:"bar"`
	Start float64 `json:"start"` // bar-relative onset in quarter notes
	Text  string  `json:"text"`
}

// Tab is the per-song tablature document (one entry per stringed track), served
// lazily from its own endpoint (separate from the lighter Song document).
type Tab struct {
	Tracks []TabTrack `json:"tracks"`
	Lyrics []TabLyric `json:"lyrics,omitempty"`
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
// Chords is faithful to the file (marked chords, empty bars repeating the
// previous marked bar); InfChords/InfDurs are the note-INFERRED alternative,
// emitted only when it differs — the UI can switch between the two.
type Bar struct {
	Bar       int       `json:"bar"`
	Chords    []string  `json:"chords"`
	Durs      []float64 `json:"durs,omitempty"`
	InfChords []string  `json:"inf_chords,omitempty"`
	InfDurs   []float64 `json:"inf_durs,omitempty"`
	Sig       string    `json:"sig,omitempty"` // time signature ("3/4", "2/4"); empty = 4/4
	// Per-chord-occurrence voicings lifted from THIS bar's tab, one list per
	// entry of Chords / InfChords: the chord every guitar track strikes there,
	// most notes first (the tab's track order). A null/empty list means no track
	// struck one — the UI falls back to the file/library diagram. Omitted
	// entirely when no occurrence in the bar yielded a tab voicing.
	TrackVoicings    [][]TrackVoicing `json:"track_voicings,omitempty"`
	InfTrackVoicings [][]TrackVoicing `json:"inf_track_voicings,omitempty"`
}

// TrackVoicing is one fingering lifted from the tab, with the guitar track(s)
// playing it and their tuning (the diagram reads its intervals against it).
// Tracks playing identical frets on the same tuning share one entry.
type TrackVoicing struct {
	Tracks   []string `json:"tracks"`
	Frets    []*int   `json:"frets"`
	BaseFret int      `json:"base_fret"`
	Tuning   []int    `json:"tuning"`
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

// LyricSyl anchors a syllable (by its character offset in the section's lyric
// text) to the absolute bar it is actually SUNG in. Unlike LyricChord.Pos (a
// chord anchored near a syllable), this is the real per-syllable timing, so the
// karaoke highlight lands on the right bar even when a section's only phrase sits
// late (chord-derived bars would light it from the section start).
type LyricSyl struct {
	Pos int `json:"pos"`
	Bar int `json:"bar"`
}

// Lyrics is a section's lyric block plus the chord changes anchored inside it,
// and the per-syllable bar map used to drive the karaoke highlight.
type Lyrics struct {
	Text   string       `json:"text"`
	Chords []LyricChord `json:"chords"`
	Syls   []LyricSyl   `json:"syls,omitempty"`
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
