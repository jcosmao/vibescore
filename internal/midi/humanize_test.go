package midi

import (
	"os"
	"path/filepath"
	"testing"
)

func TestHumanizeKeepsLengthAndVaries(t *testing.T) {
	p := filepath.Join("..", "..", "testdata", "heroes.mid")
	raw, err := os.ReadFile(p)
	if err != nil {
		t.Skipf("no test MIDI: %v", err)
	}
	out := Humanize(raw, 1)
	if len(out) != len(raw) {
		t.Fatalf("length changed: %d -> %d", len(raw), len(out))
	}
	if string(out[0:4]) != "MThd" {
		t.Fatalf("output is not a valid SMF header")
	}

	// Count Note-On velocity differences + distinct velocities after humanizing.
	changed := 0
	vels := map[byte]bool{}
	var collect func([]byte) int
	collect = func(d []byte) int {
		n := 0
		pos := 14
		for pos+8 <= len(d) && string(d[pos:pos+4]) == "MTrk" {
			length := int(d[pos+4])<<24 | int(d[pos+5])<<16 | int(d[pos+6])<<8 | int(d[pos+7])
			i, end := pos+8, pos+8+length
			if end > len(d) {
				end = len(d)
			}
			pos = end
			var running byte
			for i < end {
				_, ni, ok := readVLQ(d, i, end)
				if !ok {
					break
				}
				i = ni
				if i >= end {
					break
				}
				b := d[i]
				switch {
				case b == 0xFF:
					ln, ds, ok := readVLQ(d, i+2, end)
					if !ok {
						i = end
						continue
					}
					i = ds + ln
					running = 0
				case b == 0xF0 || b == 0xF7:
					ln, ds, ok := readVLQ(d, i+1, end)
					if !ok {
						i = end
						continue
					}
					i = ds + ln
					running = 0
				default:
					var sb byte
					var ds int
					if b&0x80 != 0 {
						sb, running, ds = b, b, i+1
					} else {
						sb, ds = running, i
					}
					nb := channelDataLen(sb)
					if nb == 0 || ds+nb > end {
						i = end
						continue
					}
					if sb&0xF0 == 0x90 && d[ds+1] != 0 {
						n++
						vels[d[ds+1]] = true
					}
					i = ds + nb
				}
			}
		}
		return n
	}
	before := collect(raw)
	_ = collect(out)
	if before == 0 {
		t.Skip("no note-on events to humanize")
	}

	// Re-walk both to count per-note velocity changes.
	idx := 0
	rawV, outV := velocities(raw), velocities(out)
	if len(rawV) != len(outV) {
		t.Fatalf("note-on count changed: %d -> %d", len(rawV), len(outV))
	}
	for ; idx < len(rawV); idx++ {
		if rawV[idx] != outV[idx] {
			changed++
		}
	}
	if changed == 0 {
		t.Fatalf("no velocities changed — humanize had no effect")
	}
	if len(vels) < 3 {
		t.Fatalf("expected varied velocities after humanize, got %d distinct", len(vels))
	}
	t.Logf("note-ons=%d changed=%d distinctVel=%d", len(rawV), changed, len(vels))

	// Determinism: same input -> same output.
	if string(Humanize(raw, 1)) != string(out) {
		t.Fatal("humanize is not deterministic")
	}
}

// velocities returns every Note-On velocity in file order.
func velocities(d []byte) []byte {
	var vs []byte
	if len(d) < 14 {
		return vs
	}
	pos := 14
	for pos+8 <= len(d) && string(d[pos:pos+4]) == "MTrk" {
		length := int(d[pos+4])<<24 | int(d[pos+5])<<16 | int(d[pos+6])<<8 | int(d[pos+7])
		i, end := pos+8, pos+8+length
		if end > len(d) {
			end = len(d)
		}
		pos = end
		var running byte
		for i < end {
			_, ni, ok := readVLQ(d, i, end)
			if !ok {
				break
			}
			i = ni
			if i >= end {
				break
			}
			b := d[i]
			switch {
			case b == 0xFF:
				ln, ds, ok := readVLQ(d, i+2, end)
				if !ok {
					i = end
					continue
				}
				i = ds + ln
				running = 0
			case b == 0xF0 || b == 0xF7:
				ln, ds, ok := readVLQ(d, i+1, end)
				if !ok {
					i = end
					continue
				}
				i = ds + ln
				running = 0
			default:
				var sb byte
				var ds int
				if b&0x80 != 0 {
					sb, running, ds = b, b, i+1
				} else {
					sb, ds = running, i
				}
				nb := channelDataLen(sb)
				if nb == 0 || ds+nb > end {
					i = end
					continue
				}
				if sb&0xF0 == 0x90 && d[ds+1] != 0 {
					vs = append(vs, d[ds+1])
				}
				i = ds + nb
			}
		}
	}
	return vs
}
