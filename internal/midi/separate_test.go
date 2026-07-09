package midi

import (
	"os"
	"testing"
)

// globalChans returns, per track, the set of global channels (16*port+nibble) the
// track uses, reading the port from any 0xFF 0x21 meta event.
func globalChans(t *testing.T, data []byte) []map[int]bool {
	t.Helper()
	tracks, ok := parseTracks(data)
	if !ok {
		t.Fatal("parseTracks failed")
	}
	out := make([]map[int]bool, len(tracks))
	for ti, evs := range tracks {
		port := 0
		for _, e := range evs {
			if len(e.b) >= 4 && e.b[0] == 0xFF && e.b[1] == 0x21 {
				port = int(e.b[3])
			}
		}
		set := map[int]bool{}
		for _, e := range evs {
			if st := e.b[0]; st >= 0x80 && st <= 0xEF {
				set[port*16+int(st&0x0F)] = true
			}
		}
		out[ti] = set
	}
	return out
}

func TestSeparateChannelsResolvesDrumCollision(t *testing.T) {
	raw, err := os.ReadFile("../../testdata/heroes.mid")
	if err != nil {
		t.Skipf("no sample: %v", err)
	}

	// Sanity: the sample has >=2 tracks using the channel-9 nibble (drums). Note:
	// heroes.mid already carries MIDI-port metas separating them, so this is a
	// regression guard for the pass output, not a raw-collision reproducer.
	tracks, _ := parseTracks(raw)
	ch9 := 0
	for _, evs := range tracks {
		for _, e := range evs {
			if st := e.b[0]; st >= 0x80 && st <= 0xEF && int(st&0x0F) == 9 {
				ch9++
				break
			}
		}
	}
	if ch9 < 2 {
		t.Fatalf("sample no longer has >=2 percussion tracks: %d", ch9)
	}

	out := SeparateChannels(raw)

	// note-ons must be preserved exactly (we only re-routed, not dropped, events).
	if a, b := countNoteOns(raw), countNoteOns(out); a != b {
		t.Fatalf("note-ons changed: %d -> %d", a, b)
	}

	// after separation no two tracks may share a global channel.
	after := globalChans(t, out)
	owner := map[int]int{}
	for ti, set := range after {
		for g := range set {
			if prev, dup := owner[g]; dup {
				t.Fatalf("global channel %d still shared by tracks %d and %d", g, prev, ti)
			}
			owner[g] = ti
		}
	}

	// both percussion tracks must remain on a drum channel (global%16 == 9).
	drums := 0
	for g := range owner {
		if g%16 == 9 {
			drums++
		}
	}
	if drums < 2 {
		t.Fatalf("expected >=2 independent drum channels, got %d", drums)
	}
	t.Logf("resolved: %d drum channels now independent", drums)
}

// one-note single-channel track body, wrapped as a full MTrk.
func mkTrack(ch byte) []byte {
	return []byte{
		'M', 'T', 'r', 'k', 0, 0, 0, 12,
		0x00, 0x90 | ch, 0x3C, 0x40,
		0x60, 0x80 | ch, 0x3C, 0x00,
		0x00, 0xFF, 0x2F, 0x00,
	}
}

func portsOf(t *testing.T, data []byte) []int {
	t.Helper()
	tracks, ok := parseTracks(data)
	if !ok {
		t.Fatal("parseTracks failed")
	}
	out := make([]int, len(tracks))
	for ti, evs := range tracks {
		out[ti] = -1
		for _, e := range evs {
			if len(e.b) >= 4 && e.b[0] == 0xFF && e.b[1] == 0x21 {
				out[ti] = int(e.b[3])
				break
			}
		}
	}
	return out
}

// Colliding MELODIC tracks must be remapped onto a free channel nibble of
// port 0 (not spilled to another port): the synth's per-channel outputs wrap
// modulo 16, so a ported twin would share the first track's audio output —
// pedal inserts and VU meters would hit both parts.
func TestSeparateChannelsRemapsToFreeNibble(t *testing.T) {
	data := []byte{'M', 'T', 'h', 'd', 0, 0, 0, 6, 0, 1, 0, 3, 0, 96}
	data = append(data, mkTrack(0)...)
	data = append(data, mkTrack(6)...)
	data = append(data, mkTrack(6)...)

	out := SeparateChannels(data)
	gc := globalChans(t, out)
	owner := map[int]int{}
	for ti, set := range gc {
		for g := range set {
			if prev, dup := owner[g]; dup {
				t.Fatalf("global channel %d still shared by tracks %d and %d", g, prev, ti)
			}
			owner[g] = ti
			if g >= 16 {
				t.Fatalf("melodic collision spilled to a port (global channel %d) instead of a free nibble", g)
			}
			if g%16 == 9 {
				t.Fatalf("melodic track remapped onto the percussion nibble")
			}
		}
	}
	for ti, p := range portsOf(t, out) {
		if p != 0 {
			t.Fatalf("track %d: want port meta 0, got %d", ti, p)
		}
	}
	if countNoteOns(out) != countNoteOns(data) {
		t.Fatalf("note-ons changed")
	}
}

// Two percussion tracks (nibble 9) can't be renibbled — the second must go to
// port 1, and every track carries an explicit port meta so spessasynth's
// first-appearance offset map stays deterministic (0->0, 1->16).
func TestSeparateChannelsPortFallbackForDrums(t *testing.T) {
	data := []byte{'M', 'T', 'h', 'd', 0, 0, 0, 6, 0, 1, 0, 2, 0, 96}
	data = append(data, mkTrack(9)...)
	data = append(data, mkTrack(9)...)

	out := SeparateChannels(data)
	ports := portsOf(t, out)
	if len(ports) != 2 || ports[0] != 0 || ports[1] != 1 {
		t.Fatalf("want port metas [0 1], got %v", ports)
	}
	gc := globalChans(t, out)
	if !gc[0][9] || !gc[1][25] {
		t.Fatalf("drum channels wrong: %v", gc)
	}
}

func TestSeparateChannelsNoOpWhenClean(t *testing.T) {
	// minimal single-track file (format 0): one channel, no collision -> unchanged.
	clean := []byte{
		'M', 'T', 'h', 'd', 0, 0, 0, 6, 0, 0, 0, 1, 0, 96,
		'M', 'T', 'r', 'k', 0, 0, 0, 8,
		0x00, 0x90, 0x3C, 0x40, // note on
		0x60, 0x80, 0x3C, 0x00, // note off
		0x00, 0xFF, 0x2F, 0x00, // end of track
	}
	// fix the track length header to the real body length
	clean[21] = byte(len(clean) - 22)
	out := SeparateChannels(clean)
	if string(out) != string(clean) {
		t.Fatalf("clean file was modified")
	}
}
