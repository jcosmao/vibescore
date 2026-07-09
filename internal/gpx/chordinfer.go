package gpx

import "github.com/beevik/etree"

// inferBarChords guesses a chord for every master bar from the notes actually
// played there, for bars the chord track leaves unmarked. All tuned tracks
// contribute (percussion has no tuning and drops out naturally): each note
// adds its beat duration to its pitch class, the lowest pitch of the bar
// anchors the root preference, and the weighted profile is matched against
// common chord templates. Bars whose best match stays ambiguous return "".
func inferBarChords(
	tracks, masterBars []*etree.Element,
	barFor func(*etree.Element, int) *etree.Element,
	voiceBeats func(*etree.Element) []*etree.Element,
	duration func(string) float64,
	notes map[string]*etree.Element,
) []string {
	nBars := len(masterBars)
	weights := make([][12]float64, nBars)
	bassPitch := make([]int, nBars)
	for i := range bassPitch {
		bassPitch[i] = 1 << 30
	}

	for pos, tr := range tracks {
		tuning := trackTuning(tr)
		name := text(tr.SelectElement("Name"))
		if len(tuning) == 0 || isMetaTrack(name) {
			continue
		}
		capo := trackCapo(tr)
		for bi, mb := range masterBars {
			for _, b := range voiceBeats(barFor(mb, pos)) {
				if b == nil {
					continue
				}
				dur := duration(attr(b.SelectElement("Rhythm"), "ref"))
				for _, nid := range fields(findtext(b, "Notes")) {
					nn := notes[nid]
					if nn == nil {
						continue
					}
					note, ok := parseTabNote(nn)
					if !ok || note.Dead || note.String < 0 || note.String >= len(tuning) {
						continue
					}
					p := tuning[note.String] + note.Fret + capo
					weights[bi][((p % 12) + 12) % 12] += dur
					if p < bassPitch[bi] {
						bassPitch[bi] = p
					}
				}
			}
		}
	}

	out := make([]string, nBars)
	for bi := range out {
		out[bi] = matchChord(weights[bi], bassPitch[bi])
	}
	return out
}

// inferChordShapes builds fingering diagrams straight from the tab for chord
// names that have no usable dictionary diagram: in a bar whose grid holds ONE
// chord, the first strummed stack (3+ fretted notes on one beat) of the best
// track becomes that chord's voicing — the actual fingering played, far
// better than a generic library shape. The first voicing found for a name
// wins. Guitar tracks are preferred over bass/keys.
func inferChordShapes(
	tracks, masterBars []*etree.Element,
	barFor func(*etree.Element, int) *etree.Element,
	voiceBeats func(*etree.Element) []*etree.Element,
	notes map[string]*etree.Element,
	barFill map[int][]string,
	have map[string]Chord,
) map[string]Chord {
	type cand struct {
		pos    int
		tuning []int
	}
	var cands []cand
	for pos, tr := range tracks {
		tuning := trackTuning(tr)
		name := text(tr.SelectElement("Name"))
		ref := attr(tr.SelectElement("Instrument"), "ref")
		if len(tuning) < 4 || isMetaTrack(name) {
			continue
		}
		c := cand{pos, tuning}
		if isGuitarOrBass(name, ref) && !isBassTrack(name, ref) {
			cands = append([]cand{c}, cands...) // guitars first
		} else {
			cands = append(cands, c)
		}
	}
	usable := func(nm string) bool {
		e, ok := have[nm]
		return ok && e.Frets != nil
	}
	out := map[string]Chord{}
	for bi, mb := range masterBars {
		seq := barFill[bi]
		if len(seq) != 1 {
			continue // multi-chord bars: beat->chord pairing is ambiguous
		}
		nm := seq[0]
		if nm == "" || usable(nm) {
			continue
		}
		if _, done := out[nm]; done {
			continue
		}
		for _, cd := range cands {
			// Aggregate the WHOLE bar per string: an arpeggio walks the strings
			// one by one while the hand holds the position, so the union is the
			// voicing (a bare first-beat stack misses e.g. a maj7's seventh).
			// Per string, the duration-heaviest fret wins.
			type fw struct {
				fret int
				w    float64
			}
			held := make(map[int]map[int]float64, len(cd.tuning))
			for _, b := range voiceBeats(barFor(mb, cd.pos)) {
				if b == nil {
					continue
				}
				for _, nid := range fields(findtext(b, "Notes")) {
					nn := notes[nid]
					if nn == nil {
						continue
					}
					if note, ok := parseTabNote(nn); ok && !note.Dead &&
						note.String >= 0 && note.String < len(cd.tuning) {
						if held[note.String] == nil {
							held[note.String] = map[int]float64{}
						}
						held[note.String][note.Fret]++
					}
				}
			}
			if len(held) < 3 {
				continue
			}
			frets := make([]*int, len(cd.tuning))
			for s, fs := range held {
				best := fw{-1, -1}
				for f, w := range fs {
					if w > best.w {
						best = fw{f, w}
					}
				}
				v := best.fret
				frets[s] = &v
			}
			// only publish a voicing that really SPELLS the named chord —
			// otherwise the generic library shape (which does) is less wrong.
			if !voicingMatches(nm, frets, cd.tuning) {
				continue
			}
			out[nm] = Chord{Frets: frets, BaseFret: 0}
			break
		}
	}
	return out
}

// voicingMatches reports whether the fretted pitch classes cover every tone of
// the named chord (root + quality template). Unknown qualities only require
// the root to be present.
func voicingMatches(name string, frets []*int, tuning []int) bool {
	m := rootRe.FindStringSubmatch(name)
	if m == nil {
		return false
	}
	root, ok := noteBase[m[1][0]]
	if !ok {
		return false
	}
	for _, c := range m[2] {
		if c == '#' {
			root++
		} else if c == 'b' {
			root--
		}
	}
	root = ((root % 12) + 12) % 12
	var pcs [12]bool
	for s, f := range frets {
		if f != nil && s < len(tuning) {
			pcs[((tuning[s]+*f)%12+12)%12] = true
		}
	}
	suffix := name[len(m[0]):]
	for _, tpl := range chordTemplates {
		if tpl.suffix != suffix {
			continue
		}
		for _, iv := range tpl.intervals {
			if !pcs[(root+iv)%12] {
				return false
			}
		}
		return true
	}
	return pcs[root] // unknown quality: at least the root must sound
}

// chord templates: intervals from the root, tried in order (plain triads
// first so extensions only win when the extra tone really carries weight).
var chordTemplates = []struct {
	suffix    string
	intervals []int
}{
	{"", []int{0, 4, 7}},      // major
	{"m", []int{0, 3, 7}},     // minor
	{"7", []int{0, 4, 7, 10}}, // dominant 7
	{"m7", []int{0, 3, 7, 10}},
	{"maj7", []int{0, 4, 7, 11}},
	{"sus4", []int{0, 5, 7}},
	{"sus2", []int{0, 2, 7}},
	{"5", []int{0, 7}}, // power chord (needs a strong bass anchor)
}


// matchChord scores every root x template against the bar's pitch-class
// profile: covered weight minus out-of-chord weight, with a bonus when the
// root is the bar's bass note. Returns "" when nothing is convincing.
func matchChord(w [12]float64, bass int) string {
	total := 0.0
	distinct := 0
	for _, v := range w {
		total += v
		if v > 0 {
			distinct++
		}
	}
	if total <= 0 || distinct < 2 {
		return "" // silence or a single repeated pitch: no harmony to name
	}
	bassPC := -1
	if bass < 1<<30 {
		bassPC = ((bass % 12) + 12) % 12
	}
	bestScore := 0.0
	bestName := ""
	for root := 0; root < 12; root++ {
		for _, tpl := range chordTemplates {
			in := 0.0
			rootW := 0.0
			covered := 0
			for _, iv := range tpl.intervals {
				v := w[(root+iv)%12]
				in += v
				if v > 0 {
					covered++
				}
				if iv == 0 {
					rootW = v
				}
			}
			if rootW <= 0 || covered < len(tpl.intervals) {
				continue // every chord tone must actually be played
			}
			// power chords are ambiguous: only with the root in the bass
			if tpl.suffix == "5" && root != bassPC {
				continue
			}
			score := (in - 1.2*(total-in)) / total
			if root == bassPC {
				score += 0.15
			}
			// slight preference for simpler qualities on near-ties
			score -= 0.01 * float64(len(tpl.intervals))
			if score > bestScore {
				bestScore = score
				bestName = pcNames[root] + tpl.suffix
			}
		}
	}
	if bestScore < 0.45 {
		return "" // too much foreign material: don't invent a name
	}
	return bestName
}
