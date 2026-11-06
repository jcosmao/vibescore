package gpx

import (
	"regexp"
	"strings"

	"github.com/beevik/etree"
)

// Key detection. The GPX <Key> element is only the notated key signature, which
// many tabs leave at the default (0 accidentals = C Major) regardless of the
// chords. We instead infer the tonal centre from the chords actually played by
// scoring how well each candidate key's diatonic triads cover the chord set —
// this beats pitch-class profiles for guitar tabs, where the tonic chord may be
// rare (e.g. a IV-V vamp) yet the key is unambiguous from the chord vocabulary.

var noteBase = map[byte]int{'C': 0, 'D': 2, 'E': 4, 'F': 5, 'G': 7, 'A': 9, 'B': 11}

var pcNames = []string{"C", "C#", "D", "Eb", "E", "F", "F#", "G", "Ab", "A", "Bb", "B"}

// Enharmonic spelling follows the key: in G#m the v is "D#m", never "Ebm"
// (Eb reads as the 6th degree's letter). Flat keys spell the other way.
var pcSharp = []string{"C", "C#", "D", "D#", "E", "F", "F#", "G", "G#", "A", "A#", "B"}
var pcFlat = []string{"C", "Db", "D", "Eb", "E", "F", "Gb", "G", "Ab", "A", "Bb", "B"}

// keyUsesFlats reports whether a key ("Eb Major", "C Minor", "G#m"…) is
// spelled with flats: any flat tonic, F major, and the flat minor keys.
func keyUsesFlats(key string) bool {
	k := strings.TrimSpace(key)
	minor := false
	switch {
	case strings.HasSuffix(k, " Minor"):
		minor, k = true, strings.TrimSuffix(k, " Minor")
	case strings.HasSuffix(k, " Major"):
		k = strings.TrimSuffix(k, " Major")
	case strings.HasSuffix(k, "m"):
		minor, k = true, strings.TrimSuffix(k, "m")
	}
	if strings.Contains(k, "b") {
		return true
	}
	if minor {
		switch k {
		case "D", "G", "C", "F": // 1..4 flats
			return true
		}
		return false
	}
	return k == "F"
}

// keyNames returns the pitch-class spelling table matching the key.
func keyNames(key string) []string {
	if keyUsesFlats(key) {
		return pcFlat
	}
	return pcSharp
}

var rootRe = regexp.MustCompile(`^([A-G])([#b]*)`)

// Diatonic triad quality per scale degree, keyed by semitone above the tonic.
// 'M' major, 'm' minor, 'd' diminished.
var majorScale = map[int]byte{0: 'M', 2: 'm', 4: 'm', 5: 'M', 7: 'M', 9: 'm', 11: 'd'}
var minorScale = map[int]byte{0: 'm', 2: 'd', 3: 'M', 5: 'm', 7: 'm', 8: 'M', 10: 'M'}

// rootPC parses the leading root of a chord symbol to a pitch class (0-11); -1
// if unparseable.
func rootPC(sym string) int {
	m := rootRe.FindStringSubmatch(sym)
	if m == nil {
		return -1
	}
	pc := noteBase[m[1][0]]
	for _, c := range m[2] {
		if c == '#' {
			pc++
		} else {
			pc--
		}
	}
	return ((pc % 12) + 12) % 12
}

// restOf returns the chord-symbol suffix after the leading root note.
func restOf(sym string) string {
	return sym[len(rootRe.FindString(sym)):]
}

// chordQuality classifies a chord symbol as 'M' major, 'm' minor, or 'd'
// diminished from its suffix.
func chordQuality(sym string) byte {
	rest := restOf(sym)
	if strings.HasPrefix(rest, "dim") || strings.HasPrefix(rest, "°") {
		return 'd'
	}
	if strings.HasPrefix(rest, "maj") {
		return 'M'
	}
	if strings.HasPrefix(rest, "m") || strings.HasPrefix(rest, "min") {
		return 'm'
	}
	return 'M'
}

// detectKeyFromSequence picks the key whose diatonic chords best cover the played
// chords. The distinct chord set drives the score (so a repeated vamp doesn't
// dominate); tonic-chord presence and the first/last chord break ties — notably
// the relative major/minor ambiguity, since relatives share a chord set. "" if
// there are no chords.
func detectKeyFromSequence(seq []string) string {
	if len(seq) == 0 {
		return ""
	}
	// Distinct chords, as (root, quality).
	type ch struct {
		root int
		qual byte
	}
	seen := map[string]bool{}
	var distinct []ch
	for _, s := range seq {
		if seen[s] {
			continue
		}
		seen[s] = true
		if r := rootPC(s); r >= 0 {
			distinct = append(distinct, ch{r, chordQuality(s)})
		}
	}
	if len(distinct) == 0 {
		return ""
	}
	firstRoot := rootPC(seq[0])
	lastRoot, lastQ := rootPC(seq[len(seq)-1]), chordQuality(seq[len(seq)-1])

	best, bestTonic, bestMinor := -1.0, 0, false
	consider := func(tonic int, minor bool, scale map[int]byte) {
		tonicQ := scale[0]
		var score float64
		tonicPresent := false
		for _, c := range distinct {
			iv := ((c.root-tonic)%12 + 12) % 12
			exp, ok := scale[iv]
			if !ok {
				continue // non-diatonic root
			}
			if c.qual == exp {
				score += 1.0
			} else {
				score += 0.4 // right scale degree, borrowed/altered quality
			}
			if iv == 0 && c.qual == tonicQ {
				tonicPresent = true
			}
		}
		if tonicPresent {
			score += 0.5
		}
		if lastRoot == tonic { // songs tend to resolve to the tonic
			score += 0.3
			if (lastQ == 'm') == minor {
				score += 0.1
			}
		}
		if firstRoot == tonic {
			score += 0.15
		}
		if score > best {
			best, bestTonic, bestMinor = score, tonic, minor
		}
	}
	for tonic := 0; tonic < 12; tonic++ {
		consider(tonic, false, majorScale)
		consider(tonic, true, minorScale)
	}
	if bestMinor {
		return pcNamesMinorKey[bestTonic] + " Minor"
	}
	return pcNames[bestTonic] + " Major"
}

// Minor keys follow guitarist convention: sharp tonics (G#m has 5 sharps vs
// Abm's 7 flats; D#m matches how players spell that key), Bbm stays flat.
var pcNamesMinorKey = []string{"C", "C#", "D", "D#", "E", "F", "F#", "G", "G#", "A", "Bb", "B"}

// chordSequence returns the chords as played on the chord-bearing track, in bar
// order, deduplicating immediate repeats within a bar. This is the exact set the
// viewer renders, so key detection matches what the user sees.
func chordSequence(root *etree.Element) []string {
	masterBars := childList(root, "MasterBars")
	tracks := childList(root, "Tracks")
	bars := indexByID(root, "Bars")
	voices := indexByID(root, "Voices")
	beats := indexByID(root, "Beats")

	barFor := func(mb *etree.Element, pos int) *etree.Element {
		ids := strings.Fields(findtext(mb, "Bars"))
		if pos < len(ids) {
			return bars[ids[pos]]
		}
		return nil
	}
	voiceBeats := func(bar *etree.Element) []*etree.Element {
		if bar == nil {
			return nil
		}
		for _, vid := range strings.Fields(findtext(bar, "Voices")) {
			if vid == "-1" {
				continue
			}
			v := voices[vid]
			if v == nil {
				continue
			}
			if bl := strings.Fields(findtext(v, "Beats")); len(bl) > 0 {
				out := make([]*etree.Element, 0, len(bl))
				for _, b := range bl {
					out = append(out, beats[b])
				}
				return out
			}
		}
		return nil
	}

	// Pick the track with the most chord refs (same heuristic as parseSong).
	chordPos, best := -1, 0
	for ti := range tracks {
		n := 0
		for _, mb := range masterBars {
			for _, b := range voiceBeats(barFor(mb, ti)) {
				if b != nil && b.SelectElement("Chord") != nil {
					n++
				}
			}
		}
		if n > best || (n == best && ti > chordPos) {
			best, chordPos = n, ti
		}
	}
	if best == 0 {
		return nil
	}
	_, chordByID := collectChords(trackOrNil(tracks, chordPos))

	var seq []string
	for _, mb := range masterBars {
		last := ""
		for _, b := range voiceBeats(barFor(mb, chordPos)) {
			if b == nil {
				continue
			}
			if c := b.SelectElement("Chord"); c != nil {
				if nm := chordByID[text(c)]; nm != "" && nm != last {
					seq = append(seq, nm)
					last = nm
				}
			}
		}
	}
	return seq
}

// detectKey infers the song key from the chords played on the chord track,
// falling back to the notated GPX signature when there are none.
func detectKey(root *etree.Element) string {
	if k := detectKeyFromSequence(chordSequence(root)); k != "" {
		return k
	}
	return firstKey(root)
}
