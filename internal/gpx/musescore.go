package gpx

import (
	"bytes"
	"math"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"github.com/beevik/etree"
)

func init() { Register(museScoreParser{}) }

// museScoreParser handles MuseScore uncompressed score XML (.mscx, and the inner
// document of a .mscz zip). The schema is unrelated to GPIF: a <museScore> root
// with one <Staff> per instrument, each a stream of <Measure>/<voice> elements
// carrying <Harmony> chord symbols, <Chord>/<Rest> durations with <Lyrics>, plus
// <TimeSig>/<KeySig>/<Tempo>/<RehearsalMark> markers.
type museScoreParser struct{}

func (museScoreParser) Name() string { return "musescore" }

func (museScoreParser) CanParse(doc []byte) bool {
	d := bytes.TrimLeft(doc, "\x00 \t\r\n")
	return bytes.Contains(d[:min(512, len(d))], []byte("<museScore"))
}

// mscDurQuarters maps a MuseScore durationType to its length in quarter notes
// ("measure" is resolved against the bar's time signature separately).
var mscDurQuarters = map[string]float64{
	"whole": 4.0, "half": 2.0, "quarter": 1.0, "eighth": 0.5,
	"16th": 0.25, "32nd": 0.125, "64th": 0.0625, "128th": 0.03125,
}

// --- metadata ------------------------------------------------------------- //

func (museScoreParser) ParseMetadata(doc []byte) (Metadata, error) {
	root, err := parseRoot(doc)
	if err != nil {
		return Metadata{}, err
	}
	score := root.SelectElement("Score")
	if score == nil {
		score = root
	}
	title, artist, album := mscHeader(score)
	staves := mscStaves(score)
	sigSet := map[string]struct{}{}
	nbars := 0
	for _, st := range staves {
		bs := mscBarSigs(st)
		if len(bs) > nbars {
			nbars = len(bs)
		}
		for _, s := range bs {
			sigSet[s] = struct{}{}
		}
	}
	return Metadata{
		Title:          title,
		Artist:         artist,
		Album:          album,
		TempoBPM:       mscTempo(score),
		TimeSignatures: sortedKeys(sigSet),
		Key:            mscKey(score),
		Bars:           nbars,
	}, nil
}

// --- full song ------------------------------------------------------------ //

// mscEvent is a chord change or a lyric syllable on a staff's absolute timeline
// (onset measured in quarter notes from the start of the score).
type chordOnset struct {
	onset float64
	name  string
}
type sylOnset struct {
	onset    float64
	dur      float64 // note length in quarter notes (to measure following silence)
	text     string
	bar      int
	syllabic string // "begin"/"middle" continue a word; "end"/"single"/"" close it
}

// staffData is one instrument's extracted timeline.
type staffData struct {
	name        string
	barChords   map[int][]string  // bar index -> ordered, de-duplicated chord names
	barDurs     map[int][]float64 // bar index -> beat-duration parallel to barChords
	chordEvents []chordOnset
	syls        []sylOnset
	rehearsals  map[int]string // bar index -> section name
	nbars       int
	barStart    []float64 // quarter-note offset of each bar's start
}

// ParseTab returns no tablature: tab is sourced only from native Guitar Pro files
// (string/fret per note), not from MuseScore/MusicXML scores.
func (museScoreParser) ParseTab(doc []byte) (Tab, error) { return Tab{}, nil }

func (museScoreParser) ParseSong(doc []byte) (Song, error) {
	root, err := parseRoot(doc)
	if err != nil {
		return Song{}, err
	}
	score := root.SelectElement("Score")
	if score == nil {
		score = root
	}

	trackNames := mscTrackNames(score)
	staves := mscStaves(score)
	datas := make([]staffData, len(staves))
	nbars := 0
	for i, st := range staves {
		name := ""
		if i < len(trackNames) {
			name = trackNames[i]
		}
		datas[i] = walkStaff(st, name)
		if datas[i].nbars > nbars {
			nbars = datas[i].nbars
		}
	}

	// Pick the chord-bearing and lyric-bearing staves (most events of each).
	chordIdx, lyricIdx := -1, -1
	for i := range datas {
		if chordIdx < 0 || len(datas[i].chordEvents) > len(datas[chordIdx].chordEvents) {
			chordIdx = i
		}
		if lyricIdx < 0 || len(datas[i].syls) > len(datas[lyricIdx].syls) {
			lyricIdx = i
		}
	}
	if chordIdx >= 0 && len(datas[chordIdx].chordEvents) == 0 {
		chordIdx = -1
	}
	if lyricIdx >= 0 && len(datas[lyricIdx].syls) == 0 {
		lyricIdx = -1
	}

	// Section markers: RehearsalMarks are duplicated on every staff, so merge.
	rehearsals := map[int]string{}
	for _, d := range datas {
		for bar, name := range d.rehearsals {
			if rehearsals[bar] == "" {
				rehearsals[bar] = name
			}
		}
	}

	var barChords map[int][]string
	var barDurs map[int][]float64
	if chordIdx >= 0 {
		barChords = datas[chordIdx].barChords
		barDurs = datas[chordIdx].barDurs
	} else {
		barChords = map[int][]string{}
		barDurs = map[int][]float64{}
	}

	// ---- sections (one per RehearsalMark, plus an implicit opener) ----
	var sections []Section
	for bi := 0; bi < nbars; bi++ {
		name, marked := rehearsals[bi]
		if marked || len(sections) == 0 {
			label := name
			if label == "" {
				label = "Start"
			}
			sections = append(sections, Section{Name: label, StartBar: bi + 1, Bars: []Bar{}})
		}
		bc := barChords[bi]
		if bc == nil {
			bc = []string{}
		}
		cur := len(sections) - 1
		sections[cur].Bars = append(sections[cur].Bars, Bar{Bar: bi + 1, Chords: bc, Durs: barDurs[bi]})
	}

	// ---- lyrics + aligned chords per section ----
	if lyricIdx >= 0 {
		ld := datas[lyricIdx]
		for si := range sections {
			startBar := sections[si].StartBar - 1
			endBar := nbars
			if si+1 < len(sections) {
				endBar = sections[si+1].StartBar - 1
			}
			sections[si].Lyrics = buildSectionLyrics(ld.syls, barChords, ld.barStart, startBar, endBar)
		}
	}

	// ---- chord dictionary (names only; MuseScore Harmony carries no diagram) ----
	chords := map[string]Chord{}
	if chordIdx >= 0 {
		for _, seq := range datas[chordIdx].barChords {
			for _, nm := range seq {
				if _, ok := chords[nm]; !ok {
					chords[nm] = Chord{Frets: nil, BaseFret: 0}
				}
			}
		}
	}

	title, artist, album := mscHeader(score)
	sigSet := map[string]struct{}{}
	for _, d := range datas {
		for _, s := range mscBarSigsFromStart(d) {
			sigSet[s] = struct{}{}
		}
	}

	var lyricTrack, chordTrack *string
	if lyricIdx >= 0 {
		s := datas[lyricIdx].name
		lyricTrack = &s
	}
	if chordIdx >= 0 {
		s := datas[chordIdx].name
		chordTrack = &s
	}

	return Song{
		Metadata: Metadata{
			Title:          title,
			Artist:         artist,
			Album:          album,
			TempoBPM:       mscTempo(score),
			TimeSignatures: sortedKeys(sigSet),
			Key:            mscKey(score),
			Bars:           nbars,
			LyricTrack:     lyricTrack,
			ChordTrack:     chordTrack,
		},
		Chords:   chords,
		Sections: sections,
	}, nil
}

// walkStaff walks one <Staff>'s measures in order, accumulating absolute-time
// chord changes, per-bar chord sequences, lyric syllables, and section marks.
func walkStaff(st *etree.Element, name string) staffData {
	d := staffData{name: name, barChords: map[int][]string{}, barDurs: map[int][]float64{}, rehearsals: map[int]string{}}
	measures := st.SelectElements("Measure")
	d.nbars = len(measures)
	d.barStart = make([]float64, len(measures))

	cursig := "4/4"
	t := 0.0
	for bi, m := range measures {
		d.barStart[bi] = t
		// A bar may hold several <voice> containers; the first carries the
		// melody/lyrics and chord symbols we care about.
		voices := m.SelectElements("voice")
		barQ := sigQuarters(cursig)
		var seq []string
		var onsets []float64 // bar-relative beat where each seq chord starts
		var last string
		hasChordVoice := false
		for vi, v := range voices {
			beat := 0.0
			for _, el := range v.ChildElements() {
				switch el.Tag {
				case "TimeSig":
					n := text(el.SelectElement("sigN"))
					den := text(el.SelectElement("sigD"))
					if n != "" && den != "" {
						cursig = n + "/" + den
						barQ = sigQuarters(cursig)
					}
				case "RehearsalMark":
					if vi == 0 {
						if nm := innerText(el.SelectElement("text")); nm != "" {
							d.rehearsals[bi] = nm
						}
					}
				case "Harmony":
					if !hasChordVoice || vi == 0 {
						if nm := harmonyName(el); nm != "" {
							if len(seq) == 0 || seq[len(seq)-1] != nm {
								seq = append(seq, nm)
								onsets = append(onsets, beat)
							}
							if nm != last {
								d.chordEvents = append(d.chordEvents, chordOnset{t + beat, nm})
								last = nm
							}
							hasChordVoice = true
						}
					}
				case "Chord":
					dur := mscDuration(el, barQ)
					if ly := el.SelectElement("Lyrics"); ly != nil && vi == 0 {
						if txt := innerText(ly.SelectElement("text")); txt != "" {
							d.syls = append(d.syls, sylOnset{
								onset:    t + beat,
								dur:      dur,
								text:     txt,
								bar:      bi,
								syllabic: strings.ToLower(text(ly.SelectElement("syllabic"))),
							})
						}
					}
					beat += dur
				case "Rest":
					beat += mscDuration(el, barQ)
				}
			}
		}
		if len(seq) > 0 {
			d.barChords[bi] = seq
			d.barDurs[bi] = chordDurs(onsets, barQ)
		}
		t += barQ
	}
	return d
}

// buildSectionLyrics gathers the lyric syllables falling in [startBar,endBar),
// concatenates them into one text block, and anchors the section's chord changes
// (taken straight from the bar grid) to the syllable nearest each change's onset.
func buildSectionLyrics(syls []sylOnset, barChords map[int][]string, barStart []float64, startBar, endBar int) *Lyrics {
	type sylPos struct {
		off   int
		onset float64
	}
	var sec []sylOnset
	for _, s := range syls {
		if s.bar >= startBar && s.bar < endBar {
			sec = append(sec, s)
		}
	}
	lines := phraseLines(sec)

	var block []rune
	var positions []sylPos
	for li, line := range lines {
		if li > 0 {
			block = append(block, '\n')
		}
		for i, s := range line {
			if i > 0 {
				if line[i-1].syllabic == "begin" || line[i-1].syllabic == "middle" {
					block = append(block, '-') // word continues: won-der-ing
				} else {
					block = append(block, ' ')
				}
			}
			positions = append(positions, sylPos{len(block), s.onset})
			block = append(block, []rune(s.text)...)
		}
	}
	txt := strings.TrimRightFunc(string(block), unicode.IsSpace)
	if strings.TrimSpace(txt) == "" {
		return nil
	}
	sort.Slice(positions, func(i, j int) bool { return positions[i].onset < positions[j].onset })

	// Chord changes for the section come straight from the bar grid, in order.
	var changes []chordOnset
	for bar := startBar; bar < endBar; bar++ {
		for _, nm := range barChords[bar] {
			start := 0.0
			if bar < len(barStart) {
				start = barStart[bar]
			}
			changes = append(changes, chordOnset{start, nm})
		}
	}

	cleaned := []LyricChord{}
	n, m := len(positions), len(changes)
	ji := 0
	for ci, ch := range changes {
		if n == 0 {
			break
		}
		limit := n - (m - 1 - ci) // reserve one syllable for each later change
		if limit <= ji {
			limit = ji + 1
		}
		if limit > n {
			limit = n
		}
		best := ji
		for k := ji; k < limit; k++ {
			if math.Abs(positions[k].onset-ch.onset) < math.Abs(positions[best].onset-ch.onset) {
				best = k
			}
		}
		cleaned = append(cleaned, LyricChord{Pos: positions[best].off, Chord: ch.name})
		ji = best + 1
		if ji > n-1 {
			ji = n - 1
		}
	}
	return &Lyrics{Text: txt, Chords: cleaned}
}

// phraseLines groups a section's syllables into readable lyric lines. It first
// cuts the stream into phrase units at vocal rests or sentence punctuation (never
// inside a word), then greedily packs consecutive units into lines that span at
// most maxLineBars bars — so lines end on a phrase boundary instead of mid-word.
func phraseLines(sec []sylOnset) [][]sylOnset {
	if len(sec) == 0 {
		return nil
	}
	// phraseGap: a rest (quarters) that ends a sung phrase. Words within a phrase
	// are note-to-note (~0 gap); a breath/rest separates phrases.
	const phraseGap = 0.5
	const maxLineBars = 2

	// 1) split into phrase units.
	var units [][]sylOnset
	cur := []sylOnset{sec[0]}
	for i := 1; i < len(sec); i++ {
		prev, s := sec[i-1], sec[i]
		midWord := prev.syllabic == "begin" || prev.syllabic == "middle"
		gap := s.onset - (prev.onset + prev.dur)
		brk := !midWord && (gap >= phraseGap-1e-6 || endsSentence(prev.text))
		if brk {
			units = append(units, cur)
			cur = nil
		}
		cur = append(cur, s)
	}
	if len(cur) > 0 {
		units = append(units, cur)
	}

	// 2) pack units into lines bounded by maxLineBars.
	var lines [][]sylOnset
	var line []sylOnset
	lineStartBar := 0
	for _, u := range units {
		uEnd := u[len(u)-1].bar
		if len(line) == 0 {
			line = append([]sylOnset{}, u...)
			lineStartBar = u[0].bar
			continue
		}
		if uEnd-lineStartBar < maxLineBars {
			line = append(line, u...)
		} else {
			lines = append(lines, line)
			line = append([]sylOnset{}, u...)
			lineStartBar = u[0].bar
		}
	}
	if len(line) > 0 {
		lines = append(lines, line)
	}
	return lines
}

// endsSentence reports whether a syllable's text closes a phrase with strong
// punctuation (a trailing comma/period/etc., ignoring closing quotes).
func endsSentence(s string) bool {
	s = strings.TrimRight(strings.TrimSpace(s), `"')`)
	if s == "" {
		return false
	}
	switch s[len(s)-1] {
	case ',', '.', '!', '?', ';', ':':
		return true
	}
	return false
}

// --- MuseScore element helpers -------------------------------------------- //

func mscStaves(score *etree.Element) []*etree.Element {
	if score == nil {
		return nil
	}
	return score.SelectElements("Staff")
}

// mscTrackNames returns each Part's display name in document (== staff) order.
func mscTrackNames(score *etree.Element) []string {
	var names []string
	for _, p := range score.SelectElements("Part") {
		names = append(names, cleanTrackName(innerText(p.SelectElement("trackName"))))
	}
	return names
}

// cleanTrackName unwraps MuseScore's internal "@$Name$@" placeholders (used for
// the dedicated chord-symbols part) into a plain display name.
func cleanTrackName(s string) string {
	if strings.HasPrefix(s, "@$") && strings.HasSuffix(s, "$@") {
		return strings.TrimSuffix(strings.TrimPrefix(s, "@$"), "$@")
	}
	return s
}

// mscDuration resolves an element's length in quarter notes, honouring dots and
// whole-measure rests/chords.
func mscDuration(el *etree.Element, barQ float64) float64 {
	dt := text(el.SelectElement("durationType"))
	if dt == "measure" {
		return barQ
	}
	base, ok := mscDurQuarters[dt]
	if !ok {
		return 0
	}
	if dots := atoi(text(el.SelectElement("dots"))); dots > 0 {
		base *= 2 - math.Pow(0.5, float64(dots))
	}
	return base
}

// sigQuarters converts an "N/D" signature to its length in quarter notes.
func sigQuarters(sig string) float64 {
	p := strings.SplitN(sig, "/", 2)
	if len(p) == 2 {
		num, err1 := strconv.Atoi(strings.TrimSpace(p[0]))
		den, err2 := strconv.Atoi(strings.TrimSpace(p[1]))
		if err1 == nil && err2 == nil && den != 0 {
			return float64(num) * (4.0 / float64(den))
		}
	}
	return 4.0
}

// mscBarSigs returns the time signature in force for each measure of a staff.
func mscBarSigs(st *etree.Element) []string {
	cursig := "4/4"
	var out []string
	for _, m := range st.SelectElements("Measure") {
		for _, v := range m.SelectElements("voice") {
			if ts := v.SelectElement("TimeSig"); ts != nil {
				n, den := text(ts.SelectElement("sigN")), text(ts.SelectElement("sigD"))
				if n != "" && den != "" {
					cursig = n + "/" + den
				}
			}
		}
		out = append(out, cursig)
	}
	return out
}

// mscBarSigsFromStart reconstructs per-bar signatures from a walked staff's bar
// boundaries, so ParseSong reuses the same timeline it already computed.
func mscBarSigsFromStart(d staffData) []string {
	out := make([]string, 0, len(d.barStart))
	for i := 0; i < len(d.barStart); i++ {
		var q float64
		if i+1 < len(d.barStart) {
			q = d.barStart[i+1] - d.barStart[i]
		} else if i > 0 {
			q = d.barStart[i] - d.barStart[i-1]
		} else {
			q = 4.0
		}
		out = append(out, quartersToSig(q))
	}
	return out
}

// quartersToSig renders a bar length back to a conventional signature string.
func quartersToSig(q float64) string {
	switch {
	case math.Abs(q-4.0) < 1e-6:
		return "4/4"
	case math.Abs(q-3.0) < 1e-6:
		return "3/4"
	case math.Abs(q-2.0) < 1e-6:
		return "2/4"
	case math.Abs(q-6.0) < 1e-6:
		return "6/4"
	case math.Abs(q-1.5) < 1e-6:
		return "3/8"
	case math.Abs(q-3.5) < 1e-6:
		return "7/8"
	}
	// Fall back to an eighth-note denominator for anything irregular.
	eighths := int(math.Round(q * 2))
	return strconv.Itoa(eighths) + "/8"
}

// mscHeader returns title/artist/album from metaTags, falling back to the title
// frame (VBox) text styles when the tags are blank.
func mscHeader(score *etree.Element) (title, artist, album string) {
	tags := map[string]string{}
	for _, mt := range score.SelectElements("metaTag") {
		tags[attr(mt, "name")] = innerText(mt)
	}
	title = firstNonEmpty(tags["workTitle"], tags["movementTitle"])
	artist = firstNonEmpty(tags["composer"], tags["artist"], tags["arranger"])
	album = firstNonEmpty(tags["album"], tags["source"])

	// Title frames carry the printed title/subtitle when metaTags are empty.
	if title == "" || artist == "" {
		if vbox := score.FindElement(".//VBox"); vbox != nil {
			for _, tx := range vbox.SelectElements("Text") {
				style := text(tx.SelectElement("style"))
				val := innerText(tx.SelectElement("text"))
				switch strings.ToLower(style) {
				case "title":
					if title == "" {
						title = strings.Trim(val, `"`)
					}
				case "subtitle", "composer":
					if artist == "" {
						// Subtitle is often "Artist\nyear - album"; take line one.
						lines := strings.SplitN(val, "\n", 2)
						artist = strings.TrimSpace(lines[0])
					}
				}
			}
		}
	}
	return title, artist, album
}

// mscTempo returns the first <Tempo> as rounded BPM. MuseScore stores tempo as
// quarter notes per second, so BPM = tempo * 60.
func mscTempo(score *etree.Element) *int {
	if t := score.FindElement(".//Tempo/tempo"); t != nil {
		if v, err := strconv.ParseFloat(strings.TrimSpace(t.Text()), 64); err == nil {
			n := int(math.Round(v * 60))
			return &n
		}
	}
	return nil
}

// mscKey infers the song key from the chords played (so it matches the GPX path
// and the degrees the viewer renders), falling back to the notated key signature.
func mscKey(score *etree.Element) string {
	if k := detectKeyFromSequence(mscChordSequence(score)); k != "" {
		return k
	}
	if k := score.FindElement(".//KeySig"); k != nil {
		acc := atoi(text(k.SelectElement("concertKey")))
		if cs := k.SelectElement("concertKey"); cs == nil {
			acc = atoi(text(k.SelectElement("accidental")))
		}
		return keyName(acc, text(k.SelectElement("mode")))
	}
	return ""
}

// mscChordSequence returns the chords played on the Harmony-richest staff, in
// document order, de-duplicating immediate repeats — the input key detection and
// the viewer's grid both expect.
func mscChordSequence(score *etree.Element) []string {
	staves := mscStaves(score)
	bestIdx, bestN := -1, 0
	for i, st := range staves {
		n := len(st.FindElements(".//Harmony"))
		if n > bestN {
			bestN, bestIdx = n, i
		}
	}
	if bestIdx < 0 {
		return nil
	}
	var seq []string
	last := ""
	for _, m := range staves[bestIdx].SelectElements("Measure") {
		for _, v := range m.SelectElements("voice") {
			for _, el := range v.ChildElements() {
				if el.Tag != "Harmony" {
					continue
				}
				if nm := harmonyName(el); nm != "" && nm != last {
					seq = append(seq, nm)
					last = nm
				}
			}
		}
	}
	return seq
}

// harmonyName renders a <Harmony> as a chord name: root note (from the tonal
// pitch class) + quality suffix, plus an optional slash bass.
func harmonyName(h *etree.Element) string {
	hi := h.SelectElement("harmonyInfo")
	if hi == nil {
		hi = h
	}
	rootEl := hi.SelectElement("root")
	if rootEl == nil {
		return ""
	}
	name := tpcName(atoi(text(rootEl))) + text(hi.SelectElement("name"))
	if b := hi.SelectElement("bass"); b != nil {
		if bn := tpcName(atoi(text(b))); bn != "" {
			name += "/" + bn
		}
	}
	return name
}

// tpcName maps a MuseScore tonal pitch class to a note name (C, G, D, F#, Bb …).
// TPC walks the circle of fifths; 13=F, 14=C, 15=G, …, naturals span 13..19.
func tpcName(tpc int) string {
	letters := []string{"F", "C", "G", "D", "A", "E", "B"}
	letter := letters[((tpc-13)%7+7)%7]
	acc := int(math.Floor(float64(tpc-6)/7.0)) - 1
	switch {
	case acc > 0:
		return letter + strings.Repeat("#", acc)
	case acc < 0:
		return letter + strings.Repeat("b", -acc)
	default:
		return letter
	}
}

// innerText concatenates all character data within an element (including text
// that trails nested formatting tags like <font/>), then trims it.
func innerText(el *etree.Element) string {
	if el == nil {
		return ""
	}
	var sb strings.Builder
	var walk func(e *etree.Element)
	walk = func(e *etree.Element) {
		for _, tok := range e.Child {
			switch t := tok.(type) {
			case *etree.CharData:
				sb.WriteString(t.Data)
			case *etree.Element:
				walk(t)
			}
		}
	}
	walk(el)
	return strings.TrimSpace(sb.String())
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}
