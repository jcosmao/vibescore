package gpx

import (
	"path/filepath"
	"testing"
)

func TestParseTab(t *testing.T) {
	dir := filepath.Join("..", "..", "testdata")
	tab, err := LoadTab(filepath.Join(dir, "david-bowie_heroes-official-2457982.gpx"))
	if err != nil {
		t.Fatalf("LoadTab: %v", err)
	}
	if len(tab.Tracks) == 0 {
		t.Fatal("expected at least one fretted track")
	}
	// Default (first) track must be a guitar, not a key/vocal that GP tuned like
	// a guitar, and never a GP helper track.
	first := tab.Tracks[0]
	if trackRank(first) != 0 {
		t.Errorf("first track should be a guitar, got %q (%s)", first.Name, first.Instrument)
	}
	for _, tr := range tab.Tracks {
		if isMetaTrack(tr.Name) {
			t.Errorf("meta track leaked into tab: %q", tr.Name)
		}
		if len(tr.Tuning) == 0 {
			t.Errorf("track %q has no tuning", tr.Name)
		}
	}
	// Beats must carry timeline + valid notes (string within the tuning's range).
	notes, rests := 0, 0
	for _, b := range first.Beats {
		if b.Dur <= 0 {
			t.Fatalf("non-positive beat duration in %q", first.Name)
		}
		if b.Rest {
			rests++
		}
		for _, n := range b.Notes {
			notes++
			if n.String < 0 || n.String >= len(first.Tuning) {
				t.Errorf("string index %d out of range for %d-string track", n.String, len(first.Tuning))
			}
			if n.Fret < 0 {
				t.Errorf("negative fret %d", n.Fret)
			}
		}
	}
	if notes == 0 {
		t.Errorf("first track %q has no notes", first.Name)
	}
	t.Logf("first track %q: %d beats, %d notes, %d rests, %d strings",
		first.Name, len(first.Beats), notes, rests, len(first.Tuning))
}

// Techniques read from the real fixtures: Heroes has hammer-ons, bends and
// slides on its guitars, Rebel Rebel palm mutes.
func TestParseTabTechniques(t *testing.T) {
	dir := filepath.Join("..", "..", "testdata")
	count := func(f string) map[string]int {
		tab, err := LoadTab(filepath.Join(dir, f))
		if err != nil {
			t.Fatalf("LoadTab %s: %v", f, err)
		}
		c := map[string]int{}
		for _, tr := range tab.Tracks {
			for _, b := range tr.Beats {
				for _, n := range b.Notes {
					if n.Hopo {
						c["hopo"]++
					}
					if n.Slide != 0 {
						c["slide"]++
					}
					if n.PalmMute {
						c["pm"]++
					}
					if n.Bend != nil {
						c["bend"]++
						if n.Bend.Dest < 0 || n.Bend.Dest > 400 || n.Bend.Middle > 400 {
							t.Errorf("%s: bend out of range %+v", f, *n.Bend)
						}
					}
				}
			}
		}
		return c
	}
	h := count("david-bowie_heroes-official-2457982.gpx")
	for _, k := range []string{"hopo", "slide", "bend"} {
		if h[k] == 0 {
			t.Errorf("heroes: no %s parsed (%v)", k, h)
		}
	}
	if r := count("david-bowie_rebel-rebel-official-2085319.gpx"); r["pm"] == 0 {
		t.Errorf("rebel rebel: no palm mute parsed (%v)", r)
	}
}

// A grace note takes no time: the beat it ornaments keeps its own onset, and
// the per-note techniques come through.
func TestParseTabGraceAndFlags(t *testing.T) {
	doc := []byte(`<GPIF>
<MasterBars><MasterBar><Bars>0</Bars></MasterBar></MasterBars>
<Tracks><Track id="0"><Name>Guitar</Name><Instrument ref="e-gtr6"/>
  <Properties><Property name="Tuning"><Pitches>40 45 50 55 59 64</Pitches></Property></Properties></Track></Tracks>
<Bars><Bar id="0"><Voices>0 -1 -1 -1</Voices></Bar></Bars>
<Voices><Voice id="0"><Beats>0 1 2</Beats></Voice></Voices>
<Beats>
  <Beat id="0"><GraceNotes>BeforeBeat</GraceNotes><Rhythm ref="1"/><Notes>0</Notes></Beat>
  <Beat id="1"><Legato origin="true" destination="false"/><Rhythm ref="0"/><Notes>1</Notes></Beat>
  <Beat id="2"><Rhythm ref="0"/><Notes>2</Notes></Beat>
</Beats>
<Notes>
  <Note id="0"><Properties><Property name="String"><String>2</String></Property><Property name="Fret"><Fret>4</Fret></Property></Properties></Note>
  <Note id="1"><Vibrato>Wide</Vibrato><Accent>8</Accent><LetRing/><Properties>
    <Property name="String"><String>2</String></Property><Property name="Fret"><Fret>5</Fret></Property>
    <Property name="HopoOrigin"><Enable/></Property><Property name="Slide"><Flags>18</Flags></Property>
    <Property name="Bended"><Enable/></Property><Property name="BendOriginValue"><Float>0</Float></Property>
    <Property name="BendMiddleValue"><Float>100</Float></Property><Property name="BendDestinationValue"><Float>0</Float></Property>
    <Property name="HarmonicType"><HType>Artificial</HType></Property><Property name="Tapped"><Enable/></Property>
    <Property name="PalmMuted"><Enable/></Property></Properties></Note>
  <Note id="2"><Properties><Property name="String"><String>2</String></Property><Property name="Fret"><Fret>7</Fret></Property></Properties></Note>
</Notes>
<Rhythms><Rhythm id="0"><NoteValue>Quarter</NoteValue></Rhythm><Rhythm id="1"><NoteValue>16th</NoteValue></Rhythm></Rhythms>
</GPIF>`)
	tab, err := gpifParser{}.ParseTab(doc)
	if err != nil {
		t.Fatal(err)
	}
	if len(tab.Tracks) != 1 || len(tab.Tracks[0].Beats) != 3 {
		t.Fatalf("want 1 track of 3 beats, got %+v", tab.Tracks)
	}
	b := tab.Tracks[0].Beats
	if !b[0].Grace || b[0].Start != 0 || b[1].Start != 0 || b[2].Start != 1 {
		t.Errorf("grace must take no time: starts %v %v %v grace=%v", b[0].Start, b[1].Start, b[2].Start, b[0].Grace)
	}
	if !b[1].Legato || b[2].Legato {
		t.Errorf("legato origin on beat 1 only, got %v %v", b[1].Legato, b[2].Legato)
	}
	n := b[1].Notes[0]
	want := TabNote{String: 2, Fret: 5, Slide: 18, PalmMute: true, LetRing: true, Hopo: true,
		Bend: &TabBend{Origin: 0, Middle: 100, Dest: 0}, Vibrato: "wide", Harmonic: "artificial", Tapped: true, Accent: 8}
	if n.Bend == nil || *n.Bend != *want.Bend {
		t.Errorf("bend: got %+v", n.Bend)
	}
	n.Bend, want.Bend = nil, nil
	if n != want {
		t.Errorf("note flags:\n got %+v\nwant %+v", n, want)
	}
}
