package midi

import "testing"

// buildSMF assembles a format-1 file from raw track bodies (without MTrk headers).
func buildSMF(bodies ...[]byte) []byte {
	out := []byte{'M', 'T', 'h', 'd', 0, 0, 0, 6, 0, 1, 0, byte(len(bodies)), 0, 96}
	for _, body := range bodies {
		out = append(out, 'M', 'T', 'r', 'k',
			byte(len(body)>>24), byte(len(body)>>16), byte(len(body)>>8), byte(len(body)))
		out = append(out, body...)
	}
	return out
}

// rpnEvents extracts (controller, value) pairs of channel ch from the file.
func ccEvents(t *testing.T, data []byte, ch byte) [][2]byte {
	t.Helper()
	tracks, ok := parseTracks(data)
	if !ok {
		t.Fatal("parseTracks failed")
	}
	var out [][2]byte
	for _, evs := range tracks {
		for _, e := range evs {
			if len(e.b) >= 3 && e.b[0] == 0xB0|ch {
				out = append(out, [2]byte{e.b[1], e.b[2]})
			}
		}
	}
	return out
}

func TestEnsureBendRangeInjectsRPN(t *testing.T) {
	body := []byte{
		0x00, 0xE0, 0x00, 0x50, // pitch bend on ch 2... (0xE0|2 below)
		0x00, 0x90, 0x3C, 0x40,
		0x60, 0x80, 0x3C, 0x00,
		0x00, 0xFF, 0x2F, 0x00,
	}
	body[1] = 0xE2 // bend on channel 2
	body[5] = 0x92
	body[9] = 0x82
	data := buildSMF(body)

	out := EnsureBendRange(data, 12)
	ccs := ccEvents(t, out, 2)
	want := [][2]byte{{101, 0}, {100, 0}, {6, 12}, {38, 0}, {101, 127}, {100, 127}}
	if len(ccs) < len(want) {
		t.Fatalf("RPN not injected: got %v", ccs)
	}
	for i, w := range want {
		if ccs[i] != w {
			t.Fatalf("cc %d = %v, want %v (all: %v)", i, ccs[i], w, ccs)
		}
	}
	if countNoteOns(out) != countNoteOns(data) {
		t.Fatalf("note-ons changed")
	}
}

func TestEnsureBendRangeRespectsExistingRPN(t *testing.T) {
	body := []byte{
		0x00, 0xB2, 101, 0, // RPN select 0,0 on ch 2
		0x00, 0xB2, 100, 0,
		0x00, 0xB2, 6, 4, // bend range already declared: 4 semitones
		0x00, 0xE2, 0x00, 0x50,
		0x00, 0xFF, 0x2F, 0x00,
	}
	data := buildSMF(body)
	out := EnsureBendRange(data, 12)
	if string(out) != string(data) {
		t.Fatalf("file with an explicit bend range was modified")
	}
}

func TestEnsureBendRangeNoBendsNoOp(t *testing.T) {
	body := []byte{
		0x00, 0x90, 0x3C, 0x40,
		0x60, 0x80, 0x3C, 0x00,
		0x00, 0xFF, 0x2F, 0x00,
	}
	data := buildSMF(body)
	if out := EnsureBendRange(data, 12); string(out) != string(data) {
		t.Fatalf("bend-less file was modified")
	}
}
