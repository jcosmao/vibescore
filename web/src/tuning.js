// Naming a string tuning from its MIDI pitches (low string first, as GP stores
// them). Used to tell the player when a song is NOT in standard tuning, which
// otherwise only shows as string labels they have to decode themselves.

const NOTE = ['C', 'C#', 'D', 'D#', 'E', 'F', 'F#', 'G', 'G#', 'A', 'A#', 'B']
export function noteName(midi) { return NOTE[((midi % 12) + 12) % 12] }

// Interval pattern of standard tuning, in semitones between adjacent strings.
// A guitar is fourths all the way up except the second-highest step, which is a
// major third (the G->B of E standard) — and that holds for 7- and 8-string
// standard too (B E A D G B E, F# B E A D G B E). A bass has no such break: it
// is fourths throughout.
function stdIntervals(n) {
  if (n <= 5) return Array(Math.max(0, n - 1)).fill(5)
  return Array.from({ length: n - 1 }, (_, i) => (i === n - 3 ? 4 : 5))
}
// Lowest string of standard tuning, in MIDI: E2 on a 6-string guitar, E1 on a
// 4-string bass, each extra string adding a fourth below.
function stdLowest(n) {
  return n <= 5 ? 28 - 5 * (n - 4) : 40 - 5 * (n - 6)
}

const same = (a, b) => a.length === b.length && a.every((v, i) => v === b[i])

// Describe a tuning:
//   { standard, drop, offset, name }
// `offset` is the shift in semitones from standard (negative = lower); for a
// drop tuning it is the shift of the un-dropped strings, so Drop C reads as
// "Drop C" at offset -2 rather than as an unrelated tuning. `name` is "" when
// the pattern matches nothing known — a genuinely custom tuning. Returns null
// for a track with no strings (not a fretted track).
export function describeTuning(tuning) {
  const t = tuning || []
  if (t.length < 2) return null
  const iv = []
  for (let i = 1; i < t.length; i++) iv.push(t[i] - t[i - 1])
  const std = stdIntervals(t.length)
  const low = t[0]

  if (same(iv, std)) {
    const offset = low - stdLowest(t.length)
    return {
      standard: offset === 0,
      drop: false,
      offset,
      name: offset === 0 ? 'standard' : noteName(low) + ' standard',
    }
  }
  // Lowest string dropped a whole tone: the step up to the next string grows
  // from a fourth to a fifth, everything above is unchanged.
  if (iv[0] === 7 && same(iv.slice(1), std.slice(1))) {
    return {
      standard: false,
      drop: true,
      offset: low + 2 - stdLowest(t.length),
      name: 'Drop ' + noteName(low),
    }
  }
  return { standard: false, drop: false, offset: null, name: '' }
}

// Name of a non-standard tuning, e.g. "C# standard", "Drop C (−2)", or
// "inhabituel (D A D F# A D)" when it matches no known pattern. "" when the
// tuning IS standard — there is nothing worth saying then. Callers prefix this
// ("accordage <label>"), so the string never carries that word itself.
export function tuningLabel(tuning) {
  const d = describeTuning(tuning)
  if (!d || d.standard) return ''
  if (!d.name) return 'inhabituel (' + tuning.map(noteName).join(' ') + ')'
  const off = d.offset && d.drop ? ` (${d.offset > 0 ? '+' : '−'}${Math.abs(d.offset)})` : ''
  return d.name + off
}
