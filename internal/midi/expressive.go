package midi

import "sort"

// Expressive rebuilds a Standard MIDI File with the level-2 velocity humanization
// PLUS legato (extend each note to fill small gaps to the next note on the same
// channel, with a touch of overlap) and gentle CC11 expression swells on long
// notes — so a flat export sounds more connected and alive. Unlike Humanize this
// re-times events, so it parses the file into events and re-encodes it.
//
// On any parse issue it falls back to the in-place velocity Humanize(level), and
// if the rebuilt file looks wrong (note count changed) it returns that fallback.
func Expressive(data []byte, level int) []byte {
	lv, ok := humanLevels[level]
	if !ok {
		return data
	}
	fallback := Humanize(data, level)
	if len(data) < 14 || string(data[0:4]) != "MThd" {
		return fallback
	}
	division := int(data[12])<<8 | int(data[13])
	if division&0x8000 != 0 || division == 0 {
		return fallback
	}
	format := int(data[8])<<8 | int(data[9])

	tracks, ok := parseTracks(data)
	if !ok {
		return fallback
	}

	sigs := collectSigs(tracks, division)
	tol := division / 16
	noteOnsBefore := 0
	for ti := range tracks {
		noteOnsBefore += humanizeTrackVel(tracks[ti], lv, sigs, division, tol)
		legatoAndSwell(&tracks[ti], division)
	}

	out := rebuildSMF(format, division, tracks)
	// sanity: the note-on count must be preserved
	if countNoteOns(out) != noteOnsBefore {
		return fallback
	}
	return out
}

// --- event model ----------------------------------------------------------

type smfEvent struct {
	tick int
	b    []byte // full event bytes (status expanded; for meta/sysex the whole event)
}

// parseTracks decodes every track into absolute-tick events with expanded status.
func parseTracks(data []byte) ([][]smfEvent, bool) {
	var tracks [][]smfEvent
	pos := 14
	for pos+8 <= len(data) {
		if string(data[pos:pos+4]) != "MTrk" {
			break
		}
		length := int(data[pos+4])<<24 | int(data[pos+5])<<16 | int(data[pos+6])<<8 | int(data[pos+7])
		i := pos + 8
		end := i + length
		if end > len(data) {
			return nil, false
		}
		pos = end
		var evs []smfEvent
		abs := 0
		var running byte
		for i < end {
			delta, ni, ok := readVLQ(data, i, end)
			if !ok {
				return nil, false
			}
			i = ni
			abs += delta
			if i >= end {
				break
			}
			b := data[i]
			switch {
			case b == 0xFF:
				if i+2 > end {
					return nil, false
				}
				ln, ds, ok := readVLQ(data, i+2, end)
				if !ok || ds+ln > end {
					return nil, false
				}
				evs = append(evs, smfEvent{abs, clone(data[i : ds+ln])})
				i = ds + ln
				running = 0
			case b == 0xF0 || b == 0xF7:
				ln, ds, ok := readVLQ(data, i+1, end)
				if !ok || ds+ln > end {
					return nil, false
				}
				evs = append(evs, smfEvent{abs, clone(data[i : ds+ln])})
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
				n := channelDataLen(sb)
				if n == 0 || ds+n > end {
					return nil, false
				}
				ev := make([]byte, 1+n)
				ev[0] = sb
				copy(ev[1:], data[ds:ds+n])
				evs = append(evs, smfEvent{abs, ev})
				i = ds + n
				running = sb // keep running status for the next event
			}
		}
		tracks = append(tracks, evs)
	}
	return tracks, len(tracks) > 0
}

func clone(b []byte) []byte { c := make([]byte, len(b)); copy(c, b); return c }

// --- time signatures (for velocity accents) -------------------------------

type sigSeg struct{ tick, tpb, tpbar int }

func collectSigs(tracks [][]smfEvent, division int) []sigSeg {
	sigs := []sigSeg{{0, division, division * 4}}
	for _, evs := range tracks {
		for _, e := range evs {
			if len(e.b) >= 5 && e.b[0] == 0xFF && e.b[1] == 0x58 {
				num := int(e.b[3])
				den := 1 << e.b[4]
				if num > 0 && den > 0 {
					tpb := division * 4 / den
					if tpb > 0 {
						sigs = append(sigs, sigSeg{e.tick, tpb, num * tpb})
					}
				}
			}
		}
	}
	return sigs
}

func activeSeg(sigs []sigSeg, tick int) sigSeg {
	s := sigs[0]
	for _, c := range sigs {
		if c.tick <= tick && c.tick >= s.tick {
			s = c
		}
	}
	return s
}

// humanizeTrackVel applies the velocity humanization to a track's note-ons,
// returning the number of note-ons seen.
func humanizeTrackVel(evs []smfEvent, lv humanLevel, sigs []sigSeg, division, tol int) int {
	n := 0
	for _, e := range evs {
		if e.b[0]&0xF0 != 0x90 || len(e.b) < 3 || e.b[2] == 0 {
			continue
		}
		n++
		s := activeSeg(sigs, e.tick)
		if s.tpbar <= 0 || s.tpb <= 0 {
			continue
		}
		tickInBar := (e.tick - s.tick) % s.tpbar
		beatPos := tickInBar % s.tpb
		beatIndex := tickInBar / s.tpb
		onBeat := beatPos <= tol || s.tpb-beatPos <= tol
		accent := lv.offAccent
		if onBeat {
			if beatIndex == 0 {
				accent = lv.downAccent
			} else {
				accent = lv.onAccent
			}
		}
		h := hash(e.tick, e.b[1], e.b[0])
		jit := int(h%uint32(2*lv.jitter+1)) - lv.jitter
		v := int(e.b[2]) + accent + jit
		if v < 1 {
			v = 1
		} else if v > 127 {
			v = 127
		}
		e.b[2] = byte(v)
	}
	return n
}

// legatoAndSwell extends notes to fill small gaps to the next note on the same
// channel (legato) and inserts a gentle CC11 swell on long notes.
func legatoAndSwell(evs *[]smfEvent, division int) {
	list := *evs
	maxGap := division       // only bridge gaps up to a quarter note
	overlap := division / 12 // small overlap into the next note
	swellMin := division * 2 // notes >= a half note get a swell
	var inserts []smfEvent
	// scan back-to-front, tracking the next note-on per channel (any key) and per
	// channel+key, so a note can reach into the next note WITHOUT swallowing the
	// same key's retrigger.
	nextOnCh := [16]int{}
	for c := range nextOnCh {
		nextOnCh[c] = -1
	}
	nextOnKey := map[int]int{}
	for i := len(list) - 1; i >= 0; i-- {
		e := list[i]
		st := e.b[0] & 0xF0
		ch := int(e.b[0] & 0x0F)
		key := int(e.b[1])
		switch {
		case st == 0x90 && len(e.b) >= 3 && e.b[2] > 0: // note-on
			nextOnCh[ch] = e.tick
			nextOnKey[ch<<8|key] = e.tick
		case st == 0x80 || (st == 0x90 && len(e.b) >= 3 && e.b[2] == 0): // note-off
			target := nextOnCh[ch]
			if target > e.tick && target-e.tick <= maxGap {
				newOff := target + overlap
				if k, ok := nextOnKey[ch<<8|key]; ok && newOff >= k {
					newOff = k - 1 // stop just before the same key retriggers
				}
				if newOff > e.tick {
					list[i].tick = newOff
				}
			}
		}
	}
	// CC11 swell: pair note-ons with their (possibly moved) note-offs per channel+key
	type oninfo struct{ idx, tick int }
	open := map[int]oninfo{} // key = channel<<8 | note
	for i, e := range list {
		st := e.b[0] & 0xF0
		if st == 0x90 && len(e.b) >= 3 && e.b[2] > 0 {
			open[int(e.b[0]&0x0F)<<8|int(e.b[1])] = oninfoMake(i, e.tick)
		} else if st == 0x80 || (st == 0x90 && len(e.b) >= 3 && e.b[2] == 0) {
			k := int(e.b[0]&0x0F)<<8 | int(e.b[1])
			if oi, ok := open[k]; ok {
				delete(open, k)
				dur := e.tick - oi.tick
				if dur >= swellMin {
					ch := byte(e.b[0] & 0x0F)
					inserts = append(inserts,
						smfEvent{oi.tick, []byte{0xB0 | ch, 11, 78}},
						smfEvent{oi.tick + dur/2, []byte{0xB0 | ch, 11, 112}},
						smfEvent{oi.tick + dur*4/5, []byte{0xB0 | ch, 11, 96}},
					)
				}
			}
		}
	}
	if len(inserts) > 0 {
		list = append(list, inserts...)
	}
	*evs = list
}

func oninfoMake(idx, tick int) struct{ idx, tick int } {
	return struct{ idx, tick int }{idx, tick}
}

// --- re-encode ------------------------------------------------------------

func rebuildSMF(format, division int, tracks [][]smfEvent) []byte {
	out := []byte{'M', 'T', 'h', 'd', 0, 0, 0, 6,
		byte(format >> 8), byte(format), byte(len(tracks) >> 8), byte(len(tracks)),
		byte(division >> 8), byte(division)}
	for _, evs := range tracks {
		// stable sort by tick (preserve original order for equal ticks)
		sort.SliceStable(evs, func(a, b int) bool { return evs[a].tick < evs[b].tick })
		var body []byte
		prev := 0
		for _, e := range evs {
			d := e.tick - prev
			if d < 0 {
				d = 0
			}
			prev = e.tick
			body = append(body, writeVLQ(d)...)
			body = append(body, e.b...)
		}
		out = append(out, 'M', 'T', 'r', 'k',
			byte(len(body)>>24), byte(len(body)>>16), byte(len(body)>>8), byte(len(body)))
		out = append(out, body...)
	}
	return out
}

func writeVLQ(v int) []byte {
	if v < 0 {
		v = 0
	}
	buf := []byte{byte(v & 0x7f)}
	v >>= 7
	for v > 0 {
		buf = append([]byte{byte(v&0x7f | 0x80)}, buf...)
		v >>= 7
	}
	return buf
}

func countNoteOns(data []byte) int {
	tracks, ok := parseTracks(data)
	if !ok {
		return -1
	}
	n := 0
	for _, evs := range tracks {
		for _, e := range evs {
			if e.b[0]&0xF0 == 0x90 && len(e.b) >= 3 && e.b[2] > 0 {
				n++
			}
		}
	}
	return n
}
