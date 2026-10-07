// SMuFL glyphs (Bravura) for the tab's rhythm lane, its articulations and the
// rhythm legend, plus the duration -> written-value reading they share.
export const GLYPH = {
  head: { 4: '', 2: '', 1: '' }, // whole, half, black
  flag: { 0.5: '', 0.25: '', 0.125: '' }, // stem-up flags
  rest: { 4: '', 2: '', 1: '', 0.5: '', 0.25: '', 0.125: '' },
  dot: '',
  tuplet3: '',
  accent: '',
  staccato: '',
  marcato: '',
}

// GP hands us a duration in quarters and nothing else — no note value, no dot,
// no tuplet flag — so the WRITING is derived from that duration: 0.75 of a
// quarter is a dotted eighth, a third of one is a triplet eighth (an eighth
// squeezed to 2/3). Longest value first so a dotted eighth (0.75) is not read as
// a triplet quarter (0.666) by a sloppy tolerance.
const VALUES = [4, 2, 1, 0.5, 0.25, 0.125, 0.0625] // whole … 64th, in quarters
export function noteValue(dur) {
  for (const v of VALUES) {
    const tol = v * 0.03
    if (Math.abs(dur - v) < tol) return { v, dot: false, tup: 1 }
    if (Math.abs(dur - v * 1.5) < tol) return { v, dot: true, tup: 1 }
    if (Math.abs(dur - v * 2 / 3) < tol) return { v, dot: false, tup: 3 }
  }
  return { v: dur, dot: false, tup: 1 } // unwritable duration: draw it plain
}
// Beams/flags for a note value: eighth 1, 16th 2, 32nd 3; quarter and longer 0.
// Reads the VALUE, not the duration — a triplet eighth lasts a third of a
// quarter but is still written with one beam, which the old duration-based
// count got wrong (it drew two, i.e. a 16th).
export function beamsOf(v) { return v >= 1 ? 0 : Math.round(Math.log2(0.5 / v)) + 1 }
export function headOf(v) { return GLYPH.head[v >= 4 ? 4 : v >= 2 ? 2 : 1] }
