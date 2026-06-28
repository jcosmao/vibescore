package gpx

import (
	"math"
	"sort"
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
	for _, f := range fields(text(p)) {
		out = append(out, atoi(f))
	}
	return out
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
	if n.FindElement(".//Property[@name='Slide']") != nil {
		note.Slide = true
	}
	return note, true
}

// ParseTab extracts per-track tablature (string/fret per beat on the song's master
// timeline). Only fretted tracks (those with a tuning) that actually carry notes
// are returned. Beat onsets/durations are in quarter notes, bar-relative, on the
// same master-bar numbering as the chord grid, so the UI can map them to playback
// time via the existing per-bar time map.
func (gpifParser) ParseTab(doc []byte) (Tab, error) {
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

	var tab Tab
	for pos, tr := range tracks {
		tuning := trackTuning(tr)
		name := text(tr.SelectElement("Name"))
		if len(tuning) == 0 || isMetaTrack(name) {
			continue // not a fretted track (or a GP helper track like @$Chords$@)
		}
		tt := TabTrack{
			Name:       name,
			Instrument: attr(tr.SelectElement("Instrument"), "ref"),
			Tuning:     tuning,
			Capo:       trackCapo(tr),
		}
		anyNote := false
		for bi, mb := range masterBars {
			off := 0.0
			for _, b := range voiceBeats(barFor(mb, pos)) {
				dur := duration(attr(b.SelectElement("Rhythm"), "ref"))
				tb := TabBeat{Bar: bi, Start: off, Dur: dur}
				for _, nid := range fields(findtext(b, "Notes")) {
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
				off += dur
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
	return tab, nil
}

// isMetaTrack flags GP helper tracks (e.g. "@$Chords$@", "@$Strumming$@") that
// aren't real instruments.
func isMetaTrack(name string) bool { return strings.HasPrefix(name, "@$") }

// trackRank orders tracks for the default selection: guitars first, then bass,
// then everything else (keys/vocals that GP tuned like a guitar). Ranked by NAME
// only — GP gives most non-guitar tracks the "s-gtr6" instrument ref, so the ref
// is useless here. "Bass Guitar" contains both words, so bass is checked first.
func trackRank(t TabTrack) int {
	n := strings.ToLower(t.Name)
	switch {
	case strings.Contains(n, "bass"):
		return 1
	case strings.Contains(n, "guitar") || strings.Contains(n, "gtr"):
		return 0
	default:
		return 2
	}
}

func tabNoteCount(t TabTrack) int {
	n := 0
	for _, b := range t.Beats {
		n += len(b.Notes)
	}
	return n
}

// hasFrettedTrack reports whether any non-helper track has a tuning (the
// lightweight has_tab flag, without parsing every beat).
func hasFrettedTrack(root *etree.Element) bool {
	for _, tr := range childList(root, "Tracks") {
		if len(trackTuning(tr)) > 0 && !isMetaTrack(text(tr.SelectElement("Name"))) {
			return true
		}
	}
	return false
}
