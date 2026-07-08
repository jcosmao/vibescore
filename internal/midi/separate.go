package midi

// SeparateChannels resolves channel collisions in a multi-track SMF. When two or
// more tracks share the same MIDI channel — e.g. a "Tambourine" and a "Drums"
// track both on channel 10, where they fight over the one GM percussion channel
// and one ends up masking the other — each colliding track is moved onto its own
// MIDI port via a port-prefix meta event (0xFF 0x21). Players that honor MIDI
// ports (spessasynth, and the in-app mixer) then render the tracks as independent
// channels/rows instead of collapsing them onto one. The global channel a player
// uses is 16*port + nibble, so percussion (channel 10 / nibble 9) stays
// percussion on any port. Files with no collision are returned byte-for-byte.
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

	// Greedy port allocation: the first track to claim a channel keeps port 0; a
	// later track that would collide on every used channel spills to the lowest
	// port where all of its channels are free. occupied is keyed by global channel.
	occupied := map[int]bool{}
	ports := make([]int, len(tracks))
	maxPort := 0
	for ti, set := range trackChans {
		if len(set) == 0 {
			continue // meta-only track (tempo/markers) — no port needed
		}
		p := 0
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
		if p > maxPort {
			maxPort = p
		}
	}
	if maxPort == 0 {
		return data // no collisions — leave the file untouched
	}

	// Rewrite: strip any pre-existing port meta, then prepend our port prefix on
	// EVERY track that plays channel messages — including port 0. spessasynth
	// assigns channel offsets in order of FIRST port-meta appearance and pins
	// meta-less ports to offset 0; with only the moved tracks tagged, port 1 was
	// seen first, got offset 0, and collapsed back onto the port-0 channels —
	// re-detuning the very collision this separation exists to fix (e.g. a solo
	// guitar's pitch bends warping the rhythm guitar sharing its channel).
	for ti := range tracks {
		kept := tracks[ti][:0]
		for _, e := range tracks[ti] {
			if len(e.b) >= 2 && e.b[0] == 0xFF && e.b[1] == 0x21 {
				continue // drop existing MIDI-port meta; we set our own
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
	if countNoteOns(out) < 0 {
		return data // safety: rebuilt file won't reparse — keep the original
	}
	return out
}
