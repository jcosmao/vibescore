// Standard guitar fingerings for triads, so the scale strip can show a diagram
// for every diatonic chord — even ones the song never plays. Frets run low->high
// (EADGBE), null = muted, 0 = open. Indexed by pitch class (C=0 .. B=11).

import { noteSemitone, chordRoot, transposeChord, transposeKey } from './music.js'

// Major triads: open shapes where they exist, else movable A-barre.
const MAJOR = [
  [null, 3, 2, 0, 1, 0], // C
  [null, 4, 6, 6, 6, 4], // C#
  [null, null, 0, 2, 3, 2], // D
  [null, 6, 8, 8, 8, 6], // Eb
  [0, 2, 2, 1, 0, 0], // E
  [1, 3, 3, 2, 1, 1], // F
  [2, 4, 4, 3, 2, 2], // F#
  [3, 2, 0, 0, 0, 3], // G
  [4, 6, 6, 5, 4, 4], // G#
  [null, 0, 2, 2, 2, 0], // A
  [null, 1, 3, 3, 3, 1], // Bb
  [null, 2, 4, 4, 4, 2], // B
]

// Minor triads.
const MINOR = [
  [null, 3, 5, 5, 4, 3], // Cm
  [null, 4, 6, 6, 5, 4], // C#m
  [null, null, 0, 2, 3, 1], // Dm
  [null, 6, 8, 8, 7, 6], // Ebm
  [0, 2, 2, 0, 0, 0], // Em
  [1, 3, 3, 1, 1, 1], // Fm
  [2, 4, 4, 2, 2, 2], // F#m
  [3, 5, 5, 3, 3, 3], // Gm
  [4, 6, 6, 4, 4, 4], // G#m
  [null, 0, 2, 2, 1, 0], // Am
  [null, 1, 3, 3, 2, 1], // Bbm
  [null, 2, 4, 4, 3, 2], // Bm
]

// Diminished triad: movable A-string shape [x, r, r+1, r+2, r+1, x].
function dimShape(pc) {
  const r = ((pc - 9) % 12 + 12) % 12
  return [null, r, r + 1, r + 2, r + 1, null]
}

// movable-shape helpers: open fingerings where they exist, else the A-form
// barre (root on the A string), spilling to the E-form high up the neck.
function aFormRoot(pc) { return ((pc - 9) % 12 + 12) % 12 }
function eFormRoot(pc) { return ((pc - 4) % 12 + 12) % 12 }
function movable(pc, open, aForm, eForm) {
  if (open[pc]) return open[pc]
  const r = aFormRoot(pc)
  if (r >= 1 && r <= 6) return aForm(r)
  return eForm(eFormRoot(pc))
}

// dominant 7 / minor 7 / major 7 / sus shapes (for inferred chords the file
// carries no diagram for)
function shape7(pc) {
  return movable(pc, {
    0: [null, 3, 2, 3, 1, 0], 2: [null, null, 0, 2, 1, 2], 4: [0, 2, 0, 1, 0, 0],
    7: [3, 2, 0, 0, 0, 1], 9: [null, 0, 2, 0, 2, 0], 11: [null, 2, 1, 2, 0, 2],
  }, (r) => [null, r, r + 2, r, r + 2, r], (e) => [e, e + 2, e, e + 1, e, e])
}
function shapeM7(pc) {
  return movable(pc, {
    2: [null, null, 0, 2, 1, 1], 4: [0, 2, 0, 0, 0, 0], 9: [null, 0, 2, 0, 1, 0],
  }, (r) => [null, r, r + 2, r, r + 1, r], (e) => [e, e + 2, e, e, e, e])
}
function shapeMaj7(pc) {
  return movable(pc, {
    0: [null, 3, 2, 0, 0, 0], 2: [null, null, 0, 2, 2, 2], 5: [null, null, 3, 2, 1, 0],
    7: [3, 2, 0, 0, 0, 2], 9: [null, 0, 2, 1, 2, 0],
  }, (r) => [null, r, r + 2, r + 1, r + 2, r], (e) => [e, e + 2, e + 1, e + 1, e, e])
}
function shapeSus4(pc) {
  return movable(pc, {
    2: [null, null, 0, 2, 3, 3], 4: [0, 2, 2, 2, 0, 0], 9: [null, 0, 2, 2, 3, 0],
  }, (r) => [null, r, r + 2, r + 2, r + 3, r], (e) => [e, e + 2, e + 2, e + 2, e, e])
}
function shapeSus2(pc) {
  return movable(pc, {
    2: [null, null, 0, 2, 3, 0], 9: [null, 0, 2, 2, 0, 0],
  }, (r) => [null, r, r + 2, r + 2, r, r], (e) => [e, e + 2, e + 2, e + 1, e, e])
}
// power chord: root + fifth (+octave)
function shape5(pc) {
  const r = aFormRoot(pc)
  if (r >= 0 && r <= 7) return [null, r, r + 2, r + 2, null, null]
  const e = eFormRoot(pc)
  return [e, e + 2, e + 2, null, null, null]
}

// chordShape returns { frets, base_fret } for a chord symbol, or null if its
// root can't be parsed. Unknown qualities fall back to the underlying triad.
export function chordShape(name) {
  const root = chordRoot(name)
  if (!root) return null
  const pc = noteSemitone(root)
  if (pc === null) return null
  const rest = name.slice(root.length)
  let frets
  if (/^(dim|°)/.test(rest)) frets = dimShape(pc)
  else if (/^maj7/.test(rest)) frets = shapeMaj7(pc)
  else if (/^(m|min)7/.test(rest)) frets = shapeM7(pc)
  else if (/^7/.test(rest)) frets = shape7(pc)
  else if (/^sus4/.test(rest)) frets = shapeSus4(pc)
  else if (/^sus2/.test(rest)) frets = shapeSus2(pc)
  else if (/^5\b/.test(rest)) frets = shape5(pc)
  else if (/^(m(?!aj)|min)/.test(rest)) frets = MINOR[pc]
  else frets = MAJOR[pc]
  return { frets, base_fret: 0 }
}

// transposeSong returns a copy of the song with every chord name, the key, and
// the chord diagrams shifted by n semitones. Diagrams use the standard library
// shape for the transposed chord (the original GP voicing no longer applies).
export function transposeSong(song, n) {
  if (!n) return song
  const t = (name) => transposeChord(name, n)
  const chords = {}
  for (const k of Object.keys(song.chords || {})) {
    const nk = t(k)
    chords[nk] = chordShape(nk) || song.chords[k]
  }
  const sections = (song.sections || []).map((s) => ({
    ...s,
    // drop per-occurrence tab voicings: a transposed chord's fingering no longer
    // matches the tab, so fall back to the library shape for the new name.
    bars: (s.bars || []).map((b) => ({ ...b, chords: (b.chords || []).map(t), track_voicings: undefined, inf_track_voicings: undefined })),
    lyrics: s.lyrics
      ? { ...s.lyrics, chords: (s.lyrics.chords || []).map((c) => ({ ...c, chord: t(c.chord) })) }
      : s.lyrics,
  }))
  const metadata = { ...(song.metadata || {}), key: transposeKey((song.metadata || {}).key, n) }
  return {
    ...song,
    metadata,
    chords,
    sections,
    chord_overrides: (song.chord_overrides || []).map(t),
  }
}
