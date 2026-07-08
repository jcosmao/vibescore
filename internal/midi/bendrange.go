package midi

// EnsureBendRange injects a pitch-bend-sensitivity RPN at tick 0 for every
// channel that plays pitch bends but never declares a bend range. MuseScore's
// Guitar Pro export calibrates its bend curves for the GP standard of 12
// semitones, yet (as of MuseScore 4.x) writes no RPN 0,0 — so a GM-defaulting
// synth (range ±2) renders every bend 6x too small: a full-tone bend moves a
// third of a semitone and pre-bent notes sit audibly out of tune. Channels
// that already carry any bend-range RPN are left untouched. Files without
// bends are returned byte-for-byte.
func EnsureBendRange(data []byte, semitones byte) []byte {
	if len(data) < 14 || string(data[0:4]) != "MThd" {
		return data
	}
	format := int(data[8])<<8 | int(data[9])
	division := int(data[12])<<8 | int(data[13])
	tracks, ok := parseTracks(data)
	if !ok || len(tracks) == 0 {
		return data
	}

	changed := false
	for ti := range tracks {
		// channels with pitch bends / channels already declaring a bend range
		// (RPN select CC101=0 + CC100=0; the CC6 data entry follows). Track the
		// RPN state per channel so only a true bend-range selection counts.
		bends := map[byte]bool{}
		hasRange := map[byte]bool{}
		// current RPN selection per channel; 127/127 (null) until selected, so a
		// stray data-entry CC6 without a preceding RPN select doesn't count.
		rpnMSB := map[byte]byte{}
		rpnLSB := map[byte]byte{}
		rpnOf := func(m map[byte]byte, ch byte) byte {
			if v, ok := m[ch]; ok {
				return v
			}
			return 127
		}
		for _, e := range tracks[ti] {
			st := e.b[0] & 0xF0
			ch := e.b[0] & 0x0F
			switch {
			case st == 0xE0:
				bends[ch] = true
			case st == 0xB0 && len(e.b) >= 3:
				switch e.b[1] {
				case 101:
					rpnMSB[ch] = e.b[2]
				case 100:
					rpnLSB[ch] = e.b[2]
				case 6:
					if rpnOf(rpnMSB, ch) == 0 && rpnOf(rpnLSB, ch) == 0 {
						hasRange[ch] = true
					}
				}
			}
		}
		var inject []smfEvent
		for ch := byte(0); ch < 16; ch++ {
			if !bends[ch] || hasRange[ch] {
				continue
			}
			// RPN 0,0 (pitch bend sensitivity) = semitones, then RPN null so a
			// later stray CC6 can't retarget the range.
			inject = append(inject,
				smfEvent{tick: 0, b: []byte{0xB0 | ch, 101, 0}},
				smfEvent{tick: 0, b: []byte{0xB0 | ch, 100, 0}},
				smfEvent{tick: 0, b: []byte{0xB0 | ch, 6, semitones}},
				smfEvent{tick: 0, b: []byte{0xB0 | ch, 38, 0}},
				smfEvent{tick: 0, b: []byte{0xB0 | ch, 101, 127}},
				smfEvent{tick: 0, b: []byte{0xB0 | ch, 100, 127}},
			)
		}
		if len(inject) > 0 {
			tracks[ti] = append(inject, tracks[ti]...)
			changed = true
		}
	}
	if !changed {
		return data
	}
	out := rebuildSMF(format, division, tracks)
	if countNoteOns(out) != countNoteOns(data) {
		return data // safety: never ship a rebuild that lost events
	}
	return out
}
