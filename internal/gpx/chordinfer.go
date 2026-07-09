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
		switch c {
		case '#':
			root++
		case 'b':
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

// sameStrings reports slice equality (nil == empty).
func sameStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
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


// matchChord names the DOMINANT harmony of the bar: it looks for the best
// plain major/minor triad first (several tracks play different parts, so the
// profile is noisy — keep it simple), then upgrades to a 7/maj7 color or a
// sus/power quality only when that tone is unmistakably prominent. Returns ""
// when nothing is convincing.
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
	at := func(root, iv int) float64 { return w[(root+iv)%12] }

	// 1) the dominant triad: root + third mandatory, fifth helps
	bestScore := 0.0
	bestRoot := -1
	bestMinor := false
	for root := 0; root < 12; root++ {
		for _, minor := range [2]bool{false, true} {
			third := 4
			if minor {
				third = 3
			}
			rootW, thirdW, fifthW := at(root, 0), at(root, third), at(root, 7)
			if rootW <= 0 || thirdW <= 0 {
				continue
			}
			in := rootW + thirdW + fifthW
			score := (in - (total - in)) / total
			if root == bassPC {
				score += 0.2
			}
			if fifthW <= 0 {
				score -= 0.08 // fifth missing: still fine on guitar, small malus
			}
			if score > bestScore {
				bestScore, bestRoot, bestMinor = score, root, minor
			}
		}
	}

	// no credible triad: try sus (no third at all) or a bass-anchored power chord
	if bestRoot < 0 || bestScore < 0.25 {
		for root := 0; root < 12; root++ {
			if root != bassPC || at(root, 0) <= 0 || at(root, 7) <= 0 {
				continue
			}
			if at(root, 3)+at(root, 4) > 0.05*total {
				continue // a third sounds somewhere: not a sus/power bar
			}
			switch {
			case at(root, 5) >= 0.15*total:
				return pcNames[root] + "sus4"
			case at(root, 2) >= 0.15*total:
				return pcNames[root] + "sus2"
			case at(root, 0)+at(root, 7) >= 0.7*total:
				return pcNames[root] + "5"
			}
		}
		return ""
	}

	// 2) color upgrades only when the tone is OBVIOUS: at least half the
	// third's weight and a real share of the bar.
	name := pcNames[bestRoot]
	if bestMinor {
		name += "m"
	}
	thirdIv := 4
	if bestMinor {
		thirdIv = 3
	}
	thirdW := at(bestRoot, thirdIv)
	obvious := func(v float64) bool { return v >= 0.5*thirdW && v >= 0.12*total }
	min7, maj7 := at(bestRoot, 10), at(bestRoot, 11)
	switch {
	case bestMinor && obvious(min7):
		return name + "7"
	case !bestMinor && obvious(min7) && min7 > maj7:
		return name + "7"
	case !bestMinor && obvious(maj7) && maj7 > min7:
		return name + "maj7"
	}
	return name
}
