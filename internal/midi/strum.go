package midi

import "sort"

// strumTrack rolls block chords: note-ons that fire on the exact same tick on
// one channel (a strummed guitar chord exported as a rigid stack) are spread a
// few milliseconds apart, alternating down/up strokes like a real strumming
// hand, with a slight velocity taper across the strings. Drum channels are
// left alone (simultaneous hits there are intentional).
//
// Each shifted note-on stays strictly before its own note-off, and offs are
// not moved, so the chord's envelope keeps its written boundaries.
func strumTrack(evs *[]smfEvent, division int) {
	list := *evs
	// per-note max shift: the gap to this note's off (found forward per key/ch)
	offTick := func(from int, ch, key byte) int {
		for i := from + 1; i < len(list); i++ {
			e := list[i]
			st := e.b[0] & 0xF0
			if (st == 0x80 || (st == 0x90 && len(e.b) >= 3 && e.b[2] == 0)) &&
				e.b[0]&0x0F == ch && e.b[1] == key {
				return e.tick
			}
		}
		return -1
	}
	// group note-ons by (tick, channel)
	type gkey struct {
		tick int
		ch   byte
	}
	groups := map[gkey][]int{}
	for i, e := range list {
		st := e.b[0] & 0xF0
		ch := e.b[0] & 0x0F
		if st == 0x90 && len(e.b) >= 3 && e.b[2] > 0 && ch != 9 {
			k := gkey{e.tick, ch}
			groups[k] = append(groups[k], i)
		}
	}
	// deterministic order: by tick, then channel
	keys := make([]gkey, 0, len(groups))
	for k, idxs := range groups {
		if len(idxs) >= 3 { // 2-note dyads stay tight; 3+ = a strummable chord
			keys = append(keys, k)
		}
	}
	sort.Slice(keys, func(a, b int) bool {
		if keys[a].tick != keys[b].tick {
			return keys[a].tick < keys[b].tick
		}
		return keys[a].ch < keys[b].ch
	})

	delta := division / 24 // ~10 ms per string at 120 bpm / 480 ppq
	if delta < 1 {
		delta = 1
	}
	lastTick := map[byte]int{}
	lastDown := map[byte]bool{}
	for _, k := range keys {
		idxs := groups[k]
		// order strings by pitch; alternate stroke direction while the chords
		// keep coming (within a quarter note), reset to a downstroke after a rest.
		sort.Slice(idxs, func(a, b int) bool { return list[idxs[a]].b[1] < list[idxs[b]].b[1] })
		down := true
		if lt, ok := lastTick[k.ch]; ok && k.tick-lt <= division {
			down = !lastDown[k.ch]
		}
		lastTick[k.ch] = k.tick
		lastDown[k.ch] = down
		if !down {
			for a, b := 0, len(idxs)-1; a < b; a, b = a+1, b-1 {
				idxs[a], idxs[b] = idxs[b], idxs[a]
			}
		}
		// cap the whole roll so huge chords don't smear past a 16th note
		d := delta
		if spread := d * (len(idxs) - 1); spread > division/4 {
			d = division / 4 / (len(idxs) - 1)
			if d < 1 {
				d = 1
			}
		}
		for n, idx := range idxs {
			if n == 0 {
				continue
			}
			shift := n * d
			if off := offTick(idx, k.ch, list[idx].b[1]); off > 0 && list[idx].tick+shift >= off {
				shift = off - 1 - list[idx].tick // never cross this note's own off
				if shift < 0 {
					shift = 0
				}
			}
			list[idx].tick += shift
			// later strings land a touch softer, like a hand losing energy
			if v := int(list[idx].b[2]) - n; v >= 1 {
				list[idx].b[2] = byte(v)
			}
		}
	}
	*evs = list
}
