package gpx

import (
	"slices"
	"strconv"
	"strings"

	"github.com/beevik/etree"
)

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
	marked map[int][]string, // the file's own chords, for harmonic inertia
	key string, // detected key: drives the enharmonic spelling (D#m vs Ebm)
) []string {
	names := keyNames(key)
	nBars := len(masterBars)
	type played struct {
		pitch int
		dur   float64
	}
	barNotes := make([][]played, nBars)

	for pos, tr := range tracks {
		tuning := trackTuning(tr)
		name := text(tr.SelectElement("Name"))
		if len(tuning) == 0 || isMetaTrack(name) || trackIsPercussion(tr) {
			continue
		}
		// Track role weighting: the rhythm/comping guitar STATES the harmony —
		// it dominates the vote. Leads/solos/vocals mostly carry passing tones,
		// so they barely count; the bass keeps normal weight (it already
		// anchors the root separately).
		mult := 1.0
		low := strings.ToLower(name)
		switch {
		case strings.Contains(low, "rhythm") || strings.Contains(low, "rythm") ||
			strings.Contains(low, "comp") || strings.Contains(low, "accomp") ||
			strings.Contains(low, "chord") || strings.Contains(low, "strum"):
			// "Rhythm Guitar", "Acoustic Guitar Rythm", "Piano Chords"… — the
			// rhythm section IS the chord grid
			mult = 3.0
		case strings.Contains(low, "lead") || strings.Contains(low, "solo") ||
			strings.Contains(low, "melod") || strings.Contains(low, "vocal") ||
			strings.Contains(low, "voice"):
			mult = 0.6
		}
		capo := trackCapo(tr)
		for bi, mb := range masterBars {
			for _, b := range voiceBeats(barFor(mb, pos)) {
				if b == nil {
					continue
				}
				dur := duration(attr(b.SelectElement("Rhythm"), "ref")) * mult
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
					barNotes[bi] = append(barNotes[bi], played{p, dur})
				}
			}
		}
	}

	out := make([]string, nBars)
	prev := ""
	for bi := range out {
		if m := marked[bi]; len(m) > 0 {
			prev = m[len(m)-1] // the file's own chords reset the context
			continue           // marked bars are never inferred
		}
		var w [12]float64
		lowest := 1 << 30
		for _, n := range barNotes[bi] {
			w[((n.pitch%12)+12)%12] += n.dur
			if n.pitch < lowest {
				lowest = n.pitch
			}
		}
		// weighted bass: the duration-heaviest pitch class of the LOW register
		// (lowest octave-ish), so a single passing low note can't steal the
		// root anchor from the bass line.
		bassPC := -1
		if lowest < 1<<30 {
			var bw [12]float64
			for _, n := range barNotes[bi] {
				if n.pitch <= lowest+7 {
					bw[((n.pitch%12)+12)%12] += n.dur
				}
			}
			best := 0.0
			for pc, v := range bw {
				if v > best {
					best, bassPC = v, pc
				}
			}
		}
		out[bi] = matchChord(w, bassPC, prev, names)
		if out[bi] != "" {
			prev = out[bi]
		}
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
		if len(tuning) < 4 || isMetaTrack(name) || trackIsPercussion(tr) {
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

// voicingFromBeats lifts chord `name`'s voicing from the tab notes of `beats`
// whose bar-relative onset (in quarter-note beats, walked from `duration`) falls
// in the window [start,end). It returns a fingering actually struck at once: a
// stack of 2+ notes on one beat is a chord. Stacks that spell `name` come
// first, then any other (Communication Breakdown's rhythm stabs 5+b7+3 on B5,
// no root); within a tier the one sounding the longest in total wins, more
// strings then earliest breaking ties. A riff alternating dyads (R+5 / 5+b7)
// must not merge into a shape nobody plays. Only when nothing is struck
// together (an arpeggio walks the strings one by one while the hand holds the
// position) does the per-string union stand in: the duration-heaviest fret per
// string, 3+ strings ringing, and it must spell the chord. Returns nil
// otherwise.
func voicingFromBeats(name string, beats []*etree.Element, tuning []int, notes map[string]*etree.Element,
	duration func(string) float64, start, end float64) []*int {
	held := make(map[int]map[int]float64, len(tuning))
	var stackKeys []string // first-struck order, so ties resolve the same way every run
	stacks := map[string][]*int{}
	stackDur := map[string]float64{}
	onset := 0.0
	for _, b := range beats {
		if b == nil {
			continue
		}
		d := duration(attr(b.SelectElement("Rhythm"), "ref"))
		at := onset
		onset += d
		if at < start || at >= end {
			continue
		}
		stack := make([]*int, len(tuning))
		n := 0
		for _, nid := range fields(findtext(b, "Notes")) {
			nn := notes[nid]
			if nn == nil {
				continue
			}
			if note, ok := parseTabNote(nn); ok && !note.Dead &&
				note.String >= 0 && note.String < len(tuning) {
				if held[note.String] == nil {
					held[note.String] = map[int]float64{}
				}
				held[note.String][note.Fret] += d
				f := note.Fret
				stack[note.String] = &f
				n++
			}
		}
		if n < 2 {
			continue
		}
		var key strings.Builder
		for _, f := range stack {
			if f == nil {
				key.WriteString("x,")
			} else {
				key.WriteString(strconv.Itoa(*f) + ",")
			}
		}
		k := key.String()
		if _, seen := stacks[k]; !seen {
			stackKeys = append(stackKeys, k)
			stacks[k] = stack
		}
		stackDur[k] += d
	}
	var best []*int
	bestSpells, bestDur, bestStrings := false, 0.0, 0
	for _, k := range stackKeys {
		spells := voicingMatches(name, stacks[k], tuning)
		ringing := 0
		for _, f := range stacks[k] {
			if f != nil {
				ringing++
			}
		}
		d := stackDur[k]
		if best == nil || (spells && !bestSpells) ||
			(spells == bestSpells && (d > bestDur || (d == bestDur && ringing > bestStrings))) {
			best, bestSpells, bestDur, bestStrings = stacks[k], spells, d, ringing
		}
	}
	if best != nil {
		return best
	}
	if len(held) < 3 {
		return nil
	}
	frets := make([]*int, len(tuning))
	for s, fs := range held {
		best, bw := -1, -1.0
		for f, w := range fs {
			if w > bw {
				best, bw = f, w
			}
		}
		v := best
		frets[s] = &v
	}
	if !voicingMatches(name, frets, tuning) {
		return nil
	}
	return frets
}

// inferBarVoicings lifts PER-OCCURRENCE voicings straight from each bar's tab:
// for every chord slot in barFill[bi] it reads, on EACH guitar track, the notes
// played in that chord's beat window (from barFillDurs) and keeps the chord
// each one strikes there (see voicingFromBeats), most notes first like the
// tab's track picker (score order on ties). Tracks playing the same frets on
// the same tuning share one entry. When no guitar yields one, the first other
// stringed part (keys GP gives a guitar tuning; bass excluded) stands in alone,
// one spelling the chord before one that merely strikes a stack, and only for a
// chord fileDiagrams draws no diagram of. Unlike inferChordShapes (one voicing per chord NAME, whole song),
// this is faithful to what the score plays at that spot. An empty slot = fall
// back to the library / file diagram. Multi-chord bars with no per-chord
// durations can't be split, so each such slot stays empty.
func inferBarVoicings(
	tracks, masterBars []*etree.Element,
	barFor func(*etree.Element, int) *etree.Element,
	voiceBeats func(*etree.Element) []*etree.Element,
	duration func(string) float64,
	notes map[string]*etree.Element,
	barFill map[int][]string,
	barFillDurs map[int][]float64,
	fileDiagrams map[string]Chord, // the file's own chord diagrams
) map[int][][]TrackVoicing {
	type part struct {
		pos    int
		name   string
		tuning []int
		notes  int
	}
	var guitars, others []part
	for pos, tr := range tracks {
		tuning := trackTuning(tr)
		name := text(tr.SelectElement("Name"))
		ref := attr(tr.SelectElement("Instrument"), "ref")
		if len(tuning) < 4 || isMetaTrack(name) || trackIsPercussion(tr) || isBassTrack(name, ref) {
			continue
		}
		p := part{pos: pos, name: name, tuning: tuning}
		if !isGuitarOrBass(name, ref) {
			others = append(others, p)
			continue
		}
		for _, mb := range masterBars {
			for _, b := range voiceBeats(barFor(mb, pos)) {
				if b == nil {
					continue
				}
				for _, nid := range fields(findtext(b, "Notes")) {
					if nn := notes[nid]; nn != nil {
						if _, ok := parseTabNote(nn); ok {
							p.notes++
						}
					}
				}
			}
		}
		guitars = append(guitars, p)
	}
	slices.SortStableFunc(guitars, func(a, b part) int { return b.notes - a.notes })
	sameFret := func(a, b *int) bool { return (a == nil) == (b == nil) && (a == nil || *a == *b) }
	out := map[int][][]TrackVoicing{}
	for bi, mb := range masterBars {
		seq := barFill[bi]
		if len(seq) == 0 {
			continue
		}
		durs := barFillDurs[bi]
		haveWindows := len(durs) == len(seq)
		starts := make([]float64, len(seq))
		if haveWindows {
			acc := 0.0
			for j := range seq {
				starts[j] = acc
				acc += durs[j]
			}
		}
		voic := make([][]TrackVoicing, len(seq))
		any := false
		for j, nm := range seq {
			if nm == "" {
				continue
			}
			start, end := 0.0, 1e9
			if haveWindows {
				start = starts[j]
				if j+1 < len(seq) {
					end = starts[j+1]
				}
			} else if len(seq) > 1 {
				continue // ambiguous multi-chord bar without durations: fall back
			}
		next:
			for _, g := range guitars {
				frets := voicingFromBeats(nm, voiceBeats(barFor(mb, g.pos)), g.tuning, notes, duration, start, end)
				if frets == nil {
					continue
				}
				any = true
				for k, v := range voic[j] {
					if slices.Equal(v.Tuning, g.tuning) && slices.EqualFunc(v.Frets, frets, sameFret) {
						voic[j][k].Tracks = append(voic[j][k].Tracks, g.name)
						continue next
					}
				}
				voic[j] = append(voic[j], TrackVoicing{Tracks: []string{g.name}, Frets: frets, Tuning: g.tuning})
			}
			// stand-in, only for a chord the file draws no diagram of: the notes GP
			// lays on guitar strings for keys/vocals aren't a fingering (Heroes'
			// piano), so the file's own diagram is the better answer. A part
			// spelling the chord goes before one merely striking a stack (Heroes'
			// backing vocals harmonise G+B ahead of the piano's full G).
			if fileDiagrams[nm].Frets != nil {
				continue
			}
			for _, spelled := range []bool{true, false} {
				for _, p := range others {
					if len(voic[j]) > 0 {
						break
					}
					frets := voicingFromBeats(nm, voiceBeats(barFor(mb, p.pos)), p.tuning, notes, duration, start, end)
					if frets == nil || voicingMatches(nm, frets, p.tuning) != spelled {
						continue
					}
					voic[j] = []TrackVoicing{{Tracks: []string{p.name}, Frets: frets, Tuning: p.tuning}}
					any = true
				}
			}
		}
		if any {
			out[bi] = voic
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

// parseTriadName extracts a chord name's root pitch class and minor-ness
// (color extensions ignored) for re-scoring against another bar's profile.
func parseTriadName(name string) (root int, minor bool, ok bool) {
	m := rootRe.FindStringSubmatch(name)
	if m == nil {
		return 0, false, false
	}
	r, known := noteBase[m[1][0]]
	if !known {
		return 0, false, false
	}
	for _, c := range m[2] {
		switch c {
		case '#':
			r++
		case 'b':
			r--
		}
	}
	rest := name[len(m[0]):]
	return ((r % 12) + 12) % 12, len(rest) > 0 && rest[0] == 'm' && !hasPrefixMaj(rest), true
}

func hasPrefixMaj(s string) bool { return len(s) >= 3 && s[:3] == "maj" }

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
func matchChord(w [12]float64, bassPC int, prev string, names []string) string {
	total := 0.0
	distinct := 0
	for _, v := range w {
		total += v
		if v > 0 {
			distinct++
		}
	}
	if total <= 0 {
		return "" // silence: carry the previous harmony
	}
	if distinct == 1 {
		// a single repeated pitch — typically a solo bass pedal spelling the
		// progression's roots (JLH's intro walks A / E / B / D alone). Same
		// note as the previous chord's root: keep that chord; a NEW note is a
		// new harmony — name it (bare major, the tonal default).
		pc := 0
		for i, v := range w {
			if v > 0 {
				pc = i
				break
			}
		}
		if prev != "" {
			if pr, _, ok := parseTriadName(prev); ok && pr == pc {
				return ""
			}
		}
		return names[pc]
	}
	at := func(root, iv int) float64 { return w[(root+iv)%12] }

	// triad score: root + third mandatory, fifth helps
	triad := func(root int, minor bool) float64 {
		third := 4
		if minor {
			third = 3
		}
		rootW, thirdW, fifthW := at(root, 0), at(root, third), at(root, 7)
		if rootW <= 0 || thirdW <= 0 {
			return -1
		}
		in := rootW + thirdW + fifthW
		score := (in - (total - in)) / total
		if root == bassPC {
			score += 0.2
		}
		if fifthW <= 0 {
			score -= 0.08 // fifth missing: still fine on guitar, small malus
		}
		return score
	}

	// 0) harmonic inertia, thirdless flavour: the same figure as the previous
	// chord minus its third (A5 riff after an A bar, with a passing tone) must
	// stay that chord — not become the relative minor that happens to form a
	// full triad (A+E+F# reading as F#m).
	noThird := func(root int) bool { return at(root, 3)+at(root, 4) <= 0.05*total }
	if prev != "" {
		// The previous chord's root dominating a thirdless bar (root+fifth
		// riff, or a melody/bass run circling the root — London Calling's
		// chorus turnaround is all D over a chromatic bass walk) keeps that
		// chord: no third means the bar never contradicts it.
		if pr, _, ok := parseTriadName(prev); ok &&
			noThird(pr) &&
			at(pr, 0) > 0 && at(pr, 0)+at(pr, 7) >= 0.5*total {
			return prev
		}
	}
	// bass-anchored thirdless figure with no previous context: name it honestly
	if bassPC >= 0 && at(bassPC, 0) > 0 && at(bassPC, 7) > 0 && noThird(bassPC) {
		switch {
		case at(bassPC, 5) >= 0.15*total:
			return names[bassPC] + "sus4"
		case at(bassPC, 2) >= 0.15*total:
			return names[bassPC] + "sus2"
		case at(bassPC, 0)+at(bassPC, 7) >= 0.6*total:
			return names[bassPC] + "5"
		}
	}

	// 1) the dominant triad — with the BASS ROOT strongly preferred: another
	// root (typically the relative minor, which swallows the whole profile)
	// must beat the bass's own triad by a clear margin to displace it.
	bestScore := 0.0
	bestRoot := -1
	bestMinor := false
	bassScore := -1.0
	bassMinor := false
	for root := 0; root < 12; root++ {
		for _, minor := range [2]bool{false, true} {
			score := triad(root, minor)
			if score < 0 {
				continue
			}
			if score > bestScore {
				bestScore, bestRoot, bestMinor = score, root, minor
			}
			if root == bassPC && score > bassScore {
				bassScore, bassMinor = score, minor
			}
		}
	}
	if bassScore > 0 && bestRoot != bassPC && bestScore-bassScore < 0.15 {
		bestScore, bestRoot, bestMinor = bassScore, bassPC, bassMinor
	}
	// harmonic inertia: when the bar still fits the PREVIOUS chord nearly as
	// well (same figure repeated with a passing tone), keep that chord.
	if prev != "" && bestRoot >= 0 {
		if pr, pm, ok := parseTriadName(prev); ok {
			if ps := triad(pr, pm); ps > 0 && bestScore-ps < 0.12 {
				return prev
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
				return names[root] + "sus4"
			case at(root, 2) >= 0.15*total:
				return names[root] + "sus2"
			case at(root, 0)+at(root, 7) >= 0.7*total:
				return names[root] + "5"
			}
		}
		return ""
	}

	// 2) color upgrades only when the tone is OBVIOUS: at least half the
	// third's weight and a real share of the bar.
	name := names[bestRoot]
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
