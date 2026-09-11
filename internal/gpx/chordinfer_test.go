package gpx

import (
	"fmt"
	"strconv"
	"strings"
	"testing"

	"github.com/beevik/etree"
)

func fretsOf(fs ...int) []*int {
	out := make([]*int, len(fs))
	for i, f := range fs {
		if f >= 0 {
			v := f
			out[i] = &v
		}
	}
	return out
}

func sameFrets(a, b []*int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if (a[i] == nil) != (b[i] == nil) || (a[i] != nil && *a[i] != *b[i]) {
			return false
		}
	}
	return true
}

var (
	stdTuning   = []int{40, 45, 50, 55, 59, 64}
	dropDTuning = []int{38, 45, 50, 55, 59, 64}
	bassTuning  = []int{28, 33, 38, 43}
)

type tabPart struct {
	name, ref string
	tuning    []int
	frets     []int // per string, -1 = not played
}

// barVoicings runs inferBarVoicings on a one-bar score where each part holds
// its frets for the whole bar under a single chord.
func barVoicings(t *testing.T, chord string, parts []tabPart) []TrackVoicing {
	t.Helper()
	var tracksXML, notesXML strings.Builder
	var beats []*etree.Element
	nid := 0
	for _, p := range parts {
		pitches := make([]string, len(p.tuning))
		for i, v := range p.tuning {
			pitches[i] = strconv.Itoa(v)
		}
		fmt.Fprintf(&tracksXML, `<Track><Name>%s</Name><Instrument ref="%s"/><Property name="Tuning"><Pitches>%s</Pitches></Property></Track>`,
			p.name, p.ref, strings.Join(pitches, " "))
		var ids []string
		for s, f := range p.frets {
			if f < 0 {
				continue
			}
			fmt.Fprintf(&notesXML, `<Note id="%d"><Property name="String"><String>%d</String></Property><Property name="Fret"><Fret>%d</Fret></Property></Note>`, nid, s, f)
			ids = append(ids, strconv.Itoa(nid))
			nid++
		}
		b := etree.NewElement("Beat")
		b.CreateElement("Rhythm").CreateAttr("ref", "whole")
		b.CreateElement("Notes").SetText(strings.Join(ids, " "))
		beats = append(beats, b)
	}
	root, err := parseRoot([]byte("<GPIF><Tracks>" + tracksXML.String() + "</Tracks><Notes>" + notesXML.String() + "</Notes></GPIF>"))
	if err != nil {
		t.Fatal(err)
	}
	got := inferBarVoicings(childList(root, "Tracks"), []*etree.Element{etree.NewElement("MasterBar")},
		func(_ *etree.Element, pos int) *etree.Element { return beats[pos] },
		func(b *etree.Element) []*etree.Element { return []*etree.Element{b} },
		func(string) float64 { return 4 },
		indexByID(root, "Notes"),
		map[int][]string{0: {chord}}, map[int][]float64{0: {4}})
	if len(got[0]) != 1 {
		t.Fatalf("got %d chord slots, want 1", len(got[0]))
	}
	return got[0][0]
}

func TestInferBarVoicingsListsEveryGuitar(t *testing.T) {
	got := barVoicings(t, "A", []tabPart{
		{"Rhythm Guitar", "e-gtr6", stdTuning, []int{-1, 0, 2, 2, 2, 0}},
		{"Lead Guitar", "e-gtr6", stdTuning, []int{5, 7, 7, 6, 5, 5}},
		{"Guitar 3", "e-gtr6", stdTuning, []int{-1, 0, 2, 2, 2, 0}},         // same as Rhythm: merged
		{"Drop D Guitar", "e-gtr6", dropDTuning, []int{-1, 0, 2, 2, 2, 0}},  // same frets, other tuning: apart
		{"Solo Guitar", "e-gtr6", stdTuning, []int{-1, -1, -1, -1, -1, 5}},  // single note: no chord
		{"Bass Guitar", "e-bass4", bassTuning, []int{5, 4, 2, -1}},          // spells A, but a bass
		{"Electric Piano", "s-gtr6", stdTuning, []int{-1, -1, 7, 6, 5, -1}}, // spells A, but guitars already do
	})
	want := []TrackVoicing{
		{Tracks: []string{"Rhythm Guitar", "Guitar 3"}, Frets: fretsOf(-1, 0, 2, 2, 2, 0), Tuning: stdTuning},
		{Tracks: []string{"Lead Guitar"}, Frets: fretsOf(5, 7, 7, 6, 5, 5), Tuning: stdTuning},
		{Tracks: []string{"Drop D Guitar"}, Frets: fretsOf(-1, 0, 2, 2, 2, 0), Tuning: dropDTuning},
	}
	if indent(got) != indent(want) {
		t.Errorf("got %s\nwant %s", indent(got), indent(want))
	}
}

func TestInferBarVoicingsFallsBackToOneNonGuitarTrack(t *testing.T) {
	got := barVoicings(t, "A", []tabPart{
		{"Rhythm Guitar", "e-gtr6", stdTuning, []int{-1, 0, -1, -1, -1, -1}}, // no chord
		{"Bass Guitar", "e-bass4", bassTuning, []int{5, 4, 2, -1}},           // never used
		{"Electric Piano", "s-gtr6", stdTuning, []int{-1, -1, 7, 6, 5, -1}},
		{"Synth", "s-gtr6", stdTuning, []int{5, 7, 7, 6, 5, 5}}, // first match already taken
	})
	want := []TrackVoicing{
		{Tracks: []string{"Electric Piano"}, Frets: fretsOf(-1, -1, 7, 6, 5, -1), Tuning: stdTuning},
	}
	if indent(got) != indent(want) {
		t.Errorf("got %s\nwant %s", indent(got), indent(want))
	}
}

func TestPowerChordVoicingKeepsOnlyRootAndFifth(t *testing.T) {
	cases := []struct {
		name       string
		frets, out []*int
	}{
		// Communication Breakdown chorus: the riff's last-eighth G on the D string
		{"A5", fretsOf(5, 7, 5, -1, -1, -1), fretsOf(5, 7, -1, -1, -1, -1)},
		{"B5", fretsOf(7, 9, 7, -1, -1, -1), fretsOf(7, 9, -1, -1, -1, -1)},
		// A C# E lifted for an A5: the third goes, root and fifth stay
		{"A5", fretsOf(-1, -1, 7, 6, 5, -1), fretsOf(-1, -1, 7, -1, 5, -1)},
		// other qualities keep every string
		{"A7", fretsOf(5, 7, 5, 6, 5, 5), fretsOf(5, 7, 5, 6, 5, 5)},
	}
	for _, c := range cases {
		if got := powerChordTones(c.name, c.frets, stdTuning); !sameFrets(got, c.out) {
			t.Errorf("%s %v: got %v, want %v", c.name, indent(c.frets), indent(got), indent(c.out))
		}
	}
}
