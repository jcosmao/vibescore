package gpx

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"

	"github.com/beevik/etree"
)

// trackTuning reads a track's string tuning (MIDI pitches, low string first) from
// its `Tuning` property. An empty result means the track is not a fretted/stringed
// track (no tablature).
func trackTuning(track *etree.Element) []int {
	p := track.FindElement(".//Property[@name='Tuning']/Pitches")
	if p == nil {
		return nil
	}
	var out []int
	for _, f := range strings.Fields(text(p)) {
		out = append(out, atoi(f))
	}
	return out
}

// trackColor reads a track's GP colour ("<Color>r g b</Color>") as "#rrggbb",
// "" if absent.
func trackColor(track *etree.Element) string {
	c := track.SelectElement("Color")
	if c == nil {
		return ""
	}
	parts := strings.Fields(text(c))
	if len(parts) < 3 {
		return ""
	}
	return fmt.Sprintf("#%02x%02x%02x", atoi(parts[0])&0xff, atoi(parts[1])&0xff, atoi(parts[2])&0xff)
}

// trackCapo reads a track's capo fret (0 if none).
func trackCapo(track *etree.Element) int {
	if c := track.FindElement(".//Property[@name='CapoFret']/Fret"); c != nil {
		return atoi(text(c))
	}
	if c := track.SelectElement("Capo"); c != nil {
		return atoi(text(c))
	}
	return 0
}

// parseTabNote extracts a fretted note (string + fret + flags). ok is false when
// the note has no string/fret (e.g. a rest placeholder) and should be skipped.
func parseTabNote(n *etree.Element) (TabNote, bool) {
	sp := n.FindElement(".//Property[@name='String']/String")
	fp := n.FindElement(".//Property[@name='Fret']/Fret")
	if sp == nil || fp == nil {
		return TabNote{}, false
	}
	note := TabNote{String: atoi(text(sp)), Fret: atoi(text(fp))}
	if tie := n.SelectElement("Tie"); tie != nil && attr(tie, "destination") == "true" {
		note.Tie = true
	}
	if n.FindElement(".//Property[@name='Muted']") != nil {
		note.Dead = true
	}
	if f := n.FindElement(".//Property[@name='Slide']/Flags"); f != nil {
		note.Slide = atoi(text(f))
	}
	note.PalmMute = n.FindElement(".//Property[@name='PalmMuted']") != nil
	note.LetRing = n.SelectElement("LetRing") != nil
	note.Hopo = n.FindElement(".//Property[@name='HopoOrigin']") != nil
	note.Tapped = n.FindElement(".//Property[@name='Tapped']") != nil || n.FindElement(".//Property[@name='LeftHandTapped']") != nil
	note.Vibrato = strings.ToLower(text(n.SelectElement("Vibrato")))
	note.Accent = atoi(text(n.SelectElement("Accent")))
	if h := n.FindElement(".//Property[@name='HarmonicType']/HType"); h != nil {
		note.Harmonic = strings.ToLower(text(h))
	} else if n.FindElement(".//Property[@name='Harmonic']") != nil {
		note.Harmonic = "natural"
	}
	if n.FindElement(".//Property[@name='Bended']") != nil {
		val := func(name string) float64 {
			v, _ := strconv.ParseFloat(text(n.FindElement(".//Property[@name='"+name+"']/Float")), 64)
			return v
		}
		b := &TabBend{Origin: val("BendOriginValue"), Dest: val("BendDestinationValue")}
		b.Middle = b.Dest
		if n.FindElement(".//Property[@name='BendMiddleValue']") != nil {
			b.Middle = val("BendMiddleValue")
		}
		if b.Origin > 0 || b.Middle > 0 || b.Dest > 0 {
			note.Bend = b
		}
	}
	return note, true
}

// parseTab extracts per-track tablature (string/fret per beat on the song's master
// timeline). Only fretted tracks (those with a tuning) that actually carry notes
// are returned. Beat onsets/durations are in quarter notes, bar-relative, on the
// same master-bar numbering as the chord grid, so the UI can map them to playback
// time via the existing per-bar time map.
func parseTab(doc []byte) (Tab, error) {
	root, err := parseRoot(doc)
	if err != nil {
		return Tab{}, err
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
			bl := strings.Fields(findtext(v, "Beats"))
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

	var tab Tab
	for pos, tr := range tracks {
		tuning := trackTuning(tr)
		name := text(tr.SelectElement("Name"))
		ref := attr(tr.SelectElement("Instrument"), "ref")
		// Any track with a string model can be drawn as a tab — GP assigns keys
		// (piano/organ/synth) a guitar tuning with real string/fret data, and
		// showing those parts on the staff is useful. Only the GP helper tracks
		// (@$Chords$@ / @$Strumming$@) are skipped; ordering below still puts
		// real guitars first.
		if len(tuning) == 0 || isMetaTrack(name) {
			continue
		}
		tt := TabTrack{
			Name:       name,
			Instrument: ref,
			Color:      trackColor(tr),
			IsBass:     isBassTrack(name, ref),
			Tuning:     tuning,
			Capo:       trackCapo(tr),
		}
		anyNote := false
		for bi, mb := range masterBars {
			off := 0.0
			for _, b := range voiceBeats(barFor(mb, pos)) {
				dur := duration(attr(b.SelectElement("Rhythm"), "ref"))
				tb := TabBeat{Bar: bi, Start: off, Dur: dur, Grace: b.SelectElement("GraceNotes") != nil}
				if lg := b.SelectElement("Legato"); lg != nil && attr(lg, "origin") == "true" {
					tb.Legato = true
				}
				for _, nid := range strings.Fields(findtext(b, "Notes")) {
					nn := notes[nid]
					if nn == nil {
						continue
					}
					if note, ok := parseTabNote(nn); ok {
						tb.Notes = append(tb.Notes, note)
					}
				}
				if len(tb.Notes) == 0 {
					tb.Rest = true
				} else {
					anyNote = true
				}
				tt.Beats = append(tt.Beats, tb)
				if !tb.Grace {
					off += dur
				}
			}
		}
		if anyNote {
			tab.Tracks = append(tab.Tracks, tt)
		}
	}
	// Order so the default (first) is a real guitar, then bass, then the rest
	// (GP gives vocals/keys a guitar tuning too, so they land here); tie-break by
	// note count. Stable to keep the score's track order within a rank.
	sort.SliceStable(tab.Tracks, func(i, j int) bool {
		ri, rj := trackRank(tab.Tracks[i]), trackRank(tab.Tracks[j])
		if ri != rj {
			return ri < rj
		}
		return tabNoteCount(tab.Tracks[i]) > tabNoteCount(tab.Tracks[j])
	})

	tab.Lyrics = parseTabLyrics(tracks, masterBars, barFor, voiceBeats, duration, notes)
	return tab, nil
}

// parseTabLyrics extracts sung syllables (bar + bar-relative onset + text) from
// the track that carries lyrics, on the same master-bar timeline as the tracks,
// so the UI can align lyrics under the tab. Mirrors parseSong's vocal handling.
func parseTabLyrics(
	tracks, masterBars []*etree.Element,
	barFor func(*etree.Element, int) *etree.Element,
	voiceBeats func(*etree.Element) []*etree.Element,
	duration func(string) float64,
	notes map[string]*etree.Element,
) []TabLyric {
	// Find the lyric-bearing track: the one whose beats hold the most words.
	vocalPos, best := -1, 0
	for ti := range tracks {
		n := 0
		for _, mb := range masterBars {
			for _, b := range voiceBeats(barFor(mb, ti)) {
				if b != nil && b.FindElement(".//Lyrics") != nil {
					n++
				}
			}
		}
		if n > best {
			best, vocalPos = n, ti
		}
	}
	if vocalPos < 0 {
		return nil
	}
	// Pick the <Line> index that actually holds the words.
	lineIdx, counts := 0, map[int]int{}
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
	bc := -1
	for i, c := range counts {
		if c > bc {
			bc, lineIdx = c, i
		}
	}
	beatChunk := func(b *etree.Element) string {
		ly := b.SelectElement("Lyrics")
		if ly == nil {
			return ""
		}
		lines := ly.SelectElements("Line")
		if lineIdx >= len(lines) {
			return ""
		}
		return strings.TrimSpace(lines[lineIdx].Text())
	}
	tieDest := func(b *etree.Element) bool {
		for _, nid := range strings.Fields(findtext(b, "Notes")) {
			if nn := notes[nid]; nn != nil {
				if tie := nn.SelectElement("Tie"); tie != nil && attr(tie, "destination") == "true" {
					return true
				}
			}
		}
		return false
	}
	var raw []TabLyric
	for bi, mb := range masterBars {
		off := 0.0
		for _, b := range voiceBeats(barFor(mb, vocalPos)) {
			if b == nil {
				continue
			}
			d := duration(attr(b.SelectElement("Rhythm"), "ref"))
			if findtext(b, "Notes") != "" && !tieDest(b) {
				if c := beatChunk(b); c != "" {
					raw = append(raw, TabLyric{Bar: bi, Start: off, Text: c})
				}
			}
			off += d
		}
	}
	// Join hyphen-glued syllables into whole words ("pro-" + "mise" -> "promise"),
	// placed at the FIRST syllable's bar/onset: real words keep the tab's lyric
	// lane readable instead of a trail of chopped chunks.
	var out []TabLyric
	for i := 0; i < len(raw); {
		t := raw[i].Text
		j := i + 1
		for j < len(raw) && (strings.HasSuffix(t, "-") || strings.HasPrefix(raw[j].Text, "-")) {
			t = strings.TrimSuffix(t, "-") + strings.TrimPrefix(raw[j].Text, "-")
			j++
		}
		out = append(out, TabLyric{Bar: raw[i].Bar, Start: raw[i].Start, Text: t})
		i = j
	}
	return out
}

// isMetaTrack flags GP helper tracks (e.g. "@$Chords$@", "@$Strumming$@").
func isMetaTrack(name string) bool { return strings.HasPrefix(name, "@$") }

// trackIsPercussion reports whether a track plays on the GM percussion channel
// (MIDI channel 10, zero-based 9). Drum/percussion notes carry no harmony, so
// they must never feed chord inference — otherwise a drum pattern (or any score
// whose drum track happens to export a tuning) invents a chord grid from
// nowhere. Most drum tracks also lack a tuning and drop out that way, but the
// channel is the authoritative signal.
func trackIsPercussion(track *etree.Element) bool {
	if c := track.FindElement(".//PrimaryChannel"); c != nil {
		return atoi(text(c)) == 9
	}
	return false
}

// isBassTrack / isGuitarOrBass classify a track. GP gives EVERY track a guitar
// tuning and most non-guitars the shared "s-gtr6" instrument ref, so a guitar is
// recognised by its name (or an explicit electric/acoustic guitar ref), never by
// the generic ref alone; bass is recognised by "bass" in either name or ref.
func isBassTrack(name, ref string) bool {
	n := strings.ToLower(name + " " + ref)
	return strings.Contains(n, "bass")
}

func isGuitarOrBass(name, ref string) bool {
	if isMetaTrack(name) {
		return false
	}
	if isBassTrack(name, ref) {
		return true
	}
	n := strings.ToLower(name)
	r := strings.ToLower(ref)
	// guitar by name, or an explicit electric/acoustic guitar ref (not the generic
	// "s-gtr6" default that GP also assigns to vocals/keys).
	return strings.Contains(n, "guitar") || strings.Contains(n, "gtr") ||
		strings.HasPrefix(r, "e-gtr") || strings.HasPrefix(r, "a-gtr")
}

// trackRank orders tracks for display: guitars first, then bass.
func trackRank(t TabTrack) int {
	if isGuitarOrBass(t.Name, t.Instrument) {
		if t.IsBass {
			return 1
		}
		return 0
	}
	return 2 // keys/vocals and other string-modelled parts come after
}

func tabNoteCount(t TabTrack) int {
	n := 0
	for _, b := range t.Beats {
		n += len(b.Notes)
	}
	return n
}

// hasFrettedTrack reports whether any guitar/bass track exists (the lightweight
// has_tab flag, without parsing every beat).
func hasFrettedTrack(root *etree.Element) bool {
	for _, tr := range childList(root, "Tracks") {
		if len(trackTuning(tr)) == 0 {
			continue
		}
		if isGuitarOrBass(text(tr.SelectElement("Name")), attr(tr.SelectElement("Instrument"), "ref")) {
			return true
		}
	}
	return false
}
