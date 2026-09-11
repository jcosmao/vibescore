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

var (
	stdTuning   = []int{40, 45, 50, 55, 59, 64}
	dropDTuning = []int{38, 45, 50, 55, 59, 64}
	bassTuning  = []int{28, 33, 38, 43}
)

type tabBeat struct {
	dur   float64 // quarter notes
	frets []int   // per string, -1 = not played; nil = rest
}

type tabPart struct {
	name, ref string
	tuning    []int
	beats     []tabBeat
}

// whole holds one fingering for the whole 4/4 bar.
func whole(frets ...int) []tabBeat { return []tabBeat{{4, frets}} }

// eighth strikes one fingering for an eighth note.
func eighth(frets ...int) tabBeat { return tabBeat{0.5, frets} }

// barVoicings runs inferBarVoicings on a one-bar score holding a single chord,
// with `dict` as the file's own chord diagrams.
func barVoicings(t *testing.T, chord string, dict map[string]Chord, parts []tabPart) []TrackVoicing {
	t.Helper()
	var tracksXML, notesXML strings.Builder
	bars := make([]*etree.Element, len(parts))
	beatsOf := map[*etree.Element][]*etree.Element{}
	nid := 0
	for i, p := range parts {
		pitches := make([]string, len(p.tuning))
		for j, v := range p.tuning {
			pitches[j] = strconv.Itoa(v)
		}
		fmt.Fprintf(&tracksXML, `<Track><Name>%s</Name><Instrument ref="%s"/><Property name="Tuning"><Pitches>%s</Pitches></Property></Track>`,
			p.name, p.ref, strings.Join(pitches, " "))
		bars[i] = etree.NewElement("Bar")
		for _, tb := range p.beats {
			var ids []string
			for s, f := range tb.frets {
				if f < 0 {
					continue
				}
				fmt.Fprintf(&notesXML, `<Note id="%d"><Property name="String"><String>%d</String></Property><Property name="Fret"><Fret>%d</Fret></Property></Note>`, nid, s, f)
				ids = append(ids, strconv.Itoa(nid))
				nid++
			}
			b := etree.NewElement("Beat")
			b.CreateElement("Rhythm").CreateAttr("ref", strconv.FormatFloat(tb.dur, 'f', -1, 64))
			b.CreateElement("Notes").SetText(strings.Join(ids, " "))
			beatsOf[bars[i]] = append(beatsOf[bars[i]], b)
		}
	}
	root, err := parseRoot([]byte("<GPIF><Tracks>" + tracksXML.String() + "</Tracks><Notes>" + notesXML.String() + "</Notes></GPIF>"))
	if err != nil {
		t.Fatal(err)
	}
	got := inferBarVoicings(childList(root, "Tracks"), []*etree.Element{etree.NewElement("MasterBar")},
		func(_ *etree.Element, pos int) *etree.Element { return bars[pos] },
		func(bar *etree.Element) []*etree.Element { return beatsOf[bar] },
		func(ref string) float64 { d, _ := strconv.ParseFloat(ref, 64); return d },
		indexByID(root, "Notes"),
		map[int][]string{0: {chord}}, map[int][]float64{0: {4}}, dict)
	if len(got[0]) == 0 {
		return nil // no track voiced the bar
	}
	if len(got[0]) != 1 {
		t.Fatalf("got %d chord slots, want 1", len(got[0]))
	}
	return got[0][0]
}

func checkVoicings(t *testing.T, got, want []TrackVoicing) {
	t.Helper()
	if indent(got) != indent(want) {
		t.Errorf("got %s\nwant %s", indent(got), indent(want))
	}
}

func TestInferBarVoicingsListsEveryGuitar(t *testing.T) {
	got := barVoicings(t, "A", nil, []tabPart{
		{"Rhythm Guitar", "e-gtr6", stdTuning, whole(-1, 0, 2, 2, 2, 0)},
		{"Lead Guitar", "e-gtr6", stdTuning, whole(5, 7, 7, 6, 5, 5)},
		{"Guitar 3", "e-gtr6", stdTuning, whole(-1, 0, 2, 2, 2, 0)},         // same as Rhythm: merged
		{"Drop D Guitar", "e-gtr6", dropDTuning, whole(-1, 0, 2, 2, 2, 0)},  // same frets, other tuning: apart
		{"Solo Guitar", "e-gtr6", stdTuning, whole(-1, -1, -1, -1, -1, 5)},  // single note: no chord
		{"Bass Guitar", "e-bass4", bassTuning, whole(5, 4, 2, -1)},          // spells A, but a bass
		{"Electric Piano", "s-gtr6", stdTuning, whole(-1, -1, 7, 6, 5, -1)}, // spells A, but guitars already do
	})
	// most notes first, like the tab's track picker: the 6-string Lead leads
	checkVoicings(t, got, []TrackVoicing{
		{Tracks: []string{"Lead Guitar"}, Frets: fretsOf(5, 7, 7, 6, 5, 5), Tuning: stdTuning},
		{Tracks: []string{"Rhythm Guitar", "Guitar 3"}, Frets: fretsOf(-1, 0, 2, 2, 2, 0), Tuning: stdTuning},
		{Tracks: []string{"Drop D Guitar"}, Frets: fretsOf(-1, 0, 2, 2, 2, 0), Tuning: dropDTuning},
	})
}

func TestInferBarVoicingsFallsBackToOneNonGuitarTrack(t *testing.T) {
	got := barVoicings(t, "A", nil, []tabPart{
		{"Rhythm Guitar", "e-gtr6", stdTuning, whole(-1, 0, -1, -1, -1, -1)}, // no chord
		{"Bass Guitar", "e-bass4", bassTuning, whole(5, 4, 2, -1)},           // never used
		{"Backing Vocal", "s-gtr6", stdTuning, whole(-1, -1, 5, 4, -1, -1)},  // struck, but G+B: a spelled part wins
		{"Electric Piano", "s-gtr6", stdTuning, whole(-1, -1, 7, 6, 5, -1)},
		{"Synth", "s-gtr6", stdTuning, whole(5, 7, 7, 6, 5, 5)}, // first match already taken
	})
	checkVoicings(t, got, []TrackVoicing{
		{Tracks: []string{"Electric Piano"}, Frets: fretsOf(-1, -1, 7, 6, 5, -1), Tuning: stdTuning},
	})
}

func TestInferBarVoicingsNoNonGuitarStandInOverAFileDiagram(t *testing.T) {
	// Heroes: the piano notes GP lays on guitar strings aren't a fingering, so the
	// file's own diagram for the chord beats them; nothing stands in
	got := barVoicings(t, "A", map[string]Chord{"A": {Frets: fretsOf(-1, 0, 2, 2, 2, 0)}}, []tabPart{
		{"Rhythm Guitar", "e-gtr6", stdTuning, whole(-1, 0, -1, -1, -1, -1)}, // no chord
		{"Electric Piano", "s-gtr6", stdTuning, whole(-1, -1, 7, 6, 5, -1)},
	})
	checkVoicings(t, got, nil)
}

func TestInferBarVoicingsKeepsAShapeActuallyStruck(t *testing.T) {
	// Communication Breakdown chorus: R+5 / R+6 dyads, then 5+b7 on the last
	// off-beat. No beat sounds the root with the b7, so the per-string union
	// 5-7-5 was never played; the rhythm's A7 stab really is struck at once.
	r5 := eighth(5, 7, -1, -1, -1, -1)
	r6 := eighth(5, 9, -1, -1, -1, -1)
	b7 := eighth(-1, 7, 5, -1, -1, -1)
	got := barVoicings(t, "A5", nil, []tabPart{
		{"Lead Guitar", "e-gtr6", stdTuning, []tabBeat{r5, r5, r6, r5, r5, r5, r6, b7}},
		{"Rhythm Guitar", "e-gtr6", stdTuning, []tabBeat{{3.5, nil}, eighth(5, 7, 5, 6, 5, 5)}},
	})
	checkVoicings(t, got, []TrackVoicing{
		{Tracks: []string{"Lead Guitar"}, Frets: fretsOf(5, 7, -1, -1, -1, -1), Tuning: stdTuning},
		{Tracks: []string{"Rhythm Guitar"}, Frets: fretsOf(5, 7, 5, 6, 5, 5), Tuning: stdTuning},
	})
}

func TestInferBarVoicingsShowsAStruckChordMissingTones(t *testing.T) {
	// Communication Breakdown chorus on B5: the rhythm stabs 5+b7+3 with no
	// root, still a chord it really strikes; so is a bare 5+b7 dyad. A stack
	// that spells B5 still wins over one that doesn't (the lead's own dyad).
	r5 := eighth(7, 9, -1, -1, -1, -1)
	got := barVoicings(t, "B5", nil, []tabPart{
		{"Lead Guitar", "e-gtr6", stdTuning, []tabBeat{r5, r5, r5, r5, r5, r5, r5, eighth(-1, 9, 7, -1, -1, -1)}},
		{"Rhythm Guitar", "e-gtr6", stdTuning, []tabBeat{{3.5, nil}, eighth(-1, 9, 7, 8, -1, -1)}},
		{"Solo Guitar", "e-gtr6", stdTuning, []tabBeat{{3.5, nil}, eighth(-1, 9, 7, -1, -1, -1)}},
		{"Melody Guitar", "e-gtr6", stdTuning, []tabBeat{{3.5, nil}, eighth(-1, -1, -1, -1, 7, -1)}}, // one note: no chord
	})
	checkVoicings(t, got, []TrackVoicing{
		{Tracks: []string{"Lead Guitar"}, Frets: fretsOf(7, 9, -1, -1, -1, -1), Tuning: stdTuning},
		{Tracks: []string{"Rhythm Guitar"}, Frets: fretsOf(-1, 9, 7, 8, -1, -1), Tuning: stdTuning},
		{Tracks: []string{"Solo Guitar"}, Frets: fretsOf(-1, 9, 7, -1, -1, -1), Tuning: stdTuning},
	})
}

func TestInferBarVoicingsUnionsAnArpeggio(t *testing.T) {
	// note by note, no stack spells Amaj7: the held position is the union
	got := barVoicings(t, "Amaj7", nil, []tabPart{
		{"Guitar", "e-gtr6", stdTuning, []tabBeat{
			{0.8, []int{-1, 0, -1, -1, -1, -1}}, {0.8, []int{-1, -1, 2, -1, -1, -1}},
			{0.8, []int{-1, -1, -1, 1, -1, -1}}, {0.8, []int{-1, -1, -1, -1, 2, -1}},
			{0.8, []int{-1, -1, -1, -1, -1, 0}},
		}},
	})
	checkVoicings(t, got, []TrackVoicing{
		{Tracks: []string{"Guitar"}, Frets: fretsOf(-1, 0, 2, 1, 2, 0), Tuning: stdTuning},
	})
}
