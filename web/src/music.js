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

// Transpose a key string ("D Major") by n semitones.
export function transposeKey(key, n) {
  if (!n || !key) return key
  const m = key.match(/^([A-G][#b]?)(.*)$/)
  if (!m) return key
  return transposeNote(m[1], n) + m[2]
}

// True if the chord symbol is minor/diminished (not "maj").
function chordIsMinor(name) {
  const root = chordRoot(name)
  if (!root) return false
  const rest = name.slice(root.length)
  return /^(m(?!aj)|min|dim|°)/.test(rest)
}

// Parse a key string ("D Major", "A Minor") -> { tonic, minor } or null.
export function parseKey(key) {
  if (!key) return null
  const m = key.match(/^([A-G][#b]?)\s*(Major|Minor)?/i)
  if (!m) return null
  const tonic = noteSemitone(m[1])
  if (tonic === null) return null
  return { tonic, minor: /minor/i.test(m[2] || '') }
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
  const deg = k.minor ? MINOR_DEG : MAJOR_DEG
  const chrom = k.minor ? MINOR_CHROM : MAJOR_CHROM
  let label = deg[iv] || chrom[iv] || ''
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

// Sort rank of a chord within a key: diatonic degrees I..VII first (0..6),
// non-diatonic after, ordered by chromatic distance. Unknown -> large.
export function degreeRank(key, chordName) {
  const k = parseKey(key)
  const root = chordRoot(chordName)
  if (!k || !root) return 99
  const semi = noteSemitone(root)
  if (semi === null) return 99
  const iv = ((semi - k.tonic) % 12 + 12) % 12
  const order = k.minor ? [0, 2, 3, 5, 7, 8, 10] : [0, 2, 4, 5, 7, 9, 11]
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
  const steps = k.minor ? MINOR_STEPS : MAJOR_STEPS
  const qual = k.minor ? MINOR_QUAL : MAJOR_QUAL
  return steps.map((st, i) => {
    const note = names[(k.tonic + st) % 12]
    const q = qual[i]
    let roman = ROMAN[i]
    if (q === 'm') roman = roman.toLowerCase()
    if (q === 'dim') roman = roman.toLowerCase() + '°'
    return { roman, name: note + q }
  })
}
