import { reactive, computed } from 'vue'
import { transposeSong } from './chordlib.js'
import { getSong, getPublicSong } from './api.js'
import { usePlayback } from './usePlayback.js'

// The global background player.
//
// usePlayback (the audio engine + transport + mixers) used to be created INSIDE
// SongSheet.vue, so it tore down on navigation and audio died when you left the
// song page. It now lives here as an app-lifetime singleton: created once (inside
// App.vue's setup, so its onMounted/onUnmounted bind to the app root — mounted
// once, torn down never), it keeps playing across route changes. SongSheet became
// a viewer that follows this player; PlayerBar is the one persistent transport.
//
// `state` holds the reactive inputs the engine reads — the same shape usePlayback
// used to get as SongSheet's props. Changing `state.song` swaps the per-song bits
// (sequencer/backing/mixer) while the engine itself lives on.
const state = reactive({ song: null, songId: null, publicToken: '' })

const EMPTY = { sections: [], metadata: {}, chords: {} }
const view = computed(() => (state.song ? transposeSong(state.song, state.song.transpose || 0) : EMPTY))
const meta = computed(() => view.value.metadata || {})

// A stable key for "which song is current", so a viewer can tell whether it is the
// one playing. Authed songs key on their id; public-share songs (id null) on token.
export function keyOf(songId, publicToken) {
  if (songId != null) return String(songId)
  if (publicToken) return 'pub:' + publicToken
  return null
}

// Reactive "who's current" — read by viewers (SongSheet) and PlayerBar (v-if +
// the song label / link).
export const player = reactive({
  currentSongId: null,
  currentKey: null,
  currentPublicToken: '',
  currentTitle: '',
  currentArtist: '',
  hasSong: false,
})

let pb = null
// Created once, from App.vue's setup(). Idempotent.
export function initPlayer() {
  if (pb) return pb
  pb = usePlayback({ props: state, view, meta, emit: onEmit })
  return pb
}
export function usePlayer() { return pb || initPlayer() }

// Make `song` the current player song WITHOUT starting it (used by "changed"
// reloads and as the shared half of playSong). Fully swaps the per-song engine
// state to the new song.
export function setCurrentSong(song, songId = null, publicToken = '') {
  const p = usePlayer()
  p.loadSong(song, songId, publicToken)
  state.song = song
  state.songId = songId
  state.publicToken = publicToken
  player.currentSongId = songId
  player.currentKey = keyOf(songId, publicToken)
  player.currentPublicToken = publicToken || ''
  const m = (song && song.metadata) || {}
  player.currentTitle = m.title || ''
  player.currentArtist = m.artist || ''
  player.hasSong = !!song
}

// "Play this" / queue-click / (Phase 2) auto-advance: become current and play
// from the top.
export function playSong(song, songId = null, publicToken = '') {
  setCurrentSong(song, songId, publicToken)
  pb.restart()
  pb.togglePlay()
}

// The engine emits 'changed' after an edit that needs the song reloaded (a backing
// stem or replacement MIDI was uploaded). Refetch and re-load into the player.
async function onEmit(evt) {
  if (evt !== 'changed' || state.songId == null) return
  try {
    const fresh = state.publicToken ? await getPublicSong(state.publicToken) : await getSong(state.songId)
    setCurrentSong(fresh, state.songId, state.publicToken)
  } catch { /* ignore — keep the current song */ }
}
