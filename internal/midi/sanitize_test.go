package midi

import "testing"

// smf builds a one-track SMF (format 1, division 480) from a raw track body.
func smf(body []byte) []byte {
	out := []byte{'M', 'T', 'h', 'd', 0, 0, 0, 6, 0, 1, 0, 1, 1, 0xE0}
	out = append(out, 'M', 'T', 'r', 'k',
		byte(len(body)>>24), byte(len(body)>>16), byte(len(body)>>8), byte(len(body)))
	return append(out, body...)
}

// A clean file must pass through Sanitize byte-for-byte.
func TestSanitizeCleanUnchanged(t *testing.T) {
	body := []byte{
		0x00, 0x90, 0x3C, 0x40, // t=0   note-on C
		0x60, 0x80, 0x3C, 0x40, // t=96  note-off C
		0x00, 0x90, 0x3E, 0x40, // t=96  note-on D
		0x60, 0x80, 0x3E, 0x40, // t=192 note-off D
		0x00, 0xFF, 0x2F, 0x00, // end of track
	}
	in := smf(body)
	out := Sanitize(in)
	if string(out) != string(in) {
		t.Fatalf("clean file altered by Sanitize\n in=% X\nout=% X", in, out)
	}
}

// A junk byte-burst mid-track (as MuseScore emits for some whammy-bend dives)
// desyncs a strict parser; Sanitize must resync, keep the surrounding events at
// correct ticks, and yield a spec-valid file.
func TestSanitizeResyncsJunkBurst(t *testing.T) {
	body := []byte{
		0x00, 0x90, 0x3C, 0x40, // t=0   note-on C
		0x60, 0x80, 0x3C, 0x40, // t=96  note-off C
		0x00, 0xFD, 0xEB, 0xF4, // junk: 0xFD undefined status + high-bit data
		0x00, 0x90, 0x3E, 0x40, // t=96  note-on D  (must survive)
		0x60, 0x80, 0x3E, 0x40, // t=192 note-off D
		0x00, 0xFF, 0x2F, 0x00, // end of track
	}
	in := smf(body)

	// Precondition: the strict parser chokes on the corruption.
	if _, ok := parseTracks(in); ok {
		t.Fatal("strict parseTracks unexpectedly accepted the corrupt input")
	}

	out := Sanitize(in)

	// Postcondition: sanitized output is strictly parseable and both notes remain.
	tracks, ok := parseTracks(out)
	if !ok {
		t.Fatalf("Sanitize output still unparseable: % X", out)
	}
	if countNoteOns(out) != 2 {
		t.Fatalf("want 2 note-ons after sanitize, got %d", countNoteOns(out))
	}
	// The last real event must sit at t=192, not blown out to a phantom tick.
	var maxTick int
	for _, e := range tracks[0] {
		if e.tick > maxTick {
			maxTick = e.tick
		}
	}
	if maxTick != 192 {
		t.Fatalf("want maxTick=192, got %d (junk desync leaked into timing)", maxTick)
	}
}
