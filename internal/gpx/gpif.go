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

func init() { Register(gpifParser{}) }

// gpifParser handles GP6/GP7 score.gpif documents (the format the reference
// converter targets). Additional formats register their own Parser.
type gpifParser struct{}

func (gpifParser) Name() string { return "gpif" }

func (gpifParser) CanParse(doc []byte) bool {
	d := bytes.TrimLeft(doc, "\x00 \t\r\n")
	// score.gpif documents have a <GPIF> root.
	return bytes.HasPrefix(d, []byte("<?xml")) && bytes.Contains(d[:min(512, len(d))], []byte("<GPIF")) ||
		bytes.HasPrefix(d, []byte("<GPIF"))
}

// noteValueQuarters maps a GPIF NoteValue to its length in quarter notes.
var noteValueQuarters = map[string]float64{
	"Whole": 4.0, "Half": 2.0, "Quarter": 1.0, "Eighth": 0.5,
	"16th": 0.25, "32nd": 0.125, "64th": 0.0625, "128th": 0.03125,
}

func parseRoot(doc []byte) (*etree.Element, error) {
	d := bytes.TrimLeft(doc, "\x00 \t\r\n")
	xdoc := etree.NewDocument()
	xdoc.ReadSettings.Permissive = true
	if err := xdoc.ReadFromBytes(d); err != nil {
		return nil, err
	}
	return xdoc.Root(), nil
}

// --- small XML-tree helpers ----------------------------------------------- //

// text returns the stripped direct text of an element.
func text(el *etree.Element) string {
	if el == nil {
		return ""
	}
	return strings.TrimSpace(el.Text())
}

// findtext returns the raw text of a direct child.
func findtext(el *etree.Element, tag string) string {
	if el == nil {
		return ""
	}
	c := el.SelectElement(tag)
	if c == nil {
		return ""
	}
	return c.Text()
}

func attr(el *etree.Element, key string) string {
	if el == nil {
		return ""
	}
	return el.SelectAttrValue(key, "")
}

func atoi(s string) int { n, _ := strconv.Atoi(strings.TrimSpace(s)); return n }

// indexByID maps the id attribute of each child of root/tag to that child.
func indexByID(root *etree.Element, tag string) map[string]*etree.Element {
	out := map[string]*etree.Element{}
	el := root.SelectElement(tag)
	if el != nil {
		for _, e := range el.ChildElements() {
			out[attr(e, "id")] = e
		}
	}
	return out
}

func fields(s string) []string { return strings.Fields(s) }

// --- the parser ----------------------------------------------------------- //

func (gpifParser) ParseMetadata(doc []byte) (Metadata, error) {
	root, err := parseRoot(doc)
	if err != nil {
		return Metadata{}, err
	}
	masterBars := childList(root, "MasterBars")
	sigSet := map[string]struct{}{}
	for _, mb := range masterBars {
		sig := findtext(mb, "Time")
		if sig == "" {
			sig = "4/4"
		}
		sigSet[sig] = struct{}{}
	}
	return Metadata{
		Title:          strings.Trim(text(root.FindElement("./Score/Title")), `"`),
		Artist:         text(root.FindElement("./Score/Artist")),
		Album:          text(root.FindElement("./Score/Album")),
		TempoBPM:       firstTempo(root),
		TimeSignatures: sortedKeys(sigSet),
		Key:            detectKey(root),
		Bars:           len(masterBars),
		HasTab:         hasFrettedTrack(root),
	}, nil
}

func (gpifParser) ParseSong(doc []byte) (Song, error) {
	root, err := parseRoot(doc)
	if err != nil {
		return Song{}, err
	}

	beats := indexByID(root, "Beats")
	voices := indexByID(root, "Voices")
	bars := indexByID(root, "Bars")
	notes := indexByID(root, "Notes")
	rhythms := indexByID(root, "Rhythms")

	duration := func(ref string) float64 {
		r := rhythms[ref]
		if r == nil {
			return 1.0
		}
		d := 1.0
		if v, ok := noteValueQuarters[text(r.SelectElement("NoteValue"))]; ok {
			d = v
		}
		if dot := r.SelectElement("AugmentationDot"); dot != nil {
			n := 1
			if c := attr(dot, "count"); c != "" {
				n = atoi(c)
			}
			d *= 2 - math.Pow(0.5, float64(n))
		}
		if tup := r.SelectElement("PrimaryTuplet"); tup != nil {
			num, den := atoi(attr(tup, "num")), atoi(attr(tup, "den"))
			if num != 0 {
				d *= float64(den) / float64(num)
			}
		}
		return d
	}

	masterBars := childList(root, "MasterBars")
	tracks := childList(root, "Tracks")
	trackNames := make([]string, len(tracks))
	for i, t := range tracks {
		trackNames[i] = text(t.SelectElement("Name"))
	}

	barFor := func(mb *etree.Element, pos int) *etree.Element {
		ids := fields(findtext(mb, "Bars"))
		if pos < len(ids) {
			return bars[ids[pos]]
		}
		return nil
	}
	voiceBeats := func(bar *etree.Element) []*etree.Element {
		if bar == nil {
			return nil
		}
		for _, vid := range fields(findtext(bar, "Voices")) {
			if vid == "-1" {
				continue
			}
			v := voices[vid]
			if v == nil {
				continue
			}
			bl := fields(findtext(v, "Beats"))
			if len(bl) > 0 {
				out := make([]*etree.Element, 0, len(bl))
				for _, b := range bl {
					out = append(out, beats[b])
				}
				return out
			}
		}
		return nil
	}
	barQuarters := func(mb *etree.Element) float64 {
		sig := findtext(mb, "Time")
		if sig == "" {
			sig = "4/4"
		}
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

	// ---- pick the lyric track (its Lyrics carries real text) ----
	vocalPos := -1
	var lyricLines []string
	for ti, tr := range tracks {
		ly := tr.FindElement(".//Lyrics")
		if ly == nil {
			continue
		}
		lines := ly.SelectElements("Line")
		parts := make([]string, 0, len(lines))
		for _, l := range lines {
			parts = append(parts, text(l.SelectElement("Text")))
		}
		if strings.TrimSpace(strings.Join(parts, " ")) != "" {
			vocalPos = ti
			lyricLines = make([]string, 0, len(lines))
			for _, l := range lines {
				lyricLines = append(lyricLines, findtext(l, "Text"))
			}
			break
		}
	}

	// ---- pick the chord-bearing track (most <Chord> beat refs) ----
	countChords := func(pos int) int {
		n := 0
		for _, mb := range masterBars {
			for _, b := range voiceBeats(barFor(mb, pos)) {
				if b != nil && b.SelectElement("Chord") != nil {
					n++
				}
			}
		}
		return n
	}
	chordPos := -1
	bestCount := 0
	for ti := range tracks {
		c := countChords(ti)
		if c > bestCount || (c == bestCount && ti > chordPos) {
			bestCount, chordPos = c, ti
		}
	}
	if bestCount == 0 {
		chordPos = -1
	}

	// ---- chord dictionary (from the chord track's DiagramCollection) ----
	chords, chordByID := collectChords(trackOrNil(tracks, chordPos))
	if len(chords) == 0 {
		chords, chordByID = collectChords(root)
	}

	// ---- absolute-time walks ----
	barStart := make([]float64, len(masterBars))
	t := 0.0
	for i, mb := range masterBars {
		barStart[i] = t
		t += barQuarters(mb)
	}

	// ---- vocal lyrics, one syllable per beat straight from GP's own per-beat chunks ----
	// Guitar Pro binds exactly one lyric chunk to each beat; an empty chunk is a
	// melisma hold (the note continues the previous syllable). That per-beat map is
	// authoritative, so we read it directly. Re-deriving syllable->beat by counting
	// a flat token list (as before) silently drifts by one on every melisma or
	// hyphen split, and the error accumulates over the whole song.
	type offBar struct{ off, bar int }
	type oo struct {
		off   int
		onset float64
	}
	var block []rune
	var pairs []oo    // (block offset, absolute onset) per syllable
	var vals []offBar // (block offset, bar) per syllable

	if vocalPos >= 0 {
		// A beat can carry several parallel lyric lines; pick the <Line> index that
		// actually holds the words (the one with the most non-empty chunks).
		lyricLineIdx := 0
		counts := map[int]int{}
		for _, mb := range masterBars {
			for _, b := range voiceBeats(barFor(mb, vocalPos)) {
				if b == nil {
					continue
				}
				if ly := b.SelectElement("Lyrics"); ly != nil {
					for i, ln := range ly.SelectElements("Line") {
						if strings.TrimSpace(ln.Text()) != "" {
							counts[i]++
						}
					}
				}
			}
		}
		best := -1
		for i, c := range counts {
			if c > best {
				best, lyricLineIdx = c, i
			}
		}
		beatChunk := func(b *etree.Element) string {
			ly := b.SelectElement("Lyrics")
			if ly == nil {
				return ""
			}
			lines := ly.SelectElements("Line")
			if lyricLineIdx >= len(lines) {
				return ""
			}
			return strings.TrimSpace(lines[lyricLineIdx].Text())
		}
		beatTieDest := func(b *etree.Element) bool {
			for _, nid := range fields(findtext(b, "Notes")) {
				if nn := notes[nid]; nn != nil {
					if tie := nn.SelectElement("Tie"); tie != nil && attr(tie, "destination") == "true" {
						return true
					}
				}
			}
			return false
		}

		// 1) Ordered syllables, each bound to its beat's onset and bar.
		type vsyl struct {
			text  string
			onset float64
			bar   int
		}
		var vsyls []vsyl
		for bi, mb := range masterBars {
			tt := barStart[bi]
			for _, b := range voiceBeats(barFor(mb, vocalPos)) {
				if b == nil {
					continue
				}
				d := duration(attr(b.SelectElement("Rhythm"), "ref"))
				if findtext(b, "Notes") != "" && !beatTieDest(b) {
					if c := beatChunk(b); c != "" {
						vsyls = append(vsyls, vsyl{c, tt, bi})
					}
				}
				tt += d
			}
		}

		// 2) Group syllables into words: a trailing/leading hyphen glues two chunks
		//    ("noth-" + "ing") into one word, so line breaks fall between words.
		glued := func(prev, cur string) bool {
			return strings.HasSuffix(prev, "-") || strings.HasPrefix(cur, "-")
		}
		type word struct{ start, end int }
		var words []word
		for i := 0; i < len(vsyls); {
			j := i + 1
			for j < len(vsyls) && glued(vsyls[j-1].text, vsyls[j].text) {
				j++
			}
			words = append(words, word{i, j})
			i = j
		}

		// 3) Map each word to a reference track line, advancing the reference pointer
		//    only on a textual match so an occasional mismatch can't cascade. The
		//    newline after a word comes from where that reference line ends.
		type tw struct {
			norm string
			line int
		}
		// The reference line breaks live as '\n' inside the track lyric text, so
		// number each newline-delimited sub-line and tag every word with it.
		var tws []tw
		lineNo := 0
		for _, lyl := range lyricLines {
			for _, sub := range strings.Split(lyl, "\n") {
				for _, w := range strings.Fields(sub) {
					if n := normWord(w); n != "" {
						tws = append(tws, tw{n, lineNo})
					}
				}
				lineNo++
			}
		}
		// Align our words to the reference word stream with an LCS, so a divergence
		// (a repeated filler, a word with no beat) can't desync the numbering. Each
		// word takes the reference line it matched, inheriting the last line across
		// unmatched words.
		wordNorm := make([]string, len(words))
		for wi, w := range words {
			var jb strings.Builder
			for k := w.start; k < w.end; k++ {
				jb.WriteString(vsyls[k].text)
			}
			wordNorm[wi] = normWord(jb.String())
		}
		wpairs := lcsPairs(len(words), len(tws), func(a, b int) bool {
			return wordNorm[a] != "" && wordNorm[a] == tws[b].norm
		})
		wordLine := make([]int, len(words))
		pi, curLine := 0, 0
		for wi := range words {
			if pi < len(wpairs) && wpairs[pi].our == wi {
				curLine = tws[wpairs[pi].ref].line
				pi++
			}
			wordLine[wi] = curLine
		}

		// 4) Lay out the block: chunks glued inside a word, a space between words on
		//    the same reference line, a newline where the reference line changes.
		//    The glue hyphens are GP's syllable-continuation markers, not real
		//    punctuation — strip them at the chunk joints so "pro-" + "mise"
		//    displays as "promise". Offsets are computed on the stripped text, so
		//    the chord anchors and the karaoke map stay aligned.
		for wi, w := range words {
			for k := w.start; k < w.end; k++ {
				t := vsyls[k].text
				if k > w.start {
					t = strings.TrimPrefix(t, "-")
				}
				if k < w.end-1 {
					t = strings.TrimSuffix(t, "-")
				}
				if t == "" {
					t = vsyls[k].text // a bare "-" chunk: keep it rather than vanish
				}
				off := len(block)
				block = append(block, []rune(t)...)
				pairs = append(pairs, oo{off, vsyls[k].onset})
				vals = append(vals, offBar{off, vsyls[k].bar})
			}
			if wi+1 < len(words) {
				if wordLine[wi+1] != wordLine[wi] {
					block = append(block, '\n')
				} else {
					block = append(block, ' ')
				}
			}
		}
		sort.Slice(pairs, func(i, j int) bool {
			if pairs[i].off != pairs[j].off {
				return pairs[i].off < pairs[j].off
			}
			return pairs[i].onset < pairs[j].onset
		})
	}

	// chord change event (onset time + name), used by the lyric change list below
	type chordEvent struct {
		onset float64
		name  string
	}
	// per-bar chords
	barChords := map[int][]string{}
	barDurs := map[int][]float64{}
	if chordPos >= 0 {
		for bi, mb := range masterBars {
			var seq []string
			var onsets []float64 // bar-relative beat where each seq chord starts
			barBeat := 0.0
			for _, b := range voiceBeats(barFor(mb, chordPos)) {
				if b == nil {
					continue
				}
				if c := b.SelectElement("Chord"); c != nil {
					nm := chordByID[text(c)]
					if nm != "" {
						if len(seq) == 0 || seq[len(seq)-1] != nm {
							seq = append(seq, nm)
							onsets = append(onsets, barBeat)
						}
					}
				}
				barBeat += duration(attr(b.SelectElement("Rhythm"), "ref"))
			}
			barChords[bi] = seq
			barDurs[bi] = chordDurs(onsets, barBeat)
		}
	}

	// ---- effective per-bar chords for the GRID: two variants ----
	// GP grid (the default): marked chords are authoritative and an unmarked
	// bar repeats the previous marked bar (GP's % simile) — files that define
	// chords keep exactly what they wrote, no inference mixed in.
	// Inferred grid (the UI switch): unmarked bars take the harmony INFERRED
	// from the played notes (see inferBarChords), falling back to the carry;
	// it also gives scores with no chord track at all a full grid, in which
	// case it simply becomes the default. barChords itself keeps only the real
	// marked changes: the lyric chord line anchors on those.
	songKey := detectKey(root) // drives the inferred names' enharmonic spelling
	inferred := inferBarChords(tracks, masterBars, barFor, voiceBeats, duration, notes, barChords, songKey)
	hasMarked := false
	for bi := range masterBars {
		if len(barChords[bi]) > 0 {
			hasMarked = true
			break
		}
	}
	gpFill := map[int][]string{}
	gpFillDurs := map[int][]float64{}
	infFill := map[int][]string{}
	infFillDurs := map[int][]float64{}
	{
		var gpSeq, infSeq []string
		var gpDur, infDur []float64
		for bi := range masterBars {
			if len(barChords[bi]) > 0 {
				gpSeq, gpDur = barChords[bi], barDurs[bi]
				infSeq, infDur = barChords[bi], barDurs[bi]
			} else if inferred[bi] != "" {
				infSeq, infDur = []string{inferred[bi]}, nil
			}
			gpFill[bi] = gpSeq
			gpFillDurs[bi] = gpDur
			infFill[bi] = infSeq
			infFillDurs[bi] = infDur
		}
	}
	barFill, barFillDurs := gpFill, gpFillDurs
	if !hasMarked {
		barFill, barFillDurs = infFill, infFillDurs // no GP chords at all: inferred is the grid
	}
	// per-occurrence voicings lifted from each bar's tab (faithful to what the
	// score plays at that spot), for both the shown grid and the inferred
	// alternative. Empty slots fall back to the file/library diagram in the UI.
	// Computed against the file's OWN diagrams, before the tab-lifted shapes
	// below join the dictionary: a non-guitar part only stands in for a chord
	// the file draws no diagram of.
	mainVoicings := inferBarVoicings(tracks, masterBars, barFor, voiceBeats, duration, notes, barFill, barFillDurs, chords)
	infVoicings := inferBarVoicings(tracks, masterBars, barFor, voiceBeats, duration, notes, infFill, infFillDurs, chords)
	// diagrams for chords the dictionary doesn't cover (inferred names, or
	// entries without frets): lift the actual voicing from the tab itself.
	for nm, ch := range inferChordShapes(tracks, masterBars, barFor, voiceBeats, notes, infFill, chords) {
		chords[nm] = ch
	}

	// ---- sections (structure) ----
	var sections []Section
	cur := -1
	for bi, mb := range masterBars {
		name := ""
		hasName := false
		if sec := mb.SelectElement("Section"); sec != nil {
			name = text(sec.SelectElement("Text"))
			hasName = name != ""
		}
		if hasName || cur < 0 {
			label := name
			if label == "" {
				label = "Start"
			}
			sections = append(sections, Section{Name: label, StartBar: bi + 1, Bars: []Bar{}})
			cur = len(sections) - 1
		}
		bc := barFill[bi]
		if bc == nil {
			bc = []string{}
		}
		// per-bar time signature, so the grid + playback follow mid-song changes
		// (e.g. a 2/4 bar in a 4/4 song). 4/4 is the default and left empty.
		sig := findtext(mb, "Time")
		if sig == "4/4" {
			sig = ""
		}
		bar := Bar{Bar: bi + 1, Chords: bc, Durs: barFillDurs[bi], Sig: sig}
		if v := mainVoicings[bi]; v != nil {
			bar.TrackVoicings = v
		}
		// attach the inferred alternative only where it disagrees with the grid
		if hasMarked && !sameStrings(infFill[bi], bc) {
			bar.InfChords = infFill[bi]
			bar.InfDurs = infFillDurs[bi]
			if v := infVoicings[bi]; v != nil {
				bar.InfTrackVoicings = v
			}
		}
		sections[cur].Bars = append(sections[cur].Bars, bar)
	}

	// ---- attach lyrics to each section, by the bar each syllable sits in ----
	secStarts := make([]int, len(sections))
	for i, s := range sections {
		secStarts[i] = s.StartBar - 1
	}
	sectionIndex := func(bar int) int {
		i := bisectRightInt(secStarts, bar) - 1
		if i < 0 {
			return 0
		}
		return i
	}
	// first syllable offset per section, scanning syllables in (off,bar) order
	sort.Slice(vals, func(i, j int) bool {
		if vals[i].off != vals[j].off {
			return vals[i].off < vals[j].off
		}
		return vals[i].bar < vals[j].bar
	})
	firstOff := map[int]int{}
	for _, v := range vals {
		idx := sectionIndex(v.bar)
		if _, ok := firstOff[idx]; !ok {
			firstOff[idx] = v.off
		}
	}

	// Each section's lyric span is the block slice from its first syllable up to
	// the next section's first syllable. Every syllable already carries its bar, so
	// this partitions the text by section exactly — no line-snapping guesswork.
	type bound struct{ a, idx int }
	var bounds []bound
	for idx, a := range firstOff {
		bounds = append(bounds, bound{a, idx})
	}
	sort.Slice(bounds, func(i, j int) bool {
		if bounds[i].a != bounds[j].a {
			return bounds[i].a < bounds[j].a
		}
		return bounds[i].idx < bounds[j].idx
	})
	for j, bd := range bounds {
		a := bd.a
		b := len(block)
		if j+1 < len(bounds) {
			b = bounds[j+1].a
		}
		txt := strings.TrimRightFunc(string(block[a:b]), unicode.IsSpace)
		if strings.TrimSpace(txt) == "" {
			continue
		}

		// The chords for this section's lyrics are exactly its bar's chord changes
		// (same set/order as the grid), distributed over this section's syllables.
		idx := bd.idx
		startBar := sections[idx].StartBar - 1
		endBar := len(masterBars)
		if idx+1 < len(sections) {
			endBar = sections[idx+1].StartBar - 1
		}
		// Build the change list straight from the bar grid (barChords) so the
		// lyric chords are exactly the chords the grid shows for this section —
		// same count and order. Onset is the bar's start.
		var changes []chordEvent
		for bar := startBar; bar < endBar; bar++ {
			for _, nm := range barChords[bar] {
				changes = append(changes, chordEvent{barStart[bar], nm})
			}
		}
		// Syllables within this lyric segment, in time order.
		var syl []oo
		for _, p := range pairs {
			if a <= p.off && p.off < b {
				syl = append(syl, p)
			}
		}
		sort.Slice(syl, func(i, j int) bool { return syl[i].onset < syl[j].onset })

		// Anchor each change (in order) to the syllable nearest its onset, with a
		// monotonic two-pointer so positions only ever advance: this preserves the
		// change order exactly and assigns one distinct syllable per change (always
		// reserving enough syllables for the remaining changes).
		cleaned := []LyricChord{}
		n, m := len(syl), len(changes)
		ji := 0
		for ci, ch := range changes {
			if n == 0 {
				break
			}
			limit := n - (m - 1 - ci) // leave one syllable for each later change
			if limit <= ji {
				limit = ji + 1
			}
			if limit > n {
				limit = n
			}
			best := ji
			for k := ji; k < limit; k++ {
				if math.Abs(syl[k].onset-ch.onset) < math.Abs(syl[best].onset-ch.onset) {
					best = k
				}
			}
			cleaned = append(cleaned, LyricChord{Pos: syl[best].off - a, Chord: ch.name})
			ji = best + 1
			if ji > n-1 {
				ji = n - 1
			}
		}
		// Per-syllable bars (section-relative char offset -> real sung bar), from the
		// authoritative per-beat map. The karaoke highlight uses these directly, so a
		// late single phrase lights its actual bar rather than the section start.
		var syls []LyricSyl
		for _, v := range vals {
			if a <= v.off && v.off < b {
				syls = append(syls, LyricSyl{Pos: v.off - a, Bar: v.bar + 1}) // 0-based master bar -> 1-based grid bar
			}
		}
		sort.Slice(syls, func(i, j int) bool { return syls[i].Pos < syls[j].Pos })
		sections[bd.idx].Lyrics = &Lyrics{Text: txt, Chords: cleaned, Syls: syls}
	}

	// ---- signatures & tempo ----
	sigSet := map[string]struct{}{}
	for _, mb := range masterBars {
		sig := findtext(mb, "Time")
		if sig == "" {
			sig = "4/4"
		}
		sigSet[sig] = struct{}{}
	}

	var lyricTrack, chordTrack *string
	if vocalPos >= 0 {
		s := trackNames[vocalPos]
		lyricTrack = &s
	}
	if chordPos >= 0 {
		s := trackNames[chordPos]
		chordTrack = &s
	}

	return Song{
		Metadata: Metadata{
			Title:          strings.Trim(text(root.FindElement("./Score/Title")), `"`),
			Artist:         text(root.FindElement("./Score/Artist")),
			Album:          text(root.FindElement("./Score/Album")),
			TempoBPM:       firstTempo(root),
			TimeSignatures: sortedKeys(sigSet),
			Key:            songKey,
			Bars:           len(masterBars),
			LyricTrack:     lyricTrack,
			ChordTrack:     chordTrack,
			HasTab:         hasFrettedTrack(root),
		},
		Chords:   chords,
		Sections: sections,
	}, nil
}

// --- helpers used by ParseSong / ParseMetadata ---------------------------- //

func childList(root *etree.Element, tag string) []*etree.Element {
	el := root.SelectElement(tag)
	if el == nil {
		return nil
	}
	return el.ChildElements()
}

func trackOrNil(tracks []*etree.Element, pos int) *etree.Element {
	if pos < 0 || pos >= len(tracks) {
		return nil
	}
	return tracks[pos]
}

func collectChords(trackEl *etree.Element) (map[string]Chord, map[string]string) {
	out := map[string]Chord{}
	byID := map[string]string{}
	if trackEl == nil {
		return out, byID
	}
	for _, item := range trackEl.FindElements(".//Item") {
		ch := item.SelectElement("Chord")
		if ch == nil {
			continue
		}
		name := attr(item, "name")
		byID[attr(item, "id")] = name
		diag := item.SelectElement("Diagram")
		if diag != nil {
			sc := atoi(attr(diag, "stringCount"))
			base := atoi(attr(diag, "baseFret"))
			played := map[int]int{}
			for _, f := range diag.SelectElements("Fret") {
				played[atoi(attr(f, "string"))] = atoi(attr(f, "fret"))
			}
			// When baseFret > 0, GP stores fret values as an offset above it
			// (absolute = baseFret + value); when 0 the values are already
			// absolute. Normalise to absolute fret numbers.
			frets := make([]*int, sc)
			for s := 0; s < sc; s++ {
				if v, ok := played[s]; ok {
					vv := v
					if base > 0 && v > 0 {
						vv = base + v
					}
					frets[s] = &vv
				}
			}
			out[name] = Chord{Frets: frets, BaseFret: 0}
		} else {
			if _, ok := out[name]; !ok {
				out[name] = Chord{Frets: nil, BaseFret: 0}
			}
		}
	}
	return out, byID
}

func firstTempo(root *etree.Element) *int {
	for _, auto := range root.FindElements(".//Automation") {
		if text(auto.SelectElement("Type")) == "Tempo" {
			f := strings.Fields(text(auto.SelectElement("Value")))
			if len(f) > 0 {
				if v, err := strconv.ParseFloat(f[0], 64); err == nil {
					n := int(v)
					return &n
				}
			}
			return nil
		}
	}
	return nil
}

// firstKey reads the key signature from the first MasterBar that declares one
// and renders it as a human key name ("D Major", "A Minor"). "" when absent.
func firstKey(root *etree.Element) string {
	for _, mb := range childList(root, "MasterBars") {
		k := mb.SelectElement("Key")
		if k == nil {
			continue
		}
		return keyName(atoi(text(k.SelectElement("AccidentalCount"))), text(k.SelectElement("Mode")))
	}
	return ""
}

// keyName maps a signed accidental count (positive=sharps, negative=flats) and
// mode to a tonic name via the circle of fifths.
func keyName(acc int, mode string) string {
	sharpMajor := []string{"C", "G", "D", "A", "E", "B", "F#", "C#"}
	flatMajor := []string{"C", "F", "Bb", "Eb", "Ab", "Db", "Gb", "Cb"}
	sharpMinor := []string{"A", "E", "B", "F#", "C#", "G#", "D#", "A#"}
	flatMinor := []string{"A", "D", "G", "C", "F", "Bb", "Eb", "Ab"}
	minor := strings.EqualFold(mode, "Minor")
	at := func(tbl []string, i int) string {
		if i < 0 || i >= len(tbl) {
			return ""
		}
		return tbl[i]
	}
	var tonic string
	switch {
	case acc >= 0 && minor:
		tonic = at(sharpMinor, acc)
	case acc >= 0:
		tonic = at(sharpMajor, acc)
	case minor:
		tonic = at(flatMinor, -acc)
	default:
		tonic = at(flatMajor, -acc)
	}
	if tonic == "" {
		return ""
	}
	if minor {
		return tonic + " Minor"
	}
	return tonic + " Major"
}

func sortedKeys(m map[string]struct{}) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func bisectRightInt(a []int, x int) int {
	lo, hi := 0, len(a)
	for lo < hi {
		mid := (lo + hi) / 2
		if x < a[mid] {
			hi = mid
		} else {
			lo = mid + 1
		}
	}
	return lo
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// normWord lowercases a token and strips everything but letters, digits and
// apostrophes (so "Won-derin'," matches "wonderin'"). Used to align the parsed
// syllables against the track's reference line text for line-break placement.
func normWord(s string) string {
	var b strings.Builder
	for _, c := range strings.ToLower(s) {
		switch {
		case unicode.IsLetter(c) || unicode.IsDigit(c):
			b.WriteRune(c)
		case c == '\'' || c == '’':
			b.WriteByte('\'')
		}
	}
	return b.String()
}

// maxLCSCells bounds lcsPairs' table (about 32 MiB of ints); real lyrics are
// a few thousand syllables against a similar-length reference line.
const maxLCSCells = 4 << 20

// lcsPair is one aligned (our, ref) index.
type lcsPair struct{ our, ref int }

// lcsPairs returns the index pairs of a longest common subsequence between two
// sequences of lengths n and m, with eq reporting element equality.
// Both lengths come from the file, so the n*m table is capped: past maxLCSCells
// (a crafted score) the alignment is skipped rather than exhausting memory.
func lcsPairs(n, m int, eq func(a, b int) bool) []lcsPair {
	if n == 0 || m == 0 || n > maxLCSCells/m {
		return nil
	}
	dp := make([][]int, n+1)
	for i := range dp {
		dp[i] = make([]int, m+1)
	}
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			if eq(i, j) {
				dp[i][j] = dp[i+1][j+1] + 1
			} else if dp[i+1][j] >= dp[i][j+1] {
				dp[i][j] = dp[i+1][j]
			} else {
				dp[i][j] = dp[i][j+1]
			}
		}
	}
	var out []lcsPair
	i, j := 0, 0
	for i < n && j < m {
		switch {
		case eq(i, j):
			out = append(out, lcsPair{i, j})
			i++
			j++
		case dp[i+1][j] >= dp[i][j+1]:
			i++
		default:
			j++
		}
	}
	return out
}
