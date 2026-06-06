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

// chordShape returns { frets, base_fret } for a chord symbol, or null if its
// root can't be parsed. 7ths/sus fall back to the underlying triad.
export function chordShape(name) {
  const root = chordRoot(name)
  if (!root) return null
  const pc = noteSemitone(root)
  if (pc === null) return null
  const rest = name.slice(root.length)
  let frets
  if (/^(dim|°)/.test(rest)) frets = dimShape(pc)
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
    bars: (s.bars || []).map((b) => ({ ...b, chords: (b.chords || []).map(t) })),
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
