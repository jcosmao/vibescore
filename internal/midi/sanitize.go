package midi

// Sanitize repairs a malformed Standard MIDI File by re-serializing it while
// dropping unparseable byte-bursts. MuseScore occasionally emits corrupt bytes
// mid-track (observed serializing an extreme whammy-bend dive: a run of junk
// like CC FD / F4 F4 / D8 EB with high-bit "data" and undefined status bytes).
// A lenient player desyncs at the burst and reads the trailing bytes as huge
// delta-times, inflating a 2:30 song to hours. The strict parseTracks used by
// SeparateChannels/Expressive simply bails on such a file, so the raw broken
// bytes reach the client untouched.
//
// Sanitize resynchronizes: on any invalid status or data byte it discards one
// byte and retries, so the events surrounding the junk survive at their real
// ticks. It returns the input unchanged when the header is unparseable, nothing
// was dropped (the common healthy case — output is then byte-for-byte identical),
// or the rebuild would not itself be a valid SMF.
func Sanitize(data []byte) []byte {
	if len(data) < 14 || string(data[0:4]) != "MThd" {
		return data
	}
	format := int(data[8])<<8 | int(data[9])
	division := int(data[12])<<8 | int(data[13])

	var tracks [][]smfEvent
	dropped := 0
	pos := 14
	for pos+8 <= len(data) {
		if string(data[pos:pos+4]) != "MTrk" {
			break
		}
		length := int(data[pos+4])<<24 | int(data[pos+5])<<16 | int(data[pos+6])<<8 | int(data[pos+7])
		i := pos + 8
		end := i + length
		if end > len(data) {
			end = len(data)
		}
		pos = end

		var evs []smfEvent
		abs := 0
		var running byte
		for i < end {
			start := i // first byte of this event's delta
			delta, j, ok := readVLQ(data, i, end)
			if !ok {
				break
			}
			if j >= end {
				break
			}
			if ev, next, run, good := decodeEvent(data, j, end, running); good {
				abs += delta
				evs = append(evs, smfEvent{abs, ev})
				running = run
				i = next
				continue
			}
			// Corruption. The delta bytes and status here are junk, and the
			// bytes ahead can't be trusted as a delta (they may be read as a
			// giant phantom gap). Scan forward to the next EXPLICIT valid event
			// and attach it at the current tick — the corrupt region's timing is
			// unrecoverable, so collapse it to a point rather than invent a gap.
			p := j
			for p < end && (data[p]&0x80 == 0 || !decodeOK(data, p, end)) {
				p++
			}
			if p >= end {
				dropped += end - start
				break
			}
			ev, next, run, _ := decodeEvent(data, p, end, 0)
			evs = append(evs, smfEvent{abs, ev})
			running = run
			i = next
			dropped += p - start
		}
		tracks = append(tracks, evs)
	}

	if dropped == 0 || len(tracks) == 0 {
		return data // healthy file (or unparseable header) — leave it untouched
	}
	out := rebuildSMF(format, division, tracks)
	if _, ok := parseTracks(out); !ok {
		return data // never ship a rebuild we can't strictly re-parse
	}
	return out
}

// decodeOK reports whether an explicit-status event decodes cleanly at p.
func decodeOK(data []byte, p, end int) bool {
	_, _, _, ok := decodeEvent(data, p, end, 0)
	return ok
}

// decodeEvent reads one event at j (the byte after the delta). It returns the
// cloned event bytes (status expanded), the offset just past it, the running
// status to carry forward, and whether the bytes formed a valid event.
func decodeEvent(data []byte, j, end int, running byte) (ev []byte, next int, run byte, ok bool) {
	b := data[j]
	switch {
	case b == 0xFF:
		if j+2 > end {
			return nil, 0, 0, false
		}
		ln, ds, ok := readVLQ(data, j+2, end)
		if !ok || ds+ln > end {
			return nil, 0, 0, false
		}
		return clone(data[j : ds+ln]), ds + ln, 0, true
	case b == 0xF0 || b == 0xF7:
		ln, ds, ok := readVLQ(data, j+1, end)
		if !ok || ds+ln > end {
			return nil, 0, 0, false
		}
		return clone(data[j : ds+ln]), ds + ln, 0, true
	default:
		var sb byte
		var ds int
		if b&0x80 != 0 {
			sb, ds = b, j+1
		} else {
			sb, ds = running, j // running status
		}
		n := channelDataLen(sb)
		if n == 0 || ds+n > end {
			return nil, 0, 0, false
		}
		for k := 0; k < n; k++ {
			if data[ds+k]&0x80 != 0 {
				return nil, 0, 0, false // data byte must be 0..127
			}
		}
		e := make([]byte, 1+n)
		e[0] = sb
		copy(e[1:], data[ds:ds+n])
		return e, ds + n, sb, true
	}
}
