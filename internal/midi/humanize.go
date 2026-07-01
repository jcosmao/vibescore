// Package midi holds small, dependency-free helpers for Standard MIDI Files.
package midi

import "math"

// humanLevel tunes how strongly Humanize varies the velocities.
type humanLevel struct {
	jitter     int // peak +/- random spread
	downAccent int // added on a bar's downbeat
	onAccent   int // added on other on-beats
	offAccent  int // added (negative) off the beat
}

var humanLevels = map[int]humanLevel{
	// Gentler than before: the systematic beat accent is what pumps (a periodic
	// loudness swing the master bus compresses), so keep it modest — especially the
	// off-beat dip — and let the random jitter carry most of the "human" feel.
	1: {jitter: 5, downAccent: 6, onAccent: 2, offAccent: -3},
	2: {jitter: 9, downAccent: 10, onAccent: 3, offAccent: -6}, // wider dynamics
}

// Humanize adds musical velocity variation to a Standard MIDI File so a flat,
// fixed-velocity export sounds less robotic. It accents downbeats, eases
// off-beats, and applies a DETERMINISTIC jitter (so regenerating the same file
// is stable). level 2 uses a wider dynamic range than level 1.
// Only Note-On velocity bytes are rewritten IN PLACE — delta-times, structure
// and chunk lengths are untouched, so the file stays byte-length-compatible.
//
// On any parse issue, SMPTE-timed files, or an unknown level, it returns the
// input unchanged (level 0 = off).
func Humanize(data []byte, level int) []byte {
	lv, ok := humanLevels[level]
	if !ok {
		return data
	}
	out := make([]byte, len(data))
	copy(out, data)
	if len(out) < 14 || string(out[0:4]) != "MThd" {
		return data
	}
	division := int(out[12])<<8 | int(out[13])
	if division&0x8000 != 0 || division == 0 {
		return data // SMPTE timing or invalid — leave it alone
	}

	// A time-signature segment starting at absTick. ticksPerBeat is one denominator
	// note; ticksPerBar = beats * ticksPerBeat.
	type tsig struct{ tick, ticksPerBeat, ticksPerBar int }
	sigs := []tsig{{0, division, division * 4}} // default 4/4 from tick 0

	// walk invokes cb for every event of every track. For channel messages status
	// is the channel status byte and payload is the (mutable) data-byte sub-slice;
	// for meta events status is 0xFF and metaType carries the meta type.
	walk := func(cb func(absTick int, status, metaType byte, payload []byte)) {
		pos := 14
		for pos+8 <= len(out) {
			if string(out[pos:pos+4]) != "MTrk" {
				break
			}
			length := int(out[pos+4])<<24 | int(out[pos+5])<<16 | int(out[pos+6])<<8 | int(out[pos+7])
			i := pos + 8
			end := i + length
			if end > len(out) {
				end = len(out)
			}
			pos = end
			absTick := 0
			var running byte
			for i < end {
				delta, ni, ok := readVLQ(out, i, end)
				if !ok {
					break
				}
				i = ni
				absTick += delta
				if i >= end {
					break
				}
				b := out[i]
				switch {
				case b == 0xFF: // meta: FF type len data
					if i+2 > end {
						i = end
						continue
					}
					mt := out[i+1]
					ln, ds, ok := readVLQ(out, i+2, end)
					if !ok || ds+ln > end {
						i = end
						continue
					}
					cb(absTick, 0xFF, mt, out[ds:ds+ln])
					i = ds + ln
					running = 0
				case b == 0xF0 || b == 0xF7: // sysex: skip by its VLQ length
					ln, ds, ok := readVLQ(out, i+1, end)
					if !ok || ds+ln > end {
						i = end
						continue
					}
					i = ds + ln
					running = 0
				default: // channel message (possibly running status)
					var sb byte
					var ds int
					if b&0x80 != 0 {
						sb = b
						running = b
						ds = i + 1
					} else {
						sb = running
						ds = i
					}
					n := channelDataLen(sb)
					if n == 0 || ds+n > end {
						i = end
						continue
					}
					cb(absTick, sb, 0, out[ds:ds+n])
					i = ds + n
				}
			}
		}
	}

	// Pass 1: collect time-signature changes.
	walk(func(absTick int, status, metaType byte, payload []byte) {
		if status == 0xFF && metaType == 0x58 && len(payload) >= 2 {
			num := int(payload[0])
			den := 1 << payload[1]
			if num <= 0 || den <= 0 {
				return
			}
			tpb := division * 4 / den
			if tpb <= 0 {
				return
			}
			sigs = append(sigs, tsig{absTick, tpb, num * tpb})
		}
	})

	// Pass 1b: count simultaneous Note-Ons per tick (across all tracks). A tutti
	// chord already sums many voices into a loud peak; boosting every voice by the
	// full downbeat accent spikes it further and the master compressor ducks on
	// each beat — the pump. We scale the accent DOWN as the voice count grows.
	noteCount := map[int]int{}
	walk(func(absTick int, status, metaType byte, payload []byte) {
		if status&0xF0 == 0x90 && len(payload) >= 2 && payload[1] != 0 {
			noteCount[absTick]++
		}
	})

	activeSig := func(tick int) tsig {
		s := sigs[0]
		for _, c := range sigs {
			if c.tick <= tick && c.tick >= s.tick {
				s = c
			}
		}
		return s
	}
	tol := division / 16 // "on the beat" tolerance in ticks

	// Pass 2: rewrite Note-On velocities.
	walk(func(absTick int, status, metaType byte, payload []byte) {
		if status&0xF0 != 0x90 || len(payload) < 2 || payload[1] == 0 {
			return // not a real Note-On (0x90 with velocity 0 is a Note-Off)
		}
		s := activeSig(absTick)
		if s.ticksPerBar <= 0 || s.ticksPerBeat <= 0 {
			return
		}
		tickInBar := (absTick - s.tick) % s.ticksPerBar
		beatPos := tickInBar % s.ticksPerBeat
		beatIndex := tickInBar / s.ticksPerBeat
		onBeat := beatPos <= tol || s.ticksPerBeat-beatPos <= tol

		accent := lv.offAccent
		if onBeat {
			if beatIndex == 0 {
				accent = lv.downAccent
			} else {
				accent = lv.onAccent
			}
		}
		// Chord-duck the accent (not the audio): solo note = full, dense chord ~1/3,
		// so tutti downbeats don't spike the master bus into pumping.
		if n := noteCount[absTick]; n > 1 {
			scale := 1.0 / (1.0 + 0.6*float64(n-1))
			if scale < 0.34 {
				scale = 0.34
			}
			accent = int(math.Round(float64(accent) * scale))
		}
		h := hash(absTick, payload[0], status)
		jitter := int(h%uint32(2*lv.jitter+1)) - lv.jitter // deterministic +/- jitter

		v := int(payload[1]) + accent + jitter
		if v < 1 {
			v = 1
		} else if v > 127 {
			v = 127
		}
		payload[1] = byte(v)
	})

	return out
}

// readVLQ reads a MIDI variable-length quantity at pos, bounded by end.
func readVLQ(b []byte, pos, end int) (val, next int, ok bool) {
	for n := 0; n < 4 && pos < end; n++ {
		c := b[pos]
		pos++
		val = val<<7 | int(c&0x7f)
		if c&0x80 == 0 {
			return val, pos, true
		}
	}
	return 0, pos, false
}

// channelDataLen returns the number of data bytes for a channel status byte.
func channelDataLen(status byte) int {
	switch status & 0xF0 {
	case 0x80, 0x90, 0xA0, 0xB0, 0xE0:
		return 2
	case 0xC0, 0xD0:
		return 1
	}
	return 0
}

// hash is a tiny FNV-1a over the note's identity, for stable per-note jitter.
func hash(tick int, note, status byte) uint32 {
	h := uint32(2166136261)
	for _, x := range []byte{byte(tick), byte(tick >> 8), byte(tick >> 16), note, status} {
		h ^= uint32(x)
		h *= 16777619
	}
	return h
}
