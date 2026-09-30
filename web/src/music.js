// Small music-theory helpers: parse chord roots, name scale degrees relative to
// a song key, and build the diatonic chords (I..VII) of a key.

const BASE = { C: 0, D: 2, E: 4, F: 5, G: 7, A: 9, B: 11 }
const SHARP = ['C', 'C#', 'D', 'D#', 'E', 'F', 'F#', 'G', 'G#', 'A', 'A#', 'B']
const FLAT = ['C', 'Db', 'D', 'Eb', 'E', 'F', 'Gb', 'G', 'Ab', 'A', 'Bb', 'B']

// Semitone (0-11) of a note name like "C", "F#", "Bb"; null if unparseable.
export function noteSemitone(s) {
  if (!s) return null
  const m = s.match(/^([A-G])([#b]*)/)
  if (!m) return null
  let v = BASE[m[1]]
  for (const c of m[2]) v += c === '#' ? 1 : -1
  return ((v % 12) + 12) % 12
}

// Leading root note of a chord symbol ("F#m7" -> "F#", "D/F#" -> "D").
export function chordRoot(name) {
  const m = (name || '').match(/^[A-G][#b]?/)
  return m ? m[0] : null
}

// Transpose a single note name by n semitones (sharp spelling).
function transposeNote(note, n) {
  const pc = noteSemitone(note)
  if (pc === null) return note
  return SHARP[((pc + n) % 12 + 12) % 12]
}

// Transpose a chord symbol by n semitones, handling a slash bass ("D/F#").
export function transposeChord(name, n) {
  if (!n || !name) return name
  const slash = name.indexOf('/')
  if (slash >= 0) {
    return transposeChord(name.slice(0, slash), n) + '/' + transposeChord(name.slice(slash + 1), n)
  }
  const root = chordRoot(name)
  if (!root) return name
  return transposeNote(root, n) + name.slice(root.length)
}

// Semitone offsets above the root for the *actual* tones of a chord symbol, so
// a voice can sound the chord (third, seventh, tensions) instead of a bare open
// drone. Root (0) is always included. Unknown quality falls back to a major
// triad. Handles m / dim / aug / sus2 / sus4 / 6 / 7 / maj7 / m7 / m7b5 / dim7 /
// add9 / 9 / 11 / 13 / power(5), and ignores a slash bass ("D/F#" -> D chord).
export function chordIntervals(name) {
  const root = chordRoot(name)
  if (!root) return [0, 4, 7]
  let rem = name.slice(root.length)
  // drop a real slash bass ("D/F#"), but keep digits like "6/9"
  const sl = rem.indexOf('/')
  if (sl >= 0 && /^[A-G]/.test(rem.slice(sl + 1))) rem = rem.slice(0, sl)
  const q = rem.toLowerCase().replace(/\s+/g, '')

  if (q === '5') return [0, 7] // power chord (no third)

  const halfDim = /m7b5|ø/.test(q)
  const isDim = halfDim || /^(dim|°|o)/.test(q)
  const isAug = /^(aug|\+)/.test(q) || /#5/.test(q)
  const isMin = !isDim && /^(m(?!aj)|min|-)/.test(q)
  const sus2 = /sus2/.test(q)
  const sus4 = /sus4|sus(?!2)/.test(q)
  const isAdd = /add/.test(q)
  const isSixNine = /(^|[^#b\d])6\/?9(?!\d)/.test(q) // "6/9" or "69": no seventh

  const t = new Set([0])
  // third (or suspended replacement)
  if (sus2) t.add(2)
  else if (sus4) t.add(5)
  else if (isDim || isMin) t.add(3)
  else t.add(4)
  // fifth
  if (isDim) t.add(6)
  else if (isAug) t.add(8)
  else t.add(7)
  // sixth (not a stray digit from 13 etc.)
  if (/(^|[^#b\d])6/.test(q)) t.add(9)
  // seventh
  const maj7 = /maj7|maj9|maj11|maj13|ma7/.test(q) || /M7|Δ/.test(rem)
  if (maj7) t.add(11)
  else if (/dim7|°7/.test(q)) t.add(9) // diminished 7 = bb7
  else if (halfDim) t.add(10)
  else if (!isAdd && !isSixNine && /(7|9|11|13)/.test(q)) t.add(10)
  // upper tensions
  if (/9/.test(q)) t.add(14)
  if (/11/.test(q)) t.add(17)
  if (/13/.test(q)) t.add(21)

  return [...t].sort((a, b) => a - b)
}

// Transpose a key string ("D Major") by n semitones.
export function transposeKey(key, n) {
  if (!n || !key) return key
  const m = key.match(/^([A-G][#b]?)(.*)$/)
  if (!m) return key
  return transposeNote(m[1], n) + m[2]
}

// True if the chord symbol is minor/diminished (not "maj").
export function chordIsMinor(name) {
  const root = chordRoot(name)
  if (!root) return false
  const rest = name.slice(root.length)
  return /^(m(?!aj)|min|dim|°)/.test(rest)
}

// The seven diatonic modes as rotations of the major (Ionian) scale. Index =
// which major-scale degree becomes the tonic. Major/Minor stay the common names
// for Ionian/Aeolian.
export const MODES = ['Major', 'Dorian', 'Phrygian', 'Lydian', 'Mixolydian', 'Minor', 'Locrian']
const MODE_INDEX = {
  major: 0, ionian: 0, dorian: 1, phrygian: 2, lydian: 3,
  mixolydian: 4, minor: 5, aeolian: 5, locrian: 6,
}
const IONIAN_STEPS = [0, 2, 4, 5, 7, 9, 11]
const IONIAN_QUAL = ['', 'm', 'm', '', '', 'm', 'dim']
// scale steps (semitones from the tonic) of mode m: the Ionian steps rotated
// so degree m becomes the new root.
function modeSteps(m) {
  return IONIAN_STEPS.map((_, i) => (IONIAN_STEPS[(i + m) % 7] - IONIAN_STEPS[m] + 12) % 12)
}
function modeQual(m) {
  return IONIAN_QUAL.map((_, i) => IONIAN_QUAL[(i + m) % 7])
}

// Parse a key string ("D Major", "A Minor", "G Mixolydian") -> { tonic, minor,
// mode } or null. `minor` stays for the callers that only care about maj/min
// colouring; `mode` is the rotation index (0=Ionian … 6=Locrian).
export function parseKey(key) {
  if (!key) return null
  const m = key.match(/^([A-G][#b]?)\s*([A-Za-z]+)?/)
  if (!m) return null
  const tonic = noteSemitone(m[1])
  if (tonic === null) return null
  const mode = MODE_INDEX[(m[2] || 'major').toLowerCase()] ?? 0
  return { tonic, minor: mode === 5, mode }
}

// Degree labels per semitone above the tonic, separate for major and minor keys.
// In a minor key the III/VI/VII sit a semitone lower than in major but are still
// diatonic, so they are written without a flat (E minor: G=III, C=VI, D=VII).
const MAJOR_DEG = { 0: 'I', 2: 'II', 4: 'III', 5: 'IV', 7: 'V', 9: 'VI', 11: 'VII' }
const MAJOR_CHROM = { 1: 'bII', 3: 'bIII', 6: 'bV', 8: 'bVI', 10: 'bVII' }
const MINOR_DEG = { 0: 'I', 2: 'II', 3: 'III', 5: 'IV', 7: 'V', 8: 'VI', 10: 'VII' }
const MINOR_CHROM = { 1: 'bII', 4: '#III', 6: '#IV', 9: '#VI', 11: 'VII' }

// Roman-numeral degree of a chord within a key. Uppercase for major chords,
// lowercase for minor, "°" suffix for diminished. "" if not derivable.
export function chordDegree(key, chordName) {
  const k = parseKey(key)
  const root = chordRoot(chordName)
  if (!k || !root) return ''
  const semi = noteSemitone(root)
  if (semi === null) return ''
  const iv = ((semi - k.tonic) % 12 + 12) % 12
  let label = ''
  if (k.mode === 0 || k.mode === 5) {
    // major/minor keep their traditional accidental spellings
    const deg = k.minor ? MINOR_DEG : MAJOR_DEG
    const chrom = k.minor ? MINOR_CHROM : MAJOR_CHROM
    label = deg[iv] || chrom[iv] || ''
  } else {
    // other modes: the mode's own scale degrees are plain I..VII; anything
    // chromatic is spelt flat against the next diatonic degree up.
    const steps = modeSteps(k.mode)
    const i = steps.indexOf(iv)
    if (i >= 0) label = ROMAN[i]
    else {
      const above = steps.findIndex((st) => st > iv)
      label = 'b' + ROMAN[above < 0 ? 0 : above]
    }
  }
  if (!label) return ''
  const rest = chordName.slice(root.length)
  const dim = /^(dim|°)/.test(rest)
  if (chordIsMinor(chordName)) label = label.toLowerCase()
  if (dim) label += '°'
  return label
}

const ROMAN_INDEX = { I: 0, II: 1, III: 2, IV: 3, V: 4, VI: 5, VII: 6 }

// Colour index 0..6 from a chord's degree, ignoring accidentals so chromatic
// chords share the colour of their base degree (bII -> II). -1 if unknown.
export function degreeColorIndex(key, chordName) {
  const lbl = chordDegree(key, chordName)
  if (!lbl) return -1
  const roman = lbl.replace(/[b#°]/g, '').toUpperCase()
  return roman in ROMAN_INDEX ? ROMAN_INDEX[roman] : -1
}

// --- notes against a chord ------------------------------------------------- //
// A note is read against the chord sounding under it, not against the song key:
// on a diagram that is the voicing (root, third, fifth, seventh), and in the tab
// it is what the note does to the current harmony. The twelve intervals collapse
// onto the seven degree colours the chord tiles already use — m3 shares III's
// colour with M3, m7 shares VII's with M7 — so the root is always --deg-0.
const SEMI_TO_DEG = [0, 1, 1, 2, 2, 3, 3, 4, 5, 5, 6, 6]
// m/M prefixes (minor/major) so a diagram dot doesn't read as a tab fret number.
const SEMI_LABEL = ['R', 'm2', 'M2', 'm3', 'M3', '4', '#4', '5', 'm6', 'M6', 'm7', 'M7']

// Semitones of `midi` above the chord's root, 0..11; -1 if the chord symbol has
// no parseable root ("N.C.", "").
export function chordInterval(chordName, midi) {
  const root = chordRoot(chordName)
  if (!root) return -1
  const pc = noteSemitone(root)
  if (pc === null) return -1
  return ((midi - pc) % 12 + 12) % 12
}
// Degree-colour index 0..6 of a note within a chord (-1 = unknown chord).
export function chordToneDegreeIndex(chordName, midi) {
  const iv = chordInterval(chordName, midi)
  return iv < 0 ? -1 : SEMI_TO_DEG[iv]
}
// How that interval is written on a diagram: R, M3, m7…  "" if unknown. A
// second / fourth the symbol names as a tension reads as one: m9 (C7b9),
// M9 (C9, Cadd9), 11 (Cm11), #11 (Cmaj7#11); sus2 / sus4 keep M2 / 4.
export function chordToneLabel(chordName, midi) {
  const iv = chordInterval(chordName, midi)
  if (iv < 0) return ''
  const q = chordName.slice(chordRoot(chordName).length)
  if (iv === 1 && /b9/.test(q)) return 'm9'
  if (iv === 2 && chordIntervals(chordName).includes(14)) return 'M9'
  if (iv === 5 && chordIntervals(chordName).includes(17)) return '11'
  if (iv === 6 && /#11/.test(q)) return '#11'
  return SEMI_LABEL[iv]
}

// Sort rank of a chord within a key: diatonic degrees I..VII first (0..6),
// non-diatonic after, ordered by chromatic distance. Unknown -> large.
export function degreeRank(key, chordName) {
  const k = parseKey(key)
  const root = chordRoot(chordName)
  if (!k || !root) return 99
  const semi = noteSemitone(root)
  if (semi === null) return 99
  const iv = ((semi - k.tonic) % 12 + 12) % 12
  const order = modeSteps(k.mode)
  const i = order.indexOf(iv)
  return i >= 0 ? i : 7 + iv / 12
}

// Diatonic triads of a key, degree I..VII, as [{ roman, name }].
const MAJOR_STEPS = [0, 2, 4, 5, 7, 9, 11]
const MAJOR_QUAL = ['', 'm', 'm', '', '', 'm', 'dim']
const MINOR_STEPS = [0, 2, 3, 5, 7, 8, 10]
const MINOR_QUAL = ['m', 'dim', '', 'm', 'm', '', '']
const ROMAN = ['I', 'II', 'III', 'IV', 'V', 'VI', 'VII']

const FLAT_KEYS = new Set(['F', 'Bb', 'Eb', 'Ab', 'Db', 'Gb', 'Cb', 'D', 'G', 'C', 'F'])

export function diatonicChords(key) {
  const k = parseKey(key)
  if (!k) return []
  const m = key.match(/^([A-G][#b]?)/)
  const tonicName = m ? m[0] : ''
  // Flat-spelling for flat keys (tonic written with 'b', or flat minor keys).
  const useFlat = tonicName.includes('b') || (k.minor && FLAT_KEYS.has(tonicName))
  const names = useFlat ? FLAT : SHARP
  // any mode: its scale steps + triad qualities are rotations of the major scale
  const steps = modeSteps(k.mode)
  const qual = modeQual(k.mode)
  return steps.map((st, i) => {
    const note = names[(k.tonic + st) % 12]
    const q = qual[i]
    let roman = ROMAN[i]
    if (q === 'm') roman = roman.toLowerCase()
    if (q === 'dim') roman = roman.toLowerCase() + '°'
    return { roman, name: note + q }
  })
}
