package midi

// SeparateChannels resolves channel collisions in a multi-track SMF. When two
// or more tracks share a MIDI channel — e.g. two guitars both on channel 6,
// where one track's pitch bends and CCs warp the other — the later track is
// REMAPPED onto a free channel nibble of port 0 (its channel-voice status
// bytes are rewritten). This keeps every part inside the first 16 channels,
// which matters for the in-browser synth: its per-channel audio outputs wrap
// modulo 16, so two parts 16 apart share one output — per-channel VU meters
// and pedal inserts would hit both (an insert's waveshaper on a summed pair
// even produces intermodulation heard as detune).
//
// Percussion is the exception: a drum part must stay on nibble 9, so a second
// colliding drum track moves to another MIDI port instead (nibble 9 there is
// still percussion). Ports are also the fallback once all 16 nibbles are in
// use. Every channel-bearing track then gets an explicit port meta (0xFF
// 0x21) — including port 0 — because spessasynth assigns channel offsets in
// order of FIRST port-meta appearance and pins meta-less ports to offset 0.
// Files with no collision are returned byte-for-byte.
func SeparateChannels(data []byte) []byte {
	if len(data) < 14 || string(data[0:4]) != "MThd" {
		return data
	}
	format := int(data[8])<<8 | int(data[9])
	division := int(data[12])<<8 | int(data[13])
	tracks, ok := parseTracks(data)
	if !ok || len(tracks) == 0 {
		return data
	}

	// channels each track touches (any channel-voice message, status 0x80..0xEF).
	trackChans := make([]map[int]bool, len(tracks))
	for ti, evs := range tracks {
		set := map[int]bool{}
		for _, e := range evs {
			if st := e.b[0]; st >= 0x80 && st <= 0xEF {
				set[int(st&0x0F)] = true
			}
		}
		trackChans[ti] = set
	}

	// Greedy allocation, tracks in file order. A colliding melodic channel is
	// remapped to a free nibble on port 0; drums (nibble 9) and nibble
	// exhaustion spill to the lowest free port instead.
	occupied := map[int]bool{} // key: 16*port + nibble
	ports := make([]int, len(tracks))
	remaps := make([]map[int]int, len(tracks)) // per track: old nibble -> new nibble
	freeNibble := func() int {
		for c := 0; c < 16; c++ {
			if c != 9 && !occupied[c] {
				return c
			}
		}
		return -1
	}
	changed := false
	for ti, set := range trackChans {
		if len(set) == 0 {
			continue // meta-only track (tempo/markers)
		}
		// try port 0, remapping collided melodic channels to free nibbles
		remap := map[int]int{}
		fits := true
		for c := range set {
			if !occupied[c] {
				continue
			}
			if c == 9 { // percussion must stay on nibble 9 -> needs a port
				fits = false
				break
			}
			n := freeNibble()
			if n < 0 {
				fits = false
				break
			}
			remap[c] = n
			occupied[n] = true // reserve right away (multi-channel tracks)
		}
		if fits {
			for c := range set {
				if n, ok := remap[c]; ok {
					occupied[n] = true
				} else {
					occupied[c] = true
				}
			}
			if len(remap) > 0 {
				remaps[ti] = remap
				changed = true
			}
			continue
		}
		// fallback: undo tentative nibble reservations, spill to a port
		for _, n := range remap {
			delete(occupied, n)
		}
		p := 1
		for {
			clash := false
			for c := range set {
				if occupied[p*16+c] {
					clash = true
					break
				}
			}
			if !clash {
				break
			}
			p++
		}
		for c := range set {
			occupied[p*16+c] = true
		}
		ports[ti] = p
		changed = true
	}
	if !changed {
		return data // no collisions — leave the file untouched
	}

	// Rewrite: apply nibble remaps to channel-voice status bytes, strip any
	// pre-existing port meta, then prepend our port prefix on every track that
	// plays channel messages (port 0 included — see the doc comment).
	for ti := range tracks {
		kept := tracks[ti][:0]
		for _, e := range tracks[ti] {
			if len(e.b) >= 2 && e.b[0] == 0xFF && e.b[1] == 0x21 {
				continue // drop existing MIDI-port meta; we set our own
			}
			if st := e.b[0]; st >= 0x80 && st <= 0xEF && remaps[ti] != nil {
				if n, ok := remaps[ti][int(st&0x0F)]; ok {
					e.b[0] = st&0xF0 | byte(n)
				}
			}
			kept = append(kept, e)
		}
		if len(trackChans[ti]) > 0 {
			port := smfEvent{tick: 0, b: []byte{0xFF, 0x21, 0x01, byte(ports[ti])}}
			kept = append([]smfEvent{port}, kept...)
		}
		tracks[ti] = kept
	}
	out := rebuildSMF(format, division, tracks)
	if countNoteOns(out) != countNoteOns(data) {
		return data // safety: never ship a rebuild that lost events
	}
	return out
}
