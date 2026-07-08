package midi

import "testing"

func TestStrumRollsChords(t *testing.T) {
	// two 4-note chords on channel 0, a quarter apart (division 96)
	chord := func(delay byte) []byte {
		return []byte{
			delay, 0x90, 40, 80,
			0x00, 0x90, 45, 80,
			0x00, 0x90, 50, 80,
			0x00, 0x90, 55, 80,
			0x60, 0x80, 40, 0,
			0x00, 0x80, 45, 0,
			0x00, 0x80, 50, 0,
			0x00, 0x80, 55, 0,
		}
	}
	body := append(chord(0), chord(0)...)
	body = append(body, 0x00, 0xFF, 0x2F, 0x00)
	data := buildSMF(body)

	out := data
	tracks, ok := parseTracks(out)
	if !ok {
		t.Fatal("parse")
	}
	strumTrack(&tracks[0], 96)

	// collect note-on ticks per chord
	var ons []smfEvent
	for _, e := range tracks[0] {
		if e.b[0]&0xF0 == 0x90 && e.b[2] > 0 {
			ons = append(ons, e)
		}
	}
	if len(ons) != 8 {
		t.Fatalf("expected 8 note-ons, got %d", len(ons))
	}
	c1, c2 := ons[:4], ons[4:]
	// chord 1: downstroke — low key first, ticks strictly increasing
	for i := 1; i < 4; i++ {
		if c1[i].tick <= c1[i-1].tick {
			t.Fatalf("chord 1 not rolled: ticks %v", []int{c1[0].tick, c1[1].tick, c1[2].tick, c1[3].tick})
		}
	}
	if c1[0].b[1] != 40 {
		t.Fatalf("downstroke should start at the lowest string, got key %d", c1[0].b[1])
	}
	// chord 2 follows within a quarter: upstroke — the FIRST sounding note is the highest key
	first := c2[0]
	for _, e := range c2 {
		if e.tick < first.tick {
			first = e
		}
	}
	if first.b[1] != 55 {
		t.Fatalf("second chord should be an upstroke (highest first), got key %d", first.b[1])
	}
	// every shifted on must still precede its off (tick 0x60 after chord start)
	for _, e := range ons {
		if e.tick >= 96+96 { // both offs are well past any allowed shift; sanity only
			t.Fatalf("note-on shifted past its off: %d", e.tick)
		}
	}
}

func TestStrumLeavesDrumsAndSmallGroups(t *testing.T) {
	body := []byte{
		// dyad on ch 0 (2 notes: untouched)
		0x00, 0x90, 40, 80,
		0x00, 0x90, 47, 80,
		// drum triple on ch 9 (untouched)
		0x00, 0x99, 36, 90,
		0x00, 0x99, 38, 90,
		0x00, 0x99, 42, 90,
		0x60, 0x80, 40, 0,
		0x00, 0x80, 47, 0,
		0x00, 0x89, 36, 0,
		0x00, 0x89, 38, 0,
		0x00, 0x89, 42, 0,
		0x00, 0xFF, 0x2F, 0x00,
	}
	data := buildSMF(body)
	tracks, ok := parseTracks(data)
	if !ok {
		t.Fatal("parse")
	}
	strumTrack(&tracks[0], 96)
	for _, e := range tracks[0] {
		if e.b[0]&0xF0 == 0x90 && e.b[2] > 0 && e.tick != 0 {
			t.Fatalf("dyad or drum hit was shifted (key %d tick %d)", e.b[1], e.tick)
		}
	}
}
